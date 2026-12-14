// Package bilicoord coordinates Bilibili video, dynamic post and danmaku writes on this PC.
// Only identifiers and submission states cross application boundaries.
package bilicoord

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbenchlink"
	"wechat-bot/internal/workspacefs"
)

var (
	danmaku    = regexp.MustCompile("^dm:[1-9][0-9]*:[1-9][0-9]*$")
	number     = regexp.MustCompile("^[1-9][0-9]*$")
	video      = regexp.MustCompile("^BV[0-9A-Za-z]{10}$")
	ErrBusy    = errors.New("该 B 站账号正在其他窗口处理评论，请稍后再试")
	errStorage = errors.New("无法核对本机互动记录，请检查 Windows 用户和数据目录")
)

type State struct {
	Delete string `json:"delete,omitempty"`
	Reply  string `json:"reply,omitempty"`
	Like   string `json:"like,omitempty"`
	LikeAt int64  `json:"like_at,omitempty"`
}
type History struct {
	Revision string
	Works    map[string]map[string]State
}

func (h History) Get(work, id string) State { return h.Works[work][id] }
func (h *History) put(work, id string, v State) {
	if v == (State{}) {
		delete(h.Works[work], id)
		if len(h.Works[work]) == 0 {
			delete(h.Works, work)
		}
		return
	}
	if h.Works == nil {
		h.Works = make(map[string]map[string]State)
	}
	if h.Works[work] == nil {
		h.Works[work] = map[string]State{}
	}
	h.Works[work][id] = v
}

// Newer local decisions take precedence over a repeatedly imported snapshot.
func (h *History) Import(work, id string, v State) bool {
	if danmaku.MatchString(id) {
		v.Reply = ""
	}
	if bilibili.DynamicID(work) != "" {
		if !number.MatchString(id) {
			return false
		}
	} else if !video.MatchString(work) || !(number.MatchString(id) || danmaku.MatchString(id)) {
		return false
	}
	old := h.Get(work, id)
	next := old
	if old.Reply == "" && (v.Reply == "accepted" || v.Reply == "uncertain") {
		next.Reply = v.Reply
	}
	if old.Like == "" && (v.Like == "accepted" || v.Like == "manual_unliked" || v.Like == "uncertain") {
		next.Like, next.LikeAt = v.Like, v.LikeAt
	}
	if old == next {
		return false
	}
	h.put(work, id, next)
	return true
}

type Lease struct {
	History
	dir        *os.Root
	name, path string
	unlock     func()
}

func (l *Lease) Close() {
	if l.unlock != nil {
		l.unlock()
		l.unlock = nil
	}
	l.dir.Close()
}
func open(base, mid string, write bool) (*Lease, error) {
	if !filepath.IsAbs(base) || !number.MatchString(mid) {
		return nil, errStorage
	}
	parent := filepath.Join(base, "AgentHome", "Workbenches", "bilibili", "Interactions")
	d, e := workspacefs.EnsurePath(parent)
	if e != nil {
		return nil, errStorage
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(mid)))
	l := &Lease{dir: d, name: key + ".bin", path: filepath.Join(parent, key+".bin")}
	if write {
		l.unlock, e = hostfile.TryLock(filepath.Join(parent, key+".lock"))
		if e != nil {
			d.Close()
			if hostfile.IsLockBusy(e) {
				return nil, ErrBusy
			}
			return nil, errStorage
		}
	}
	st, e := d.Lstat(l.name)
	if errors.Is(e, os.ErrNotExist) {
		return l, nil
	}
	if e == nil && st.Mode().IsRegular() {
		if sealed, e := d.ReadFile(l.name); e == nil {
			if raw, e := workbenchlink.Protect(l.path, sealed, false); e == nil && json.Unmarshal(raw, &l.History) == nil && l.Revision != "" {
				return l, nil
			}
		}
	}
	l.Close()
	return nil, errStorage
}
func Read(base, mid string) (History, error) {
	l, err := open(base, mid, false)
	if err != nil {
		return History{}, err
	}
	defer l.Close()
	return l.History, nil
}
func Acquire(base, mid string) (*Lease, error) { return open(base, mid, true) }
func (l *Lease) Save() error {
	if l.unlock == nil {
		return errStorage
	}
	l.Revision = rand.Text()
	raw, err := json.Marshal(l.History)
	if err != nil {
		return errStorage
	}
	sealed, err := workbenchlink.Protect(l.path, raw, true)
	if err != nil || hostfile.WritePrivate(l.path, sealed) != nil {
		return errStorage
	}
	return nil
}

// A reservation survives a process exit. The caller holds the lease until
// both its native receipt and this minimal cross-process record are durable.
type Reservation struct {
	lease          *Lease
	work, id, kind string
	before         State
}

func (l *Lease) Reserve(work, id, kind string, batch bool, checked int64) (*Reservation, error) {
	if bilibili.DynamicID(work) != "" {
		if batch || kind == "delete" || !number.MatchString(id) {
			return nil, errStorage
		}
	} else if !video.MatchString(work) || !(number.MatchString(id) || kind == "like" && batch && danmaku.MatchString(id)) {
		return nil, errStorage
	}
	old := l.Get(work, id)
	next := old
	switch kind {
	case "delete":
		if old.Delete != "" {
			return nil, errors.New("此评论已有删除回执或结果待核对，未重复提交")
		}
		next.Delete = "uncertain"
	case "reply":
		if old.Reply != "" {
			return nil, errors.New("本机已有回复回执或结果待核对，已停止重复提交")
		}
		next.Reply = "uncertain"
	case "like", "unlike":
		if danmaku.MatchString(id) && old.Like != "" {
			return nil, errors.New("弹幕已有本机回执或待核对记录，已停止重复提交")
		}
		if old.Like == "uncertain" && checked <= old.LikeAt {
			return nil, errors.New("上次点赞操作结果待核对，请先刷新评论")
		}
		if checked <= old.LikeAt && (kind == "like" && old.Like == "accepted" || kind == "unlike" && old.Like == "manual_unliked") {
			return nil, errors.New("已有相同点赞操作的本机回执，请先核对最新状态")
		}
		if batch && (old.Like == "manual_unliked" || old.Like == "accepted") {
			return nil, errors.New("本机已处理此评论，不能重复批量点赞")
		}
		next.Like, next.LikeAt = "uncertain", time.Now().UnixMilli()
	default:
		return nil, errStorage
	}
	l.put(work, id, next)
	if err := l.Save(); err != nil {
		return nil, err
	}
	return &Reservation{l, work, id, kind, old}, nil
}
func (r *Reservation) Finish(state string) error {
	next := r.before
	switch state {
	case "accepted", "matched":
		if r.kind == "delete" {
			next.Delete = "accepted"
		} else if r.kind == "reply" {
			next.Reply = "accepted"
		} else {
			next.Like = "accepted"
			if r.kind == "unlike" {
				next.Like = "manual_unliked"
			}
			next.LikeAt = time.Now().UnixMilli()
		}
	case "not_submitted", "unavailable":
	default:
		return nil
	}
	r.lease.put(r.work, r.id, next)
	return r.lease.Save()
}
