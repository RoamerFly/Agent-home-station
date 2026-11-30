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

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/websession"
)

// Cookie login is independent of the official publication OAuth grant.
// Only the authenticated workstation owner can access this local controller.
type biliWorkbench struct {
	mu     sync.Mutex
	dir    string
	client *http.Client
}

var biliBV = regexp.MustCompile(`BV[0-9A-Za-z]{10}`)
var biliInteger = regexp.MustCompile(`^[1-9][0-9]*$`)
var biliRequestID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (h *localHomeService) bilibiliWorkbenchRoutes(s *websession.Store, mux *http.ServeMux) {
	b := &biliWorkbench{dir: filepath.Join(h.dataDir, "applications", "bilibili", "workbench"), client: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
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
		b.mu.Lock()
		defer b.mu.Unlock()
		out, err := b.execute(r.Context(), in)
		if err != nil {
			websession.Fail(w, 400, err.Error())
			return
		}
		websession.Respond(w, 200, out)
	}))
}

type biliWorkbenchInput struct {
	Action    string `json:"action"`
	Cookie    string `json:"cookie"`
	BVID      string `json:"bvid"`
	Root      string `json:"root"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Page      int    `json:"page"`
	PageSize  int    `json:"page_size"`
	Liked     bool   `json:"liked"`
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

func (b *biliWorkbench) cookie() string {
	raw, _ := os.ReadFile(filepath.Join(b.dir, "session.json"))
	var v struct{ Cookie string }
	_ = json.Unmarshal(raw, &v)
	return v.Cookie
}

func (b *biliWorkbench) api(ctx context.Context, path string, q url.Values, cookie string, post bool) (map[string]any, error) {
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
		return nil, errors.New("B站连接失败；写操作结果未确认，请先查看平台记录")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("B站接口 HTTP %d", resp.StatusCode)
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
		return nil, fmt.Errorf("B站返回 %d：%s", *env.Code, env.Message)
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
			raw, _ := json.Marshal(map[string]string{"Cookie": cookie})
			if err := hostfile.WritePrivate(filepath.Join(b.dir, "session.json"), raw); err != nil {
				return nil, err
			}
		}
		return map[string]any{"logged_in": true, "name": nav["uname"], "mid": biliString(nav["mid"])}, nil
	case "logout":
		if err := os.Remove(filepath.Join(b.dir, "session.json")); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return map[string]any{"logged_in": false}, nil
	}
	bvid := biliBV.FindString(in.BVID)
	if bvid == "" {
		return nil, errors.New("请提供 BV号或包含BV号的视频链接")
	}
	if in.Action != "video" && in.Action != "comments" && in.Action != "thread" && in.Action != "like" && in.Action != "reply" {
		return nil, errors.New("未知B站操作")
	}
	if in.Action == "like" || in.Action == "reply" {
		if cookie == "" {
			return nil, errors.New("请先连接B站账号")
		}
		if !biliRequestID.MatchString(in.RequestID) {
			return nil, errors.New("写操作需要稳定请求编号")
		}
		if in.Action == "reply" && (!biliInteger.MatchString(in.Root) || strings.TrimSpace(in.Message) == "" || len(in.Message) > 12000) {
			return nil, errors.New("请提供主评论编号和回复正文")
		}
		// Claim before any network write. An uncertain submission is never replayed.
		hash := sha256.Sum256([]byte(in.RequestID))
		path := filepath.Join(b.dir, "operations", hex.EncodeToString(hash[:])+".json")
		normalized := in
		normalized.Cookie = ""
		normalized.BVID = bvid
		args, _ := json.Marshal(normalized)
		fp := sha256.Sum256(append([]byte(biliCookieValue(cookie, "DedeUserID")), args...))
		fingerprint := hex.EncodeToString(fp[:])
		if raw, err := os.ReadFile(path); err == nil {
			var saved map[string]any
			if json.Unmarshal(raw, &saved) != nil {
				return nil, errors.New("原操作记录无法读取")
			}
			if saved["fingerprint"] != fingerprint {
				return nil, errors.New("请求编号已用于其他操作或账号")
			}
			return saved, nil
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		pending := map[string]any{"state": "unknown", "request_id": in.RequestID, "fingerprint": fingerprint, "bvid": bvid, "action": in.Action}
		raw, _ := json.Marshal(pending)
		if err := hostfile.WritePrivate(path, raw); err != nil {
			return nil, err
		}
		data, err := b.write(ctx, in, bvid, cookie)
		if err != nil {
			pending["error"] = err.Error()
		} else {
			pending["state"] = "accepted"
			pending["result"] = biliWire(data)
		}
		raw, _ = json.Marshal(pending)
		if err := hostfile.WritePrivate(path, raw); err != nil {
			return nil, errors.New("平台操作已执行，回执保存失败；请先核对平台记录")
		}
		return pending, nil
	}
	video, err := b.video(ctx, bvid, cookie)
	if err != nil {
		return nil, err
	}
	if in.Action == "video" {
		return biliWire(video), nil
	}
	if in.Page == 0 {
		in.Page = 1
	}
	if in.PageSize == 0 {
		in.PageSize = 20
	}
	if in.Page < 1 || in.PageSize < 1 || in.PageSize > 30 {
		return nil, errors.New("页码需大于0；B站评论协议每页1至30条")
	}
	q := url.Values{"oid": {biliString(video["aid"])}, "type": {"1"}, "pn": {fmt.Sprint(in.Page)}, "ps": {fmt.Sprint(in.PageSize)}, "sort": {"2"}}
	path := "/x/v2/reply"
	if in.Action == "thread" {
		if !biliInteger.MatchString(in.Root) || in.PageSize > 20 {
			return nil, errors.New("楼中楼需要主评论编号，每页最多20条")
		}
		q.Set("root", in.Root)
		path += "/reply"
	}
	data, err := b.api(ctx, path, q, cookie, false)
	return biliWire(data), err
}

func (b *biliWorkbench) write(ctx context.Context, in biliWorkbenchInput, bvid, cookie string) (map[string]any, error) {
	video, err := b.video(ctx, bvid, cookie)
	if err != nil {
		return nil, err
	}
	csrf := biliCookieValue(cookie, "bili_jct")
	if csrf == "" {
		return nil, errors.New("登录缺少 bili_jct，请重新连接")
	}
	q := url.Values{"csrf": {csrf}, "csrf_token": {csrf}}
	if in.Action == "like" {
		q.Set("aid", biliString(video["aid"]))
		q.Set("bvid", bvid)
		q.Set("like", "2")
		if in.Liked {
			q.Set("like", "1")
		}
		return b.api(ctx, "/x/web-interface/archive/like", q, cookie, true)
	}
	// Check the root belongs to this video's primary comment thread.
	thread, err := b.api(ctx, "/x/v2/reply/reply", url.Values{"oid": {biliString(video["aid"])}, "type": {"1"}, "root": {in.Root}, "pn": {"1"}, "ps": {"1"}}, cookie, false)
	if err != nil {
		return nil, err
	}
	root, _ := thread["root"].(map[string]any)
	if biliString(root["rpid"]) != in.Root || biliString(root["oid"]) != biliString(video["aid"]) || biliString(root["root"]) != "0" {
		return nil, errors.New("主评论与该视频不匹配")
	}
	q.Set("oid", biliString(video["aid"]))
	q.Set("type", "1")
	q.Set("root", in.Root)
	q.Set("parent", in.Root)
	q.Set("message", strings.TrimSpace(in.Message))
	q.Set("plat", "1")
	return b.api(ctx, "/x/v2/reply/add", q, cookie, true)
}
