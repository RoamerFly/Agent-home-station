// Package douyindesktop owns the independent creator profile and snapshots.
// Only this process can use its active profile. No station credentials are read.
package douyindesktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
	pub "wechat-bot/internal/workbench/douyinpublication"

	"wechat-bot/internal/hostfile"
	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincoord"
	"wechat-bot/internal/workbenchlink"
	"wechat-bot/internal/workspacefs"
)

var (
	errStorage = errors.New("无法读取或保存本机加密数据，请检查 Windows 用户和数据目录")
	errSession = errors.New("账号或授权已变化，请刷新账号状态")
	errProof   = errors.New("未确认本人作品，请在抖音窗口完成登录与验证后重试")
	errPage    = errors.New("页面已变化，请从第一页重新同步")
	numeric    = regexp.MustCompile("^[1-9][0-9]{0,19}$")
	profileID  = regexp.MustCompile("^[a-zA-Z0-9]{20,64}$")
)

type window interface {
	Active() bool
	Close(context.Context) error
	VerifyCreatorWorks(context.Context) (sb.DouyinCreatorWorksPage, error)
}

type browser struct {
	relation func(context.Context, string, sb.DouyinCommentRelationRequest, func() error) (sb.DouyinCommentRelation, error)
	like     func(context.Context, string, sb.DouyinCommentLikeRequest, func() error) (sb.DouyinCommentLikeResult, error)
	reply    func(context.Context, string, sb.DouyinInteractionRequest, func() error) (sb.DouyinInteractionResult, error)
	identity func(context.Context, string, func() error) (string, string, error)
	notices  func(context.Context, string, sb.DouyinNoticeRequest, func() error) (sb.DouyinNoticePage, error)
	mediaBrowser
	open     func(context.Context, string, bool) (window, error)
	works    func(context.Context, string, sb.DouyinCreatorWorksRequest, func() error) (sb.DouyinCreatorWorksPage, error)
	comments func(context.Context, string, sb.DouyinCommentsRequest, func() error) (sb.DouyinCommentPage, error)
}

func nativeBrowser() browser {
	return browser{sb.ReadDouyinCommentRelationTarget, sb.RunDouyinCommentLike, sb.RunDouyinInteraction, sb.DouyinNoticeIdentity, sb.ReadDouyinNotice, mediaBrowser{sb.ReadDouyinCreatorImages, sb.ReadDouyinWebMedia, sb.ReadDouyinNoteLivePhotos, sb.ReadDouyinLivePhoto}, func(ctx context.Context, path string, verify bool) (window, error) {
		if verify {
			return sb.OpenDouyinLogin(ctx, path)
		}
		return sb.OpenDouyinCreatorWorksLogin(ctx, path)
	}, sb.ReadDouyinCreatorWorks, sb.ReadDouyinComments}
}

type session struct {
	Publish                                   bool
	NoticeEpoch                               string
	Likes, Replies                            bool
	Profile, Account, Revision, NoticeAccount string
	Comments                                  bool
}
type status struct {
	Publish   bool   `json:"publish_enabled"`
	Likes     bool   `json:"likes_enabled"`
	Replies   bool   `json:"replies_enabled"`
	Notices   bool   `json:"notices_enabled"`
	State     string `json:"state"`
	Revision  string `json:"revision"`
	Attempt   string `json:"attempt_id,omitempty"`
	Available bool   `json:"available"`
	Works     bool   `json:"works_enabled"`
	Comments  bool   `json:"comments_enabled"`
	Verifying bool   `json:"verifying"`
}
type request struct {
	AllowPublish bool `json:"allow_publish"`
	poll         *autoRun
	autoReply    *generatedReply
	Notice       string `json:"notice_id"`
	beforeReview func(context.Context) error
	AllowLikes   bool   `json:"allow_likes"`
	AllowReplies bool   `json:"allow_replies"`
	Confirm      bool   `json:"confirm"`
	Comment      string `json:"comment_id"`
	Note         string `json:"note"`
	Proof        string `json:"proof"`
	Version      string `json:"version"`
	Draft        string `json:"draft_revision"`
	MarkRead     bool   `json:"allow_mark_read"`
	Action       string `json:"action"`
	Revision     string `json:"revision"`
	Attempt      string `json:"attempt_id"`
	Approve      bool   `json:"approve_profile"`
	Comments     bool   `json:"allow_comments"`
	Work         string `json:"work_id"`
	Root         string `json:"root_id"`
	Cursor       string `json:"cursor"`
	Mode         string `json:"cache_mode"`
	Limit        int    `json:"limit"`
}
type Library struct {
	base              string
	publication       pub.Browser
	coord             *douyincoord.Store
	Filtered          func(owner, text string) (bool, error)
	auto              *autoRun
	Responder         autoResponder
	autoView          autoStatus
	SavedDraft        func(account, work, id, revision string) (string, error)
	cancelInteraction context.CancelFunc
	preview           *previewSession
	profileUse        sync.Mutex
	BeforeChange      func() error
	mu                sync.Mutex
	root              *os.Root
	dir               string
	release           func()
	life              context.Context
	stop              context.CancelFunc
	web               browser
	session           session
	win               window
	attempt, profile  string
	verifying         bool
}

func New(base string) (*Library, error) {
	dir := filepath.Join(base, "AgentHome", "Workbenches", "douyin", "Library")
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return nil, errStorage
	}
	release, err := hostfile.TryLock(filepath.Join(dir, "desktop.lock"))
	if err != nil {
		root.Close()
		return nil, errors.New("独立抖音工作台已在运行或数据目录不可用")
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Library{base: base, coord: douyincoord.New(base), root: root, dir: dir, release: release, web: nativeBrowser(), publication: nativePublicationBrowser(), life: ctx, stop: cancel}
	if err = l.read("session.bin", &l.session); err != nil || l.session.Account != "" && (!profileID.MatchString(l.session.Profile) || l.session.Revision == "") {
		l.Close()
		return nil, errStorage
	}
	return l, nil
}
func (l *Library) Close() {
	l.stop()
	l.profileUse.Lock()
	defer l.profileUse.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = l.closeWindow()
	l.release()
	l.root.Close()
}
func (l *Library) read(name string, v any) error {
	st, err := l.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return errStorage
	}
	data, err := l.root.ReadFile(name)
	if err != nil {
		return errStorage
	}
	raw, err := workbenchlink.Protect(filepath.Join(l.dir, name), data, false)
	if err != nil || json.Unmarshal(raw, v) != nil {
		return errStorage
	}
	return nil
}
func (l *Library) save(name string, v any) error {
	st, err := l.root.Lstat(name)
	if err == nil && !st.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return errStorage
	}
	data, err := json.Marshal(v)
	if err != nil {
		return errStorage
	}
	path := filepath.Join(l.dir, name)
	enc, err := workbenchlink.Protect(path, data, true)
	if err != nil || hostfile.WritePrivate(path, enc) != nil {
		return errStorage
	}
	return nil
}
func cacheName(account string) string {
	return fmt.Sprintf("catalog-%x.bin", sha256.Sum256([]byte(account)))
}
func (l *Library) setSession(s session) error {
	if l.BeforeChange != nil {
		if err := l.BeforeChange(); err != nil {
			return err
		}
	}
	s.Revision = rand.Text()
	if e := l.save("session.bin", s); e != nil {
		return e
	}
	l.retirePreview()
	if l.cancelInteraction != nil {
		l.cancelInteraction()
	}
	l.stopAuto("")
	l.session = s
	return nil
}
func (l *Library) profilePath(key string) string { return filepath.Join(l.dir, "Profiles", key) }
func (l *Library) closeWindow() error {
	if l.win == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err := l.win.Close(ctx)
	l.win, l.attempt, l.profile, l.verifying = nil, "", "", false
	if err != nil {
		return errors.New("专属登录窗口未正常关闭，请重新核对登录")
	}
	return nil
}
func (l *Library) status() status {
	s := status{State: "disconnected", Revision: l.session.Revision, Available: true, Attempt: l.attempt, Verifying: l.verifying}
	if l.session.Account != "" {
		s.State = "saved"
		s.Works = true
		s.Publish = l.session.Publish
		s.Comments = l.session.Comments
		s.Likes = s.Comments && l.session.Likes
		s.Replies = s.Comments && l.session.Replies
		s.Notices = l.session.NoticeAccount != ""
	}
	return s
}

func (l *Library) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var q request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "请求格式无效", 400)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if q.Action == "set_publish" && q.AllowPublish {
		http.Error(w, "平台投稿已暂停", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	detach := context.AfterFunc(l.life, cancel)
	defer detach()
	defer cancel()
	value, err := l.handle(ctx, q)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		code, key := 400, "read_failed"
		if errors.Is(err, errSession) {
			code = 409
		}
		if errors.Is(err, sb.ErrDouyinWebLoginRequired) {
			key = "douyin_video_login_required"
		}
		w.WriteHeader(code)
		value = map[string]string{"error": err.Error(), "code": key}
	}
	_ = json.NewEncoder(w).Encode(value)
}

func (l *Library) handle(ctx context.Context, q request) (any, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if q.Action == "status" {
		return l.status(), nil
	}
	if q.Revision != l.session.Revision {
		return nil, errSession
	}
	// Only one native browser operation may own the profile. Disconnect
	// and permission changes remain available during media reads.
	if q.Action == "begin" || q.Action == "verify" || q.Action == "notice-enable" || q.Action == "notice-sync" || q.Action == "sync" || q.Action == "next" || q.Action == "read" && q.Mode == "sync" {
		if !l.profileUse.TryLock() {
			return nil, errPreviewBusy
		}
		defer l.profileUse.Unlock()
	}
	switch q.Action {
	case "pending", "locate", "locate-comment", "inspect-receipt", "note-receipt", "continue-receipt":
		return l.pendingReceipts(ctx, q)
	case "history":
		return l.importHistory(ctx, q)
	case "begin", "verify":
		if !q.Approve || l.win != nil {
			return nil, errSession
		}
		key := rand.Text()
		verify := q.Action == "verify"
		if verify {
			if l.session.Account == "" {
				return nil, errSession
			}
			key = l.session.Profile
		}
		if l.BeforeChange != nil && l.session.Account != "" {
			if e := l.BeforeChange(); e != nil {
				return nil, e
			}
		}
		l.retirePreview()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		w, e := l.web.open(l.life, l.profilePath(key), verify)
		if e != nil {
			return nil, errors.New("未能打开专属 Edge 窗口，请检查 Edge 安装及工作台目录")
		}
		l.stopAuto("")
		l.win, l.profile, l.attempt, l.verifying = w, key, rand.Text(), verify
	case "confirm", "cancel":
		if l.win == nil || q.Attempt != l.attempt {
			return nil, errSession
		}
		if q.Action == "cancel" {
			return l.statusAfter(l.closeWindow())
		}
		return l.statusAfter(l.confirm(ctx))
	case "disconnect":
		if e := l.closeWindow(); e != nil {
			return nil, e
		}
		return l.statusAfter(l.setSession(session{}))
	case "auto-status", "auto-start", "auto-stop", "reply-preview", "reply-start", "reply-stop":
		return l.autoAction(ctx, q)
	case "notice-check":
		return l.checkNotice(ctx, q)
	case "notice-enable", "notice-disable", "notice-list", "notice-sync":
		if l.session.Account == "" || l.win != nil {
			return nil, errSession
		}
		return l.noticeAction(ctx, q)
	case "set_publish":
		if l.session.Account == "" || l.win != nil {
			return nil, errSession
		}
		s := l.session
		s.Publish = q.AllowPublish
		return l.statusAfter(l.setSession(s))
	case "interactions":
		if _, err := l.active(); err != nil {
			return nil, err
		}
		s := l.session
		s.Likes, s.Replies = q.AllowLikes, q.AllowReplies
		return l.statusAfter(l.setSession(s))
	case "reply", "like", "unlike", "check-like":
		return l.interactLocked(ctx, q)
	case "authorize":
		if l.session.Account == "" || l.win != nil {
			return nil, errSession
		}
		s := l.session
		s.Comments = q.Comments
		if !s.Comments {
			s.Likes, s.Replies = false, false
		}
		return l.statusAfter(l.setSession(s))
	case "catalog", "sync", "next", "read":
		if l.session.Account == "" || l.win != nil {
			return nil, errSession
		}
		return l.browse(ctx, q)
	default:
		return nil, errors.New("不支持该操作")
	}
	return l.status(), nil
}
func (l *Library) statusAfter(err error) (status, error) { return l.status(), err }

func (l *Library) confirm(ctx context.Context) error {
	key := l.profile
	if l.verifying {
		if err := l.closeWindow(); err != nil {
			return err
		}
		_, err := l.liveWorks(ctx, sb.DouyinCreatorWorksRequest{})
		if err != nil {
			return err
		}
		return l.setSession(l.session)
	}
	if !l.win.Active() {
		return errors.New("登录窗口已关闭，请取消后重新登录")
	}
	page, e := l.win.VerifyCreatorWorks(ctx)
	if e != nil || page.Account == "" || page.PageKey == "" {
		return errProof
	}
	if e = l.closeWindow(); e != nil {
		return e
	}
	var c catalog
	if e = l.read(cacheName(page.Account), &c); e != nil {
		return e
	}
	if e = c.add(page, true); e != nil {
		return e
	}
	if e = l.save(cacheName(page.Account), &c); e != nil {
		return e
	}
	l.syncCovers(ctx, page)
	return l.setSession(session{Account: page.Account, Profile: key})
}
