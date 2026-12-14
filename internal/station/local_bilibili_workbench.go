package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"wechat-bot/internal/workbench/creatorledger"
)

// Cookie login is independent of the official publication OAuth grant.
// Only the authenticated workstation owner can access this local controller.
type videoPermit interface {
	Prior() string
	Reserve() error
	Finish(string) error
	Close()
}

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

func biliCookieValue(cookie, name string) string {
	for _, item := range strings.Split(cookie, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(item), "=")
		if ok && k == name {
			return v
		}
	}
	return ""
}

type biliSavedSession struct{ Cookie, MID string }

func (b *biliWorkbench) savedSession() biliSavedSession {
	raw, _ := os.ReadFile(filepath.Join(b.dir, "session.json"))
	var v biliSavedSession
	_ = json.Unmarshal(raw, &v)
	return v
}

func (b *biliWorkbench) cookie() string {
	return b.savedSession().Cookie
}

type biliResponseError struct {
	code, httpStatus int
	message          string
}

func (e *biliResponseError) Error() string {
	if e.httpStatus != 0 {
		return fmt.Sprintf("B站接口 HTTP %d", e.httpStatus)
	}
	return fmt.Sprintf("B站返回 %d：%s", e.code, e.message)
}

func biliCommentsClosed(err error) bool {
	var response *biliResponseError
	return errors.As(err, &response) && (response.code == 12002 || response.code == 12061)
}

func (b *biliWorkbench) api(ctx context.Context, path string, q url.Values, cookie string, post bool) (map[string]any, error) {
	if err := b.powerCheck(); err != nil {
		return nil, err
	}
	comment := strings.HasPrefix(path, "/x/v2/reply")
	if comment || strings.HasPrefix(path, "/x/v2/dm/") || path == biliCleanupRelationPath || path == biliCleanupBlockPath {
		if pause, active := b.platformBackoff(time.Now()); active {
			return nil, pause
		}
	}
	var body io.Reader
	endpoint := "https://api.bilibili.com" + path
	method := "GET"
	if post {
		method = "POST"
		body = strings.NewReader(q.Encode())
	} else {
		endpoint += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Origin", "https://www.bilibili.com")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if post {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, errors.New("B站连接失败，请检查连接后重试；若已提交互动，请先核对原操作结果")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed || resp.StatusCode == http.StatusTooManyRequests {
		return nil, b.throttlePlatform(time.Now(), resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode != 200 {
		return nil, &biliResponseError{httpStatus: resp.StatusCode}
	}
	var env struct {
		Code    *int           `json:"code"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	dec.UseNumber()
	if dec.Decode(&env) != nil || env.Code == nil {
		return nil, errors.New("B站返回格式无效")
	}
	if *env.Code != 0 {
		return nil, &biliResponseError{code: *env.Code, message: env.Message}
	}
	if comment {
		b.clearExpiredPlatformBackoff()
	}
	return env.Data, nil
}

func biliString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	}
	return ""
}

// IDs can exceed JavaScript's integer precision. Send platform numbers as strings.
func biliWire(v any) any {
	switch x := v.(type) {
	case json.Number:
		return string(x)
	case map[string]any:
		for k, v := range x {
			x[k] = biliWire(v)
		}
	case []any:
		for i, v := range x {
			x[i] = biliWire(v)
		}
	}
	return v
}

func (b *biliWorkbench) video(ctx context.Context, bvid, cookie string) (map[string]any, error) {
	return b.api(ctx, "/x/web-interface/view", url.Values{"bvid": {bvid}}, cookie, false)
}

func (b *biliWorkbench) execute(ctx context.Context, in biliWorkbenchInput) (any, error) {
	cookie := b.cookie()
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
		if in.Action == "login" {
			cookie = strings.TrimSpace(in.Cookie)
			if len(cookie) > 16000 || strings.ContainsAny(cookie, "\r\n") || biliCookieValue(cookie, "SESSDATA") == "" || biliCookieValue(cookie, "bili_jct") == "" {
				return nil, errors.New("请填写含 SESSDATA 和 bili_jct 的 B站 Cookie")
			}
		}
		if cookie == "" {
			return map[string]any{"logged_in": false}, nil
		}
		nav, err := b.api(ctx, "/x/web-interface/nav", nil, cookie, false)
		if err != nil {
			return nil, err
		}
		if nav["isLogin"] != true {
			return map[string]any{"logged_in": false}, nil
		}
		if in.Action == "login" {
			if err := os.MkdirAll(b.dir, 0700); err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(biliSavedSession{Cookie: cookie, MID: biliString(nav["mid"])})
			if err := hostfile.WritePrivate(filepath.Join(b.dir, "session.json"), raw); err != nil {
				return nil, err
			}
			b.qr = nil
		}
		return map[string]any{"logged_in": true, "name": nav["uname"], "mid": biliString(nav["mid"]), "avatar": biliCreatorAvatarPath(biliString(nav["face"]))}, nil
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
	nav, err := b.api(ctx, "/x/web-interface/nav", nil, cookie, false)
	if err != nil {
		return nil, err
	}
	mid := biliString(nav["mid"])
	if nav["isLogin"] != true || !biliInteger.MatchString(mid) {
		return nil, errors.New("B站登录已失效，请重新连接账号")
	}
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
		if !biliInteger.MatchString(in.Root) || in.Target != "" && (!biliInteger.MatchString(in.Target) || in.Kind != "video") {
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
		fp := sha256.Sum256(append([]byte(mid+"\x00"), args...))
		fingerprint := hex.EncodeToString(fp[:])
		if raw, err := os.ReadFile(path); err == nil {
			var saved map[string]any
			if json.Unmarshal(raw, &saved) != nil {
				return nil, errors.New("原操作记录无法读取")
			}
			if saved["fingerprint"] != fingerprint {
				return nil, errors.New("请求编号已用于其他操作或账号")
			}
			if saved["comments_closed"] != true {
				return saved, nil
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		pending := map[string]any{"state": "unknown", "request_id": in.RequestID, "fingerprint": fingerprint, "bvid": bvid, "dynamic_id": in.DynamicID, "kind": in.Kind, "root": in.Root, "target": in.Target, "account_mid": mid, "action": in.Action}
		var permit videoPermit
		if in.Kind == "video" && b.coordinate != nil {
			permit, err = b.coordinate(mid, bvid, in)
			if err != nil {
				return nil, err
			}
			defer permit.Close()
			if in.expectedMID != "" {
				if prior := permit.Prior(); prior != "" {
					return map[string]any{"state": "not_submitted", "existing_outcome": prior}, nil
				}
			}
		}
		if in.Action == "like" {
			pending["liked"] = in.Liked
		}
		check := in.beforeWrite
		started := false
		in.beforeWrite = func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if permit != nil {
				if err := permit.Reserve(); err != nil {
					return err
				}
			}
			if check != nil {
				if err := check(); err != nil {
					return err
				}
			}
			raw, _ := json.Marshal(pending)
			if err := hostfile.WritePrivate(path, raw); err != nil {
				return errors.New("互动操作暂时无法登记")
			}
			started = true
			return nil
		}
		data, err := b.write(ctx, in, content, cookie, mid)
		if permit != nil {
			state := "accepted"
			if err != nil {
				state = "uncertain"
				var pause biliBackoff
				if !started || biliCommentsClosed(err) || biliCommentTargetUnavailable(err) || errors.As(err, &pause) || errors.Is(err, errBiliAppPaused) {
					state = "not_submitted"
				}
			}
			if e := permit.Finish(state); e != nil {
				return nil, errors.New("本机互动记录写入失败，请先核对平台结果")
			}
		}
		if err != nil {
			pending["error"] = err.Error()
			if errors.Is(err, errBiliCleanupChanged) || errors.Is(err, errBiliCleanupThread) {
				pending["cleanup_skipped"] = true
			}
			if biliCommentsClosed(err) {
				pending["comments_closed"] = true
				pending["state"] = "comments_closed"
			}
			if biliCommentTargetUnavailable(err) {
				pending["target_unavailable"] = true
			}
			var pause biliBackoff
			if started && (pending["target_unavailable"] == true || pending["comments_closed"] == true || errors.As(err, &pause) || errors.Is(err, errBiliAppPaused)) {
				// A platform precondition/rate rejection is definitive. The
				// worker may retry after the published wait. Other submission
				// errors retain the existing uncertain receipt.
				if removeErr := os.Remove(path); removeErr == nil || errors.Is(removeErr, os.ErrNotExist) {
					started = false
				}
			}
			if !started && pending["comments_closed"] == true {
				return pending, nil
			}
			if !started {
				pending["state"] = "not_submitted"
				return pending, nil
			}
		} else {
			pending["state"] = "accepted"
			pending["result"] = biliWire(data)
			if in.verifyCleanup != nil {
				cleanupRecord.DeletedAt = time.Now().UnixMilli()
				pending["cleanup_record"] = cleanupRecord
			}
		}
		raw, _ := json.Marshal(pending)
		if err := hostfile.WritePrivate(path, raw); err != nil {
			return nil, errors.New("平台操作已执行，回执保存失败；请先核对平台记录")
		}
		if pending["state"] == "accepted" && in.afterHumanWrite != nil {
			if err := in.afterHumanWrite(mid); err != nil {
				pending["round_warning"] = "平台已接受操作，执行回合暂未同步"
			}
		}
		return pending, nil
	}
	if in.Page == 0 {
		in.Page = 1
	}
	if in.PageSize == 0 {
		in.PageSize = biliCommentPageSize
	}
	if in.Page < 1 || in.PageSize < 1 || in.PageSize > biliCommentPageSize {
		return nil, errors.New("页码需大于0，B站评论每页支持1至20条")
	}
	sort := "2" // Retain the old ordering for callers that did not choose one.
	switch in.Sort {
	case "":
	case "hot":
		sort = "1"
	case "time":
		sort = "0"
	default:
		return nil, errors.New("评论排序需选择热度或时间")
	}
	q := url.Values{"oid": {content.OID}, "type": {content.Type}, "pn": {fmt.Sprint(in.Page)}, "ps": {fmt.Sprint(in.PageSize)}, "sort": {sort}}
	path := "/x/v2/reply"
	if in.Action == "thread" {
		if !biliInteger.MatchString(in.Root) {
			return nil, errors.New("楼中楼需要主评论编号，每页最多20条")
		}
		q.Set("root", in.Root)
		path += "/reply"
	}
	data, err := b.api(ctx, path, q, cookie, false)
	if biliCommentsClosed(err) {
		return map[string]any{"comments_closed": true}, nil
	}
	if err == nil && in.Action == "comments" && in.Kind == "video" {
		err = b.recordCreatorCommentReceipts(ctx, mid, bvid, data)
	}
	if in.Action == "thread" && in.Kind == "video" && in.Page == 1 {
		rows, _ := data["replies"].([]any)
		emptyThread := err == nil && len(rows) == 0 && validBiliThreadRoot(biliMap(data["root"]), content, in.Root)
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
	csrf := biliCookieValue(cookie, "bili_jct")
	if csrf == "" {
		return nil, errors.New("登录缺少 bili_jct，请重新连接")
	}
	q := url.Values{"csrf": {csrf}, "csrf_token": {csrf}}
	target := in.Root
	if in.Target != "" || in.expectedMID != "" {
		row, already, err := b.creatorCommentTarget(ctx, cookie, mid, content, in)
		if err != nil {
			return nil, err
		}
		if in.verifyCleanup != nil {
			if err := in.verifyCleanup(row); err != nil {
				return nil, err
			}
		}
		if already {
			return map[string]any{"already_replied": true}, nil
		}
		if in.Action == "like" && in.expectedMID != "" && biliString(row["action"]) == "1" {
			return map[string]any{"already_liked": true}, nil
		}
		if in.Target != "" {
			target = in.Target
		}
	} else {
		thread, err := b.api(ctx, "/x/v2/reply/reply", url.Values{"oid": {content.OID}, "type": {content.Type}, "root": {in.Root}, "pn": {"1"}, "ps": {"1"}}, cookie, false)
		if err != nil {
			return nil, err
		}
		if !validBiliThreadRoot(biliMap(thread["root"]), content, in.Root) {
			return nil, errors.New("主评论与该视频不匹配")
		}
	}
	if in.beforeWrite != nil {
		if err := in.beforeWrite(); err != nil {
			return nil, err
		}
	}
	q.Set("oid", content.OID)
	q.Set("type", content.Type)
	if in.Action == "delete" {
		q.Set("rpid", target)
		data, err := b.api(ctx, "/x/v2/reply/del", q, cookie, true)
		var response *biliResponseError
		if errors.As(err, &response) && (response.code == 12022 || response.code == 12006) {
			return map[string]any{"already_deleted": true}, nil
		}
		return data, err
	}
	if in.Action == "like" {
		q.Set("rpid", target)
		q.Set("action", "0")
		if in.Liked {
			q.Set("action", "1")
		}
		return b.api(ctx, "/x/v2/reply/action", q, cookie, true)
	}
	q.Set("root", in.Root)
	q.Set("parent", target)
	q.Set("message", strings.TrimSpace(in.Message))
	q.Set("plat", "1")
	result, err := b.api(ctx, "/x/v2/reply/add", q, cookie, true)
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
