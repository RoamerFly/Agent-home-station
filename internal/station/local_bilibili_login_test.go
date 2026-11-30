package station

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBiliWorkbenchQRLoginLifecycle(t *testing.T) {
	b := &biliWorkbench{dir: t.TempDir()}
	polls := 0
	b.client = &http.Client{Transport: biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		raw := ""
		headers := http.Header{}
		switch r.URL.Path {
		case "/x/passport-login/web/qrcode/generate":
			if r.URL.Host != "passport.bilibili.com" {
				t.Fatal("wrong login provider")
			}
			raw = `{"code":0,"data":{"url":"https://passport.bilibili.com/h5-app/passport/login/scan?qrcode_key=synthetic-key","qrcode_key":"synthetic-key"}}`
		case "/x/passport-login/web/qrcode/poll":
			if r.URL.Query().Get("qrcode_key") != "synthetic-key" {
				t.Fatal("wrong poll identity")
			}
			polls++
			switch polls {
			case 1:
				raw = `{"code":0,"data":{"code":86101}}`
			case 2:
				raw = `{"code":0,"data":{"code":86090}}`
			default:
				raw = `{"code":0,"data":{"code":0,"refresh_token":"synthetic-private-token"}}`
				headers.Add("Set-Cookie", "SESSDATA=synthetic-session; Domain=.bilibili.com; Path=/; Secure; HttpOnly")
				headers.Add("Set-Cookie", "bili_jct=synthetic-csrf; Domain=.bilibili.com; Path=/; Secure")
			}
		case "/x/web-interface/nav":
			if r.Header.Get("Cookie") == "" {
				t.Fatal("QR cookie missing from account verification")
			}
			raw = `{"code":0,"data":{"isLogin":true,"mid":123,"uname":"测试账号"}}`
		default:
			t.Fatalf("unexpected login request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})}
	out, err := b.login(t.Context(), biliWorkbenchInput{Action: "login_begin"}, "local-session")
	if err != nil {
		t.Fatal(err)
	}
	begin := out.(map[string]any)
	id := begin["login_id"].(string)
	if _, err := png.Decode(bytes.NewReader(b.qr.PNG)); err != nil {
		t.Fatalf("invalid QR image: %v", err)
	}
	raw, _ := json.Marshal(begin)
	if strings.Contains(string(raw), "synthetic-key") {
		t.Fatal("passport token exposed to frontend")
	}
	if _, err := b.login(t.Context(), biliWorkbenchInput{Action: "login_poll", LoginID: id}, "other-session"); err == nil {
		t.Fatal("another local session polled this login")
	}
	for _, state := range []string{"awaiting_scan", "awaiting_confirmation", "logged_in"} {
		out, err = b.login(t.Context(), biliWorkbenchInput{Action: "login_poll", LoginID: id}, "local-session")
		if err != nil || out.(map[string]any)["state"] != state {
			t.Fatalf("login state %s: %v %v", state, out, err)
		}
		raw, _ = json.Marshal(out)
		if strings.Contains(string(raw), "synthetic-") {
			t.Fatal("credentials in login state")
		}
	}
	if b.qr != nil || !strings.Contains(b.cookie(), "synthetic-session") {
		t.Fatal("completed login not persisted or QR retained")
	}
	if _, err = b.login(t.Context(), biliWorkbenchInput{Action: "login_poll", LoginID: id}, "local-session"); err == nil {
		t.Fatal("completed QR replayed")
	}
	out, err = b.login(t.Context(), biliWorkbenchInput{Action: "login_begin"}, "local-session")
	if err != nil {
		t.Fatal(err)
	}
	id = out.(map[string]any)["login_id"].(string)
	out, err = b.login(t.Context(), biliWorkbenchInput{Action: "login_cancel", LoginID: id}, "local-session")
	if err != nil || out.(map[string]any)["state"] != "cancelled" || b.qr != nil {
		t.Fatal("cancel did not invalidate QR")
	}
	out, err = b.login(t.Context(), biliWorkbenchInput{Action: "login_begin"}, "local-session")
	if err != nil {
		t.Fatal(err)
	}
	id = out.(map[string]any)["login_id"].(string)
	b.qr.Expires = time.Now().Add(-time.Second)
	out, err = b.login(t.Context(), biliWorkbenchInput{Action: "login_poll", LoginID: id}, "local-session")
	if err != nil || out.(map[string]any)["state"] != "expired" || b.qr != nil {
		t.Fatal("expired QR not invalidated")
	}
}
