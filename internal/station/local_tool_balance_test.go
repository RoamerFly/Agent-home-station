package station

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/websession"
)

func TestToolBalanceOwnerAndRevocation(t *testing.T) {
	const id = "media-understanding"
	const origin = "http://127.0.0.1"
	const path = "/api/local/project-tools/" + id + "/balance"
	f := newLocalHomeFixture(t, t.TempDir(), t.TempDir())
	if code, _ := f.request("POST", path, nil, false); code != 401 {
		t.Fatal("anonymous", code)
	}
	f.login()
	if code, _ := f.request("POST", path, nil, false); code != 403 {
		t.Fatal("CSRF", code)
	}
	if code, _ := f.request("POST", "/api/local/project-tools/music/balance", nil, true); code != 404 {
		t.Fatal("unsupported", code)
	}

	home, _, _ := newStationVisionBridgeFixture(t)
	tools := home.projectTools
	host := tools.host
	owner, err := websession.New("synthetic-owner-password", origin, "balance")
	if err != nil {
		t.Fatal(err)
	}
	configure := func(key string) {
		cfg, err := host.store.Configuration(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Values["vision_endpoint"] = json.RawMessage(`"https://api.deepseek.com/v1/chat/completions"`)
		if _, err := host.controller.ConfigureIdle(t.Context(), id, pluginhost.ConfigUpdate{Revision: cfg.Revision, Values: cfg.Values, Secrets: map[string]string{"vision_key": key}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(action string, want int, wantCall bool) {
		t.Helper()
		r := httptest.NewRequest("POST", origin+path, nil)
		r.SetPathValue("id", id)
		login := httptest.NewRecorder()
		if !owner.AutoLogin(login, r) {
			t.Fatal("login")
		}
		r.AddCookie(login.Result().Cookies()[0])
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", login.Header().Get("X-CSRF-Token"))
		calls := 0
		handler := tools.toolBalanceHandler(owner, func(_ *deepseek.Client, ctx context.Context) (deepseek.Balance, error) {
			calls++
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing timeout")
			}
			switch action {
			case "logout":
				owner.Logout(httptest.NewRecorder(), r)
			case "rotate":
				configure("synthetic-owner-replacement")
			case "disable":
				item, err := host.store.Installed(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = host.store.SetEnabled(ctx, id, item.Revision, false); err != nil {
					t.Fatal(err)
				}
			case "error":
				return deepseek.Balance{}, errors.New("synthetic-owner-key-leak")
			}
			return deepseek.Balance{Available: true, Infos: []deepseek.BalanceInfo{{Currency: "CNY", Total: "123.45", Granted: "0", ToppedUp: "123.45"}}}, nil
		})
		out := httptest.NewRecorder()
		handler(out, r)
		body := out.Body.String()
		if out.Code != want || out.Header().Get("Cache-Control") != "no-store" || (calls == 1) != wantCall || calls > 1 || strings.Contains(body, "synthetic-owner") || strings.Contains(body, "123.45") != (want == 200) {
			t.Fatalf("%s code=%d calls=%d body=%s", action, out.Code, calls, body)
		}
	}
	check("third-party", 409, false)
	configure("synthetic-owner-balance")
	check("allowed", 200, true)
	check("error", 502, true)
	check("logout", 409, true)
	check("rotate", 409, true)
	check("disable", 409, true)
	check("disabled", 409, false)
}

func TestToolBalanceCredentials(t *testing.T) {
	for _, endpoint := range []string{"http://api.deepseek.com", "https://api.deepseek.com.example", "https://user@api.deepseek.com", "https://api.deepseek.com/other", "https://api.deepseek.com/?token=x", "https://api.deepseek.com/#key", "https://api.deepseek.com/v1%2fchat/completions"} {
		if officialToolBalanceEndpoint(endpoint) {
			t.Fatal(endpoint)
		}
	}
	cfg := pluginhost.RuntimeConfiguration{Values: map[string]json.RawMessage{"search_backend": json.RawMessage(`"public"`), "search_key": json.RawMessage(`"search-private"`), "vision_key": json.RawMessage(`"vision-private"`)}}
	for _, id := range []string{"web-search", "unrelated"} {
		if _, _, key := balanceCredentials(id, cfg); key != "" {
			t.Fatal("unrelated key selected", id)
		}
	}
	cfg.Values["search_backend"] = json.RawMessage(`"deepseek"`)
	endpoint, _, key := balanceCredentials("web-search", cfg)
	if !officialToolBalanceEndpoint(endpoint) || key != "search-private" {
		t.Fatal("search key not selected")
	}
}
