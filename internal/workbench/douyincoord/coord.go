// Package douyincoord serializes comment writes between the station and the
// independent desktop on this PC. Both use the browser's creator UID digest,
// never a login revision, profile path or notice-inbox account.
package douyincoord

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

var (
	ErrBusy      = errors.New("该抖音账号正在另一窗口处理评论，请稍后重试")
	ErrStorage   = errors.New("无法核对本机抖音互动记录，请检查 Windows 用户和数据目录")
	ErrDuplicate = errors.New("这条评论已有本机回复回执，请勿重复发送")
	ErrPending   = errors.New("本机有提交结果待核对，请查看抖音原页面，勿重复操作")
	number       = regexp.MustCompile("^[1-9][0-9]{0,19}$")
)

// No message text, credentials, author names or browser state are shared.
type State struct {
	Version        string
	Like           string
	ManualUnlike   bool
	Reply, ReplyID string
	// Old records have no common clock. Only old imports may be combined
	// with each other. A browser observation always takes precedence.
	LegacyLike, LegacyReply bool
}

// View omits local revision tokens and cancellation provenance.
func (v State) View() any {
	if v.Like == "" && v.Reply == "" {
		return nil
	}
	return map[string]string{"like": v.Like, "reply": v.Reply, "reply_id": v.ReplyID}
}

type History map[string]State

type Store struct {
	base    string
	protect func(string, []byte, bool) ([]byte, error)
}

type Lease struct {
	store   *Store
	dir     *os.Root
	release func()
	path    string
	records History
}

func (l *Lease) Close() {
	if l.release != nil {
		l.release()
	}
	if l.dir != nil {
		l.dir.Close()
	}
}

func (s *Store) open(owner, work string, write bool) (*Lease, error) {
	l := &Lease{store: s, records: History{}}
	if s == nil {
		return l, nil
	}
	if !filepath.IsAbs(s.base) || owner == "" || !number.MatchString(work) {
		return nil, ErrStorage
	}
	parent := filepath.Join(s.base, "AgentHome", "Workbenches", "douyin", "Interactions")
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(owner)))
	dir, e := workspacefs.EnsurePath(parent)
	if e != nil {
		return nil, ErrStorage
	}
	l.dir = dir
	if write {
		unlock, err := hostfile.TryLock(filepath.Join(parent, key+".lock"))
		if err != nil {
			l.Close()
			if hostfile.IsLockBusy(err) {
				return nil, ErrBusy
			}
			return nil, ErrStorage
		}
		l.release = unlock
	}
	// One lock per account, one sealed snapshot per work. Readers see either
	// the last receipt or the committed pending intent during a browser write.
	name := fmt.Sprintf("%x.bin", sha256.Sum256([]byte(key+"/"+work)))
	l.path = filepath.Join(parent, name)
	st, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err == nil && st.Mode().IsRegular() {
		enc, err := dir.ReadFile(name)
		if err == nil {
			raw, err := s.protect(l.path, enc, false)
			if err == nil && json.Unmarshal(raw, &l.records) == nil && l.records != nil {
				return l, nil
			}
		}
	}
	l.Close()
	return nil, ErrStorage
}

func (s *Store) Read(owner, work string) (History, error) {
	l, e := s.open(owner, work, false)
	if e != nil {
		return nil, e
	}
	defer l.Close()
	return l.records, nil
}
func (s *Store) Acquire(owner, work string) (*Lease, error) { return s.open(owner, work, true) }
func (l *Lease) Get(id string) State                        { return l.records[id] }

func (l *Lease) Put(id string, v State) error {
	if l.store == nil {
		return nil
	}
	if l.release == nil || !number.MatchString(id) {
		return ErrStorage
	}
	if v == (State{}) {
		delete(l.records, id)
	} else {
		if v.Version == "" {
			v.Version = rand.Text()
		}
		l.records[id] = v
	}
	return l.save()
}

func (l *Lease) save() error {
	raw, e := json.Marshal(l.records)
	if e != nil {
		return ErrStorage
	}
	sealed, e := l.store.protect(l.path, raw, true)
	if e != nil || hostfile.WritePrivate(l.path, sealed) != nil {
		return ErrStorage
	}
	return nil
}

func (l *Lease) SeenReply(remote string) bool {
	for _, v := range l.records {
		if v.ReplyID == remote && remote != "" {
			return true
		}
	}
	return false
}
