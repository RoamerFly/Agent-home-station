package station

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	biliapp "wechat-bot/connected-apps/bilibili/adapter"
	"wechat-bot/internal/websession"
)

func TestBiliWorkbenchOwnerRoute(t *testing.T) {
	base := t.TempDir()
	f := newLocalHomeFixture(t, filepath.Join(base, "data"), filepath.Join(base, "workspace"))
	if _, err := f.handler.home.identity.InitializeLocal(); err != nil {
		t.Fatal(err)
	}
	owner, err := websession.New("synthetic-local-password", "", "bili-test-session")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", owner.Login)
	policyDir := filepath.Join(base, "bili-policy")
	app := biliapp.New(policyDir)
	f.handler.home.bilibiliWorkbenchRoutes(owner, mux, app)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	client := &localHomeFixture{t: t, server: server, client: &http.Client{Jar: jar}}
	const route = "/api/local/apps/bilibili/workbench"
	if code, _ := client.request("POST", route, map[string]string{"action": "status"}, false); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	client.login()
	if code, _ := client.request("POST", route, map[string]string{"action": "logout"}, false); code != 403 {
		t.Fatalf("CSRF: %d", code)
	}
	if code, out := client.request("POST", route, map[string]string{"action": "status"}, true); code != 200 || out["logged_in"] != false {
		t.Fatalf("status: %d %v", code, out)
	}
	const power = "/api/local/apps/bilibili/power"
	if code, out := client.request("GET", power, nil, false); code != 200 || out["enabled"] != true || out["login_saved"] != false {
		t.Fatalf("initial application switch: %d %v", code, out)
	}
	b := f.handler.home.biliWorkbench
	if err := os.MkdirAll(b.dir, 0700); err != nil {
		t.Fatal(err)
	}
	session := []byte(`{"Cookie":"SESSDATA=synthetic; bili_jct=synthetic; DedeUserID=123","MID":"123"}`)
	if err := os.WriteFile(filepath.Join(b.dir, "session.json"), session, 0600); err != nil {
		t.Fatal(err)
	}
	pause := map[string]any{"enabled": false, "revision": 0}
	if code, _ := client.request("POST", power, pause, false); code != 403 {
		t.Fatalf("unauthenticated mutation: %d", code)
	}
	if code, out := client.request("POST", power, pause, true); code != 200 || out["enabled"] != false || out["login_saved"] != true {
		t.Fatalf("pause: %d %v", code, out)
	}
	if code, out := client.request("POST", route, map[string]string{"action": "status"}, true); code != 200 || out["paused"] != true || out["login_saved"] != true {
		t.Fatalf("paused status: %d %v", code, out)
	}
	if code, out := client.request("POST", route, map[string]string{"action": "works"}, true); code != 400 || !strings.Contains(out["error"].(string), "已暂停") {
		t.Fatalf("paused works request: %d %v", code, out)
	}
	if state, err := biliapp.New(policyDir).Power(); err != nil || state.Enabled || state.Revision != 1 {
		t.Fatalf("pause did not persist: %+v %v", state, err)
	}
	if code, _ := client.request("POST", power, map[string]any{"enabled": true, "revision": 0}, true); code != 409 {
		t.Fatalf("stale switch write accepted: %d", code)
	}
	if code, out := client.request("POST", power, map[string]any{"enabled": true, "revision": 1}, true); code != 200 || out["enabled"] != true || out["login_saved"] != true {
		t.Fatalf("resume: %d %v", code, out)
	}
}

type biliWorkbenchTransport func(*http.Request) (*http.Response, error)

func (f biliWorkbenchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBiliWorkbenchLoginReplyReplayAndPrecision(t *testing.T) {
	b := &biliWorkbench{dir: t.TempDir()}
	posts := 0
	b.client = &http.Client{Transport: biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		payload := `{"code":0,"data":{}}`
		switch r.URL.Path {
		case "/x/web-interface/nav":
			payload = `{"code":0,"data":{"isLogin":true,"uname":"测试账号","mid":123}}`
		case "/x/web-interface/view":
			payload = `{"code":0,"data":{"aid":42,"owner":{"mid":123},"bvid":"BV1GJ411x7h7","title":"测试"}}`
		case "/x/v2/reply/reply":
			payload = `{"code":0,"data":{"root":{"rpid":9007199254740993,"oid":42,"type":1,"root":0}}}`
		case "/x/v2/reply/add":
			posts++
			_ = r.ParseForm()
			if r.Form.Get("root") != "9007199254740993" || r.Form.Get("parent") != r.Form.Get("root") || r.Form.Get("oid") != "42" || r.Form.Get("csrf") != "synthetic-csrf" {
				t.Fatalf("wrong reply target: %v", r.Form)
			}
			payload = `{"code":0,"data":{"rpid":9007199254740995}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}
	login, err := b.execute(t.Context(), biliWorkbenchInput{Action: "login", Cookie: "SESSDATA=synthetic-session; bili_jct=synthetic-csrf; DedeUserID=123"})
	if err != nil || strings.Contains(string(mustBiliJSON(login)), "synthetic") {
		t.Fatalf("login leaked or failed: %v %v", login, err)
	}
	in := biliWorkbenchInput{Action: "reply", BVID: "BV1GJ411x7h7", Root: "9007199254740993", Message: "测试回复", RequestID: "synthetic-request"}
	out, err := b.execute(t.Context(), in)
	if err != nil || !strings.Contains(string(mustBiliJSON(out)), `"rpid":"9007199254740995"`) {
		t.Fatalf("lost precision or reply: %v %v", out, err)
	}
	b = &biliWorkbench{dir: b.dir, client: b.client}
	if _, err = b.execute(t.Context(), in); err != nil || posts != 1 {
		t.Fatalf("restart replayed post: %d %v", posts, err)
	}
	in.Message = "changed"
	if _, err = b.execute(t.Context(), in); err == nil || posts != 1 {
		t.Fatal("changed request replayed")
	}
}

func mustBiliJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }

func TestBiliWorkbenchClosedCommentsAndReopenedRetry(t *testing.T) {
	readCode := 12061
	writes := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply":
			return fmt.Sprintf(`{"code":%d,"message":"UP主已关闭评论区"}`, readCode)
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"root":{"rpid":2,"oid":42,"type":1,"root":0,"mid":321},"replies":[]}}`
		case "/x/v2/reply/action":
			writes++
			if writes == 1 {
				return `{"code":12061,"message":"UP主已关闭评论区"}`
			}
			return `{"code":0,"data":{}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	const work = "BV1GJ411x7h7"
	for _, code := range []int{12002, 12061} {
		readCode = code
		out, err := b.execute(t.Context(), biliWorkbenchInput{Action: "comments", BVID: work})
		if err != nil || biliMap(out)["comments_closed"] != true {
			t.Fatalf("closure %d: %+v %v", code, out, err)
		}
	}
	in := biliWorkbenchInput{Action: "like", BVID: work, Target: "2", Root: "2", Liked: true, RequestID: "synthetic-reopen"}
	for _, want := range []string{"comments_closed", "accepted", "accepted"} {
		out, err := b.execute(t.Context(), in)
		if err != nil || biliMap(out)["state"] != want {
			t.Fatalf("want %s after closure: %+v %v", want, out, err)
		}
	}
	if writes != 2 {
		t.Fatalf("accepted action resubmitted: %d writes", writes)
	}
}

func TestBiliWorkbenchUncertainLikeNeverReplays(t *testing.T) {
	b := &biliWorkbench{dir: t.TempDir()}
	posts := 0
	b.client = &http.Client{Transport: biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			posts++
			return nil, context.DeadlineExceeded
		}
		payload := `{"code":0,"data":{"aid":42,"owner":{"mid":123}}}`
		if r.URL.Path == "/x/v2/reply/reply" {
			payload = `{"code":0,"data":{"root":{"rpid":9007199254740993,"oid":42,"type":1,"root":0}}}`
		}
		if r.URL.Path == "/x/web-interface/nav" {
			payload = `{"code":0,"data":{"isLogin":true,"mid":123}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}
	_, err := b.execute(t.Context(), biliWorkbenchInput{Action: "login", Cookie: "SESSDATA=synthetic; bili_jct=synthetic; DedeUserID=123"})
	if err != nil {
		t.Fatal(err)
	}
	in := biliWorkbenchInput{Action: "like", BVID: "BV1GJ411x7h7", Liked: true, Root: "9007199254740993", RequestID: "uncertain"}
	for range 2 {
		out, err := b.execute(t.Context(), in)
		if err != nil || out.(map[string]any)["state"] != "unknown" {
			t.Fatalf("uncertain result: %v %v", out, err)
		}
	}
	if posts != 1 {
		t.Fatalf("post replayed %d times", posts)
	}
}

func TestBiliWorkbenchRequestEncoding(t *testing.T) {
	b := &biliWorkbench{client: &http.Client{Transport: biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "SESSDATA=test" || r.Header.Get("Origin") != "https://www.bilibili.com" {
			t.Fatal("missing platform headers")
		}
		_ = r.ParseForm()
		if r.Form.Get("message") != "你好 + & 测试" {
			t.Fatal("form corrupted")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":-101,"message":"账号未登录"}`))}, nil
	})}}
	_, err := b.api(t.Context(), "/x/v2/reply/add", url.Values{"message": {"你好 + & 测试"}}, "SESSDATA=test", true)
	if err == nil || !strings.Contains(err.Error(), "-101") {
		t.Fatalf("lost API code: %v", err)
	}
}
