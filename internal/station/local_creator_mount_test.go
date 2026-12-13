package station

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	biliapp "wechat-bot/connected-apps/bilibili/adapter"
	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
)

func TestCreatorRoutesRequireRegisteredApplication(t *testing.T) {
	for _, installed := range []string{"none", "bilibili", "douyin", "both"} {
		t.Run(installed, func(t *testing.T) {
			var providers []apphost.Registration
			if installed == "bilibili" || installed == "both" {
				providers = append(providers, biliapp.New(t.TempDir()).Registration())
			}
			if installed == "douyin" || installed == "both" {
				providers = append(providers, douyinapp.NewWebOnly(nil).Registration())
			}
			reg, err := apphost.New(providers...)
			if err != nil {
				t.Fatal(err)
			}
			handler, err := NewLocalHomeHandlerWithApps(t.TempDir(), t.TempDir(), "synthetic-local-password", "", reg)
			if err != nil {
				t.Fatal(err)
			}
			defer handler.Close()
			for app, routes := range map[string][]string{
				"bilibili": {"GET /creator-rounds", "POST /creator-rounds", "GET /workbench/usage", "GET /space-cleanup", "GET /danmaku-likes", "POST /workbench"},
				"douyin":   {"GET /creator-rounds", "POST /creator-rounds", "GET /workbench/usage", "POST /workbench/comments"},
				"wechat":   {"GET /creator-rounds", "GET /workbench/usage"},
			} {
				for _, route := range routes {
					method, path, _ := strings.Cut(route, " ")
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, httptest.NewRequest(method, "/api/local/apps/"+app+path, nil))
					want := http.StatusNotFound
					// The station GET / fallback makes unsupported POST paths return 405.
					if method == http.MethodPost {
						want = http.StatusMethodNotAllowed
					}
					if _, ok := reg.Lookup(app); ok {
						want = http.StatusUnauthorized
					}
					if rec.Code != want {
						t.Errorf("%s %s: got %d, want %d", app, route, rec.Code, want)
					}
				}
			}
		})
	}
}
