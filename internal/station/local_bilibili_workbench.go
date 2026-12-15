package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	biliapp "wechat-bot/connected-apps/bilibili/adapter"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/biliplatform"
	"wechat-bot/internal/workbench/creatorledger"
)

// Cookie login is independent of the official publication OAuth grant.
// Only the authenticated workstation owner can access this local controller.
type videoPermit = biliplatform.Permit

type biliWorkbench struct {
	receiptSnapshot    func(string) (creatorledger.SharedReceipts, error)
	coordinate         func(mid, work string, in biliWorkbenchInput) (videoPermit, error)
	mu                 sync.Mutex
	browseSync         sync.Mutex
	app                *biliapp.PublicApp
	dir                string
	client             *http.Client
	qr                 *biliQRLogin
	publicWorksMu      sync.RWMutex
	publicWorks        map[string]biliPublicWork
	publicWorksSession [32]byte
	publicWorksMID     string
	backoffMu          sync.Mutex
	backoff            biliBackoff
	backoffLoaded      bool
	recognitionMu      sync.Mutex
	recognitionActive  bool
	recognitionKey     string
	recognitionNext    time.Time
	onLatestWork       func(cookie, mid, id string)
}

var biliBV = regexp.MustCompile(`BV[0-9A-Za-z]{10}`)
var biliInteger = regexp.MustCompile(`^[1-9][0-9]*$`)
var biliRequestID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (h *localHomeService) bilibiliWorkbenchRoutes(s *websession.Store, mux *http.ServeMux, app *biliapp.PublicApp) {
	b := &biliWorkbench{app: app, dir: filepath.Join(h.dataDir, "applications", "bilibili", "workbench"), client: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	h.biliWorkbench = b
	b.interactionRoutes(s, mux, h)
	b.onLatestWork = func(cookie, mid, id string) { b.scheduleLatestRecognition(h, cookie, mid, id) }
	b.powerRoutes(s, mux, h)
	mux.HandleFunc("POST /api/local/apps/bilibili/workbench", s.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		record, err := h.identity.Read()
		if err != nil || record.LocalOwner == nil {
			websession.Fail(w, 409, "请先准备本机主人身份")
			return
		}
		var in biliWorkbenchInput
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		if !websession.Decode(w, r, &in) {
			return
		}
		if in.Kind == "" {
			in.Kind = "video"
		}
		if in.CacheMode != "" {
			b.browse(w, r, h, in)
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		binding, _, _ := s.Lookup(r)
		var out any
		if strings.HasPrefix(in.Action, "login_") {
			if err = b.powerCheck(); err == nil {
				out, err = b.login(r.Context(), in, binding)
			}
		} else {
			if in.Action == "cleanup-block" {
				out, err = b.blockCleanedAuthor(r.Context(), h.dataDir, record.FishID, record.LocalOwner.ID, in)
			} else if in.ReviewReply {
				out, err = b.sendReviewReply(r.Context(), h.dataDir, record.FishID, record.LocalOwner.ID, in)
			} else {
				if in.Kind == "video" && in.CleanupAuthor == "" && (in.Action == "like" || in.Action == "reply" || in.Action == "delete") {
					in.afterHumanWrite = func(mid string) error {
						ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 8*time.Second)
						defer cancel()
						scope := localCheckpointKey("creator-automation-v1", record.FishID, record.LocalOwner.ID, "bilibili", mid)
						return syncBiliHumanAction(ctx, h.dataDir, scope, in)
					}
				}
				out, err = b.execute(r.Context(), in)
				if err == nil && in.CleanupAuthor != "" && biliMap(out)["state"] == "accepted" {
					ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 8*time.Second)
					defer cancel()
					db, openErr := openCreatorLedger(ctx, h.dataDir)
					if openErr == nil {
						defer db.Close()
						mid := biliString(biliMap(out)["account_mid"])
						scope := localCheckpointKey("creator-automation-v1", record.FishID, record.LocalOwner.ID, "bilibili", mid)
						openErr = recordBiliCleanup(ctx, db, scope, in, biliMap(out))
					}
					if openErr != nil {
						biliMap(out)["round_warning"] = "B 站已受理删除，清理记录暂未同步"
					}
				}
			}
		}
		if err != nil {
			websession.Fail(w, 400, err.Error())
			return
		}
		websession.Respond(w, 200, out)
	}))
	b.recognitionRoutes(s, mux, h)
	note := s.Protect(func(w http.ResponseWriter, r *http.Request) { b.workNote(w, r, h) })
	mux.HandleFunc("GET /api/local/apps/bilibili/workbench/work-note/{id}", note)
	mux.HandleFunc("POST /api/local/apps/bilibili/workbench/work-note/{id}", note)
	b.interestRoutes(s, mux, h)
	mux.HandleFunc("GET /api/local/apps/bilibili/workbench/media/{id}/{kind}", s.Protect(b.serveCreatorMedia))
	mux.HandleFunc("GET /api/local/apps/bilibili/workbench/avatar", s.Protect(b.serveCreatorAvatar))
	mux.HandleFunc("GET "+biliCreatorCommentImageRoute, s.Protect(b.serveCreatorCommentImage))
	mux.HandleFunc("POST /api/local/apps/bilibili/workbench/reply-drafts", s.Protect(func(w http.ResponseWriter, r *http.Request) {
		b.draftCreatorReplies(w, r, h)
	}))
	mux.HandleFunc("GET /api/local/apps/bilibili/workbench/qr/{id}", s.Protect(func(w http.ResponseWriter, r *http.Request) {
		binding, _, _ := s.Lookup(r)
		b.mu.Lock()
		defer b.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		if b.qr == nil || b.qr.ID != r.PathValue("id") || b.qr.Binding != binding || time.Now().After(b.qr.Expires) {
			websession.Fail(w, 404, "二维码已失效，请重新生成")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(b.qr.PNG)
	}))
}

type biliWorkbenchInput struct {
	Action          string   `json:"action"`
	CacheMode       string   `json:"cache_mode,omitempty"`
	Kind            string   `json:"kind"`
	DynamicID       string   `json:"dynamic_id"`
	Cursor          string   `json:"cursor"`
	Keyword         string   `json:"keyword"`
	LoginID         string   `json:"login_id"`
	Cookie          string   `json:"cookie"`
	BVID            string   `json:"bvid"`
	Root            string   `json:"root"`
	Target          string   `json:"target,omitempty"`
	Message         string   `json:"message"`
	RequestID       string   `json:"request_id"`
	Page            int      `json:"page"`
	PageSize        int      `json:"page_size"`
	Sort            string   `json:"sort,omitempty"`
	Liked           bool     `json:"liked"`
	AccountMID      string   `json:"account_mid,omitempty"`
	ReviewReply     bool     `json:"review_reply,omitempty"`
	CleanupAuthors  []string `json:"cleanup_authors,omitempty"`
	CleanupAuthor   string   `json:"cleanup_author,omitempty"`
	CleanupByUID    bool     `json:"cleanup_by_uid,omitempty"`
	CleanupThread   bool     `json:"cleanup_thread,omitempty"`
	expectedMID     string
	beforeWrite     func() error
	verifyCleanup   func(map[string]any) error
	afterHumanWrite func(mid string) error
}

type biliSavedSession struct{ Cookie, MID string }

func (b *biliWorkbench) savedSession() biliSavedSession {
	raw, _ := os.ReadFile(filepath.Join(b.dir, "session.json"))
	var v biliSavedSession
	if json.Unmarshal(raw, &v) != nil {
		return biliSavedSession{}
	}
	return v
}

func (b *biliWorkbench) cookie() string {
	return b.savedSession().Cookie
}

type biliResponseError = biliplatform.ResponseError

func biliCommentsClosed(err error) bool { return biliplatform.CommentsClosed(err) }

func (b *biliWorkbench) platformError(err error) error {
	if limit := biliplatform.RateLimit(err); limit != nil {
		return b.throttlePlatform(time.Now(), limit.HTTPStatus, limit.RetryAfter)
	}
	return err
}

func (b *biliWorkbench) api(ctx context.Context, path string, q url.Values, cookie string, post bool) (map[string]any, error) {
	return b.requestAPI(ctx, path, q, cookie, post, "")
}

func (b *biliWorkbench) requestAPI(ctx context.Context, path string, q url.Values, cookie string, post bool, mid string) (map[string]any, error) {
	if err := b.powerCheck(); err != nil {
		return nil, err
	}
	comment := strings.HasPrefix(path, "/x/v2/reply")
	if comment || strings.HasPrefix(path, "/x/v2/dm/") || path == biliCleanupRelationPath || path == biliCleanupBlockPath {
		if pause, active := b.platformBackoff(time.Now()); active {
			return nil, pause
		}
	}
	req, err := biliplatform.NewRequest(ctx, path, q, cookie, post)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if post {
		data, _, err = biliplatform.Submit(b.client, req, q, mid)
	} else {
		var raw []byte
		raw, err = biliplatform.Raw(b.client, req)
		if err == nil {
			data, err = biliplatform.Decode(raw)
		}
	}
	if err != nil {
		return nil, b.platformError(err)
	}
	if comment {
		b.clearExpiredPlatformBackoff()
	}
	return data, nil
}

func biliString(v any) string { return biliplatform.String(v) }
func biliWire(v any) any      { return biliplatform.Wire(v) }

func (b *biliWorkbench) platformReader(cookie string) biliplatform.Get {
	return func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
		return b.api(ctx, path, q, cookie, false)
	}
}

func (b *biliWorkbench) execute(ctx context.Context, in biliWorkbenchInput) (any, error) {
	session := b.savedSession()
	cookie := session.Cookie
	if in.Action != "logout" {
		if err := b.powerCheck(); err != nil {
			if in.Action == "status" && errors.Is(err, errBiliAppPaused) {
				return map[string]any{"logged_in": false, "paused": true, "login_saved": cookie != ""}, nil
			}
			return nil, err
		}
	}
	switch in.Action {
	case "status", "login":
		expected := session.MID
		if in.Action == "login" {
			var err error
			cookie, err = biliplatform.LoginCookie(in.Cookie)
			if err != nil {
				return nil, err
			}
			expected = ""
		}
		if cookie == "" {
			return map[string]any{"logged_in": false}, nil
		}
		profile, err := biliplatform.FetchProfile(ctx, b.platformReader(cookie), cookie, expected)
		if errors.Is(err, biliplatform.ErrSignedOut) {
			return map[string]any{"logged_in": false}, nil
		}
		if err != nil {
			return nil, err
		}
		// A successful online check also restores offline access for older logins.
		if in.Action == "login" || session.MID == "" {
			if err := os.MkdirAll(b.dir, 0700); err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(biliSavedSession{Cookie: cookie, MID: profile.MID})
			if err := hostfile.WritePrivate(filepath.Join(b.dir, "session.json"), raw); err != nil {
				return nil, err
			}
		}
		if in.Action == "login" {
			b.qr = nil
			b.publicWorksMu.Lock()
			b.publicWorks = nil
			b.publicWorksMu.Unlock()
		}
		return map[string]any{"logged_in": true, "name": profile.Name, "mid": profile.MID, "avatar": biliCreatorAvatarPath(profile.Avatar)}, nil
	case "logout":
		b.qr = nil
		b.publicWorksMu.Lock()
		b.publicWorks = nil
		b.publicWorksMu.Unlock()
		if err := os.Remove(filepath.Join(b.dir, "session.json")); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return map[string]any{"logged_in": false}, nil
	}
	if in.Action != "works" && in.Action != "video" && in.Action != "comments" && in.Action != "thread" && in.Action != "like" && in.Action != "reply" && in.Action != "delete" && in.Action != "cleanup-check" {
		return nil, errors.New("未知B站操作")
	}
	if cookie == "" {
		return nil, errors.New("请先连接B站账号，读取我的作品")
	}
	profile, err := biliplatform.FetchProfile(ctx, b.platformReader(cookie), cookie, session.MID)
	if err != nil {
		return nil, err
	}
	mid, nav := profile.MID, profile.Nav
	if in.expectedMID != "" && in.expectedMID != mid || in.AccountMID != "" && in.AccountMID != mid {
		return nil, errors.New("B 站账号已变化")
	}
	if in.Action == "cleanup-check" {
		if in.AccountMID != mid {
			return nil, errors.New("请先核对当前 B 站账号")
		}
		return b.checkCleanupAuthors(ctx, cookie, mid, nav, in.CleanupAuthors)
	}
	var cleanupRecord biliCleanupRecord
	if in.CleanupAuthor != "" {
		if in.Action != "delete" || in.Kind != "video" || in.AccountMID != mid ||
			!validCreatorWorkID("bilibili", in.BVID) || !biliInteger.MatchString(in.CleanupAuthor) || in.CleanupAuthor == mid {
			return nil, errors.New("空间清理的评论或作者无效")
		}
		in.verifyCleanup = func(row map[string]any) error {
			if biliCommentAuthor(row) != in.CleanupAuthor {
				return errBiliCleanupChanged
			}
			if !in.CleanupByUID {
				relation, err := b.readCleanupRelation(ctx, cookie, mid, in.CleanupAuthor, nav)
				if err != nil {
					return err
				}
				if relation != "blocked" {
					return errBiliCleanupChanged
				}
			}
			event := biliEvent(in.BVID, in.Target, in.Root, mid, row)
			cleanupRecord = biliCleanupRecord{UID: in.CleanupAuthor, Name: event.Author, SentAt: event.Time}
			return nil
		}
	}
	if in.Kind == "" {
		in.Kind = "video"
	}
	if in.Kind != "video" && in.Kind != "dynamic" {
		return nil, errors.New("请选择我的视频或我的动态")
	}
	if in.Action == "delete" && (in.Kind != "video" || in.AccountMID != mid || !biliInteger.MatchString(in.Target)) {
		return nil, errors.New("请选择当前账号作品下要删除的评论")
	}
	if in.Action == "works" {
		return b.myWorks(ctx, in, cookie, mid, nav)
	}
	var content biliOwnContent
	if in.Kind == "video" && (in.Action == "comments" || in.Action == "thread") {
		if work := b.catalogWork(cookie, mid, in.BVID); biliInteger.MatchString(work.aid) {
			content = biliOwnContent{OID: work.aid, Type: "1"}
		}
	}
	if content.OID == "" {
		content, err = b.ownedContent(ctx, in, cookie, mid)
		if err != nil {
			return nil, err
		}
	}
	if in.Action == "video" {
		return biliWire(content.Data), nil
	}
	if !biliInteger.MatchString(content.OID) || !biliInteger.MatchString(content.Type) {
		return nil, errors.New("该作品暂未提供评论区")
	}
	bvid := biliBV.FindString(in.BVID)
	if in.Action == "like" || in.Action == "reply" || in.Action == "delete" {
		if !biliRequestID.MatchString(in.RequestID) {
			return nil, errors.New("写操作需要稳定请求编号")
		}
		if !biliInteger.MatchString(in.Root) || in.Target != "" && !biliInteger.MatchString(in.Target) {
			return nil, errors.New("请选择自己作品下的主评论")
		}
		if in.Action == "reply" && (strings.TrimSpace(in.Message) == "" || len(in.Message) > 12000) {
			return nil, errors.New("请提供主评论编号和回复正文")
		}
		// Claim immediately before the platform write, after read-only validation.
		path := b.operationReceiptPath(in.RequestID)
		normalized := in
		normalized.Cookie = ""
		normalized.BVID = bvid
		args, _ := json.Marshal(normalized)
		job := biliplatform.Interaction{
			Path: path, Args: args, MID: mid, BVID: bvid, Action: in.Action, Kind: in.Kind, DynamicID: in.DynamicID, Root: in.Root, Target: in.Target, RequestID: in.RequestID, Liked: in.Liked, Automatic: in.expectedMID != "",
			Before: in.beforeWrite, After: in.afterHumanWrite,
			Skipped: func(err error) bool {
				return errors.Is(err, errBiliCleanupChanged) || errors.Is(err, errBiliCleanupThread)
			},
			Paused: func(err error) bool {
				var pause biliBackoff
				return errors.As(err, &pause) || errors.Is(err, errBiliAppPaused)
			},
			Missing: biliCommentTargetUnavailable,
			Write: func(before func() error) (map[string]any, error) {
				in.beforeWrite = before
				return b.write(ctx, in, content, cookie, mid)
			},
		}
		if b.coordinate != nil {
			job.Claim = func(work string) (videoPermit, error) { return b.coordinate(mid, work, in) }
		}
		if in.verifyCleanup != nil {
			job.Cleanup = func() any { cleanupRecord.DeletedAt = time.Now().UnixMilli(); return cleanupRecord }
		}
		return job.Execute(ctx)
	}
	path, q, page, err := biliplatform.CommentPage(content.OID, content.Type, in.Action, in.Root, in.Sort, in.Page, in.PageSize)
	if err != nil {
		return nil, err
	}
	in.Page = page
	data, err := b.api(ctx, path, q, cookie, false)
	if biliCommentsClosed(err) {
		return map[string]any{"comments_closed": true}, nil
	}
	if err == nil && in.Action == "comments" && in.Kind == "video" {
		err = b.recordCreatorCommentReceipts(ctx, mid, bvid, data)
	}
	if in.Action == "thread" && in.Kind == "video" && in.Page == 1 {
		rows, _ := data["replies"].([]any)
		emptyThread := err == nil && len(rows) == 0 && biliplatform.ValidRoot(biliMap(data["root"]), content.OID, content.Type, in.Root)
		var pause biliBackoff
		if emptyThread || errors.As(err, &pause) {
			if local := b.recentBiliThreadReplies(ctx, mid, bvid, in.Root, time.Now()); len(local) > 0 {
				if data == nil {
					data = map[string]any{}
				}
				data["local_replies"] = local
				if err != nil {
					data["thread_warning"] = err.Error()
					err = nil
				}
			}
		}
	}
	rows, _ := data["replies"].([]any)
	for _, raw := range rows {
		biliAddCommentMedia(biliMap(raw))
	}
	return biliWire(data), err
}

func (b *biliWorkbench) operationReceiptPath(requestID string) string {
	hash := sha256.Sum256([]byte(requestID))
	return filepath.Join(b.dir, "operations", hex.EncodeToString(hash[:])+".json")
}

func (b *biliWorkbench) write(ctx context.Context, in biliWorkbenchInput, content biliOwnContent, cookie, mid string) (map[string]any, error) {
	csrf := biliplatform.CSRF(cookie)
	if csrf == "" {
		return nil, errors.New("登录缺少 bili_jct，请重新连接")
	}
	live, already, err := b.creatorCommentTarget(ctx, cookie, mid, content, in)
	if err != nil {
		return nil, err
	}
	if in.verifyCleanup != nil {
		if err := in.verifyCleanup(live); err != nil {
			return nil, err
		}
	}
	if already {
		return map[string]any{"already_replied": true}, nil
	}
	target := in.Target
	if target == "" {
		target = in.Root
	}
	if in.Action == "like" && biliplatform.MatchReaction(biliString(live["action"]), in.Liked) {
		matched := map[string]any{"already_liked": in.Liked, "already_unliked": !in.Liked}
		if count := biliString(live["like"]); count == "0" || biliInteger.MatchString(count) {
			matched["like"] = count
		}
		return matched, nil
	}
	write := biliplatform.CommentWrite{Action: in.Action, OID: content.OID, Type: content.Type, Root: in.Root, Target: target, Liked: in.Liked, Message: strings.TrimSpace(in.Message)}
	path, q, err := write.Form(csrf)
	if err != nil {
		return nil, err
	}
	if in.beforeWrite != nil {
		if err := in.beforeWrite(); err != nil {
			return nil, err
		}
	}
	result, err := b.requestAPI(ctx, path, q, cookie, true, mid)
	if in.Action == "delete" && biliplatform.TargetMissing(err) {
		return map[string]any{"already_deleted": true}, nil
	}
	if in.Action != "reply" {
		return result, err
	}
	if err == nil && result != nil {
		reply := biliMap(result["reply"])
		if reply == nil && biliInteger.MatchString(biliCommentID(result, "rpid")) {
			reply = map[string]any{
				"rpid_str": biliCommentID(result, "rpid"), "root_str": in.Root,
				"parent_str": target, "ctime": time.Now().Unix(), "mid": mid,
				"content": map[string]any{"message": strings.TrimSpace(in.Message)},
			}
			result["reply"] = reply
		}
		biliAddCommentMedia(reply)
	}
	return result, err
}
