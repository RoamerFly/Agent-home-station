package admin

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/websession"
)

func TestOwnerModelQuery(t *testing.T) {
	const origin = "http://127.0.0.1"
	for _, kind := range []string{"catalogue", "balance"} {
		for _, change := range []string{"logout", "rotate", "stable"} {
			t.Run(kind+"-"+change, func(t *testing.T) {
				auth, err := websession.New("synthetic-owner-password", origin, "test-query")
				if err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				path := filepath.Join(dir, "provider-key")
				if err := os.WriteFile(path, []byte("unchanged"), 0600); err != nil {
					t.Fatal(err)
				}
				config := defaults()
				config.APIKey = "synthetic-admin-credential"
				s := &Server{manager: &Manager{config: config, dir: dir}, auth: auth}
				request := httptest.NewRequest("POST", origin+"/api/billing/balance", strings.NewReader("{}"))
				if kind == "catalogue" {
					request = httptest.NewRequest("GET", origin+"/api/model/models", nil)
				}
				login := httptest.NewRecorder()
				if !auth.AutoLogin(login, request) {
					t.Fatal("login")
				}
				request.AddCookie(login.Result().Cookies()[0])
				request.Header.Set("Origin", origin)
				request.Header.Set("X-CSRF-Token", login.Header().Get("X-CSRF-Token"))
				request.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				calls := 0
				trigger := func() {
					calls++
					switch change {
					case "logout":
						auth.Logout(httptest.NewRecorder(), request)
					case "rotate":
						s.manager.mu.Lock()
						s.manager.config.APIKey = "synthetic-new-credential"
						s.manager.mu.Unlock()
					}
				}
				if kind == "catalogue" {
					s.modelCatalogue(func(*deepseek.Client, context.Context) ([]string, error) {
						trigger()
						return []string{"test-model-123"}, nil
					})(w, request)
				} else {
					s.modelBalance(func(*deepseek.Client, context.Context) (deepseek.Balance, error) {
						trigger()
						return deepseek.Balance{Infos: []deepseek.BalanceInfo{{Total: "123.45"}}}, nil
					})(w, request)
				}
				if calls != 1 || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatal(calls, w.Code, w.Body)
				}
				if change == "stable" {
					if w.Code != 200 || !strings.Contains(w.Body.String(), "123") {
						t.Fatal(w.Code, w.Body)
					}
				} else if w.Code != 409 || strings.Contains(w.Body.String(), "123") || s.manager.balance.id != "" {
					t.Fatal(w.Code, w.Body)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "unchanged" {
					t.Fatal("metadata query changed worker credential")
				}
			})
		}
	}
}
