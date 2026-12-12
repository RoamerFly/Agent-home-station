package websession

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGuardHostRejectsForeignHostNames(t *testing.T) {
	handler := GuardHost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), "")
	cases := []struct {
		host string
		want int
	}{
		{"127.0.0.1:8082", http.StatusNoContent},
		{"localhost:8082", http.StatusNoContent},
		{"[::1]:8082", http.StatusNoContent},
		{"evil.example.test", http.StatusForbidden},
		{"127.0.0.1.evil.example.test:8082", http.StatusForbidden},
		{"", http.StatusForbidden},
	}
	for _, tc := range cases {
		request := httptest.NewRequest(http.MethodGet, "/api/local/home", nil)
		request.Host = tc.host
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, request)
		if res.Code != tc.want {
			t.Fatalf("host %q returned %d, want %d", tc.host, res.Code, tc.want)
		}
	}
}

func TestExpiredSessionCannotAuthorizeFollowupOrProtectedRoute(t *testing.T) {
	const origin = "https://owner.example.test"
	store, err := New("synthetic-password", origin, "fixture_session")
	if err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRequest(http.MethodPost, origin+"/api/login", strings.NewReader(`{"password":"synthetic-password"}`))
	login.Header.Set("Content-Type", "application/json")
	login.Header.Set("Origin", origin)
	res := httptest.NewRecorder()
	store.Login(res, login)
	cookies := res.Result().Cookies()
	if res.Code != http.StatusOK || len(cookies) != 1 {
		t.Fatalf("login failed: %d", res.Code)
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge != int(lifetime/time.Second) {
		t.Fatal("unexpected session cookie attributes")
	}
	next := httptest.NewRequest(http.MethodPost, origin+"/api/apps/fixture/connections", nil)
	next.AddCookie(cookie)
	id, session, ok := store.Lookup(next)
	if !ok || session.CSRF == "" {
		t.Fatal("initial session lookup failed")
	}
	next.Header.Set("Origin", origin)
	next.Header.Set("X-CSRF-Token", session.CSRF)
	session.expires = time.Now().Add(-time.Second)
	store.sessions[id] = session
	res = httptest.NewRecorder()
	store.Protect(func(http.ResponseWriter, *http.Request) { t.Fatal("expired session reached the operation") })(res, next)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("expired session returned %d", res.Code)
	}
	if _, _, ok := store.Lookup(next); ok || len(store.sessions) != 0 {
		t.Fatal("expired session survived a follow-up lookup")
	}
}

func TestProtectDistinguishesStaleTokenFromForeignOrigin(t *testing.T) {
	const origin = "http://127.0.0.1:8082"
	store, err := New("synthetic-password", origin, "fixture_session")
	if err != nil {
		t.Fatal(err)
	}
	session := httptest.NewRecorder()
	if !store.AutoLogin(session, httptest.NewRequest(http.MethodGet, origin+"/api/session", nil)) {
		t.Fatal("local session not created")
	}
	cookie := session.Result().Cookies()[0]
	token := session.Header().Get("X-CSRF-Token")
	handler := store.Protect(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for _, tc := range []struct {
		name, origin, token, code string
		status                    int
	}{
		{"stale token", origin, "stale", "csrf_mismatch", http.StatusForbidden},
		{"foreign origin", "https://foreign.example", token, "", http.StatusForbidden},
		{"current token", origin, token, "", http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, origin+"/api/local/settings", nil)
			req.AddCookie(cookie)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("X-CSRF-Token", tc.token)
			res := httptest.NewRecorder()
			handler(res, req)
			if res.Code != tc.status {
				t.Fatalf("status = %d, want %d", res.Code, tc.status)
			}
			if res.Code == http.StatusForbidden {
				var body map[string]string
				if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body["code"] != tc.code {
					t.Fatalf("unexpected response %q, err %v", res.Body.String(), err)
				}
			}
		})
	}
}
