package station

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/localasr"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/websession"
)

func TestLocalVisionDestinationChangeRequiresNewOrClearedKey(t *testing.T) {
	f, host := newLocalVisionConfigurationFixture(t, true)
	in := syntheticLocalVisionInput(0)
	code, state := f.request("PUT", localVisionConfigurationRoute, in, true)
	if code != 200 {
		t.Fatal(code, state)
	}
	in.Revision = int(state["revision"].(float64))
	in.APIKey = ""
	in.Configuration.Endpoint = "https://other.example/chat/completions"
	code, state = f.request("PUT", localVisionConfigurationRoute, in, true)
	if code != 409 {
		t.Fatal(code, state)
	}
	localVisionAssertNoSecrets(t, state)
	current, err := host.store.Configuration(t.Context(), localasr.PluginID)
	if err != nil || current.Revision != in.Revision || localVisionConfigurationFrom(current).Endpoint != syntheticLocalVisionInput(0).Configuration.Endpoint {
		t.Fatal("original lost", err)
	}
	for _, ep := range []string{`"https://other.example/chat/completions"`, `"https://vision.example/new/chat/completions"`, ""} {
		if ep == "" {
			delete(current.Values, "vision_endpoint")
		} else {
			current.Values["vision_endpoint"] = json.RawMessage(ep)
		}
		if _, err = host.store.SaveConfiguration(t.Context(), localasr.PluginID, pluginhost.ConfigUpdate{Revision: current.Revision, Values: current.Values}); err == nil {
			t.Fatal("generic save moved credential", ep)
		}
	}
	in.APIKey = "synthetic-replacement"
	code, state = f.request("PUT", localVisionConfigurationRoute, in, true)
	if code != 200 || state["key_configured"] != true {
		t.Fatal(code, state)
	}
	in.Revision = int(state["revision"].(float64))
	in.APIKey = ""
	in.ClearKey = true
	in.Configuration.Endpoint = "https://third.example/chat/completions"
	code, state = f.request("PUT", localVisionConfigurationRoute, in, true)
	if code != 200 || state["key_configured"] != false {
		t.Fatal(code, state)
	}
	code, state = f.request("GET", localVisionConfigurationRoute+"?view=application", nil, false)
	if code != 200 || state["ready"] != false || len(state) != 2 || state["binding"] != "" {
		t.Fatal(code, state)
	}
}

func TestSharedStationVisionRequestGuards(t *testing.T) {
	const origin = "http://127.0.0.1"
	for _, action := range []string{"ok", "unbound", "stale", "logout", "echo", "error"} {
		t.Run(action, func(t *testing.T) {
			home, images, calls := newStationVisionBridgeFixture(t)
			owner, err := websession.New("synthetic-owner-password", origin, "vision")
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			home.projectTools.visionConfigurationRoutes(owner, mux)
			version, err := home.localStationVisionVersion(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantCalls := 1
			switch action {
			case "unbound":
				version = ""
				wantCalls = 0
			case "stale":
				host := home.projectTools.host
				c, err := host.store.Configuration(t.Context(), localasr.PluginID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = host.controller.ConfigureIdle(t.Context(), localasr.PluginID, pluginhost.ConfigUpdate{Revision: c.Revision, Values: c.Values, Secrets: map[string]string{"vision_key": "synthetic-different-key"}}); err != nil {
					t.Fatal(err)
				}
				wantCalls = 0
			}
			body, _ := json.Marshal(map[string]any{"source": "wechat:fixture", "prompt": "Describe these pixels", "images": images, "tokens": 123, "binding": version})
			r := httptest.NewRequest("POST", origin+localVisionConfigurationRoute+"/observe", bytes.NewReader(body))
			login := httptest.NewRecorder()
			if !owner.AutoLogin(login, r) {
				t.Fatal("login")
			}
			r.AddCookie(login.Result().Cookies()[0])
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-CSRF-Token", login.Header().Get("X-CSRF-Token"))
			post := home.projectTools.visionPost
			home.projectTools.visionPost = func(ctx context.Context, url string, headers map[string]string, raw json.RawMessage, limit int64, timeout time.Duration) (json.RawMessage, error) {
				reply, err := post(ctx, url, headers, raw, limit, timeout)
				switch action {
				case "logout":
					owner.Logout(httptest.NewRecorder(), r)
				case "echo":
					return bytes.ReplaceAll(reply, []byte("synthetic visible image"), []byte(`synthetic-owner-visual\u002dkey`)), nil
				case "error":
					return nil, errors.New("synthetic-owner-visual-key")
				}
				return reply, err
			}
			out := httptest.NewRecorder()
			mux.ServeHTTP(out, r)
			text := out.Body.String()
			ok := action == "ok"
			if *calls != wantCalls || (out.Code == 200) != ok || !ok && out.Code != 409 || strings.Contains(text, "synthetic-owner") || strings.Contains(text, "synthetic visible image") != ok || out.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%d %d %s", *calls, out.Code, text)
			}
		})
	}
}
