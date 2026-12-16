package admin

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"net/http"
	"sync/atomic"

	"wechat-bot/internal/websession"
)

//go:embed desktop.js
var desktopScript []byte

// NewDesktopHandler uses the same account console, without the legacy
// unauthenticated desktop handoff or station home. Only the first browser
// presenting this launch's fragment may establish the console session.
func NewDesktopHandler(m *Manager, host, token string, lifetime http.HandlerFunc) (http.Handler, error) {
	origin := "http://" + host
	auth, err := websession.New(rand.Text(), origin, "wechat_"+rand.Text())
	if err != nil {
		return nil, err
	}
	console, err := newConsoleHandler(m, auth, true, true)
	if err != nil {
		return nil, err
	}
	var used atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		deny := func() { http.Error(w, "请从微信工作台重新打开", http.StatusForbidden) }
		if r.Host != host || (r.Method != http.MethodGet && r.Header.Get("Origin") != origin) {
			deny()
			return
		}
		if r.URL.Path == "/desktop.js" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write(desktopScript)
			return
		}
		if r.URL.Path == "/desktop-entry" && r.Method == http.MethodPost {
			if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Workbench")), []byte(token)) != 1 || !used.CompareAndSwap(false, true) || !auth.AutoLogin(w, r) {
				deny()
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if _, _, ok := auth.Lookup(r); !ok {
			if r.Method == http.MethodGet && r.URL.Path == "/" {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>微信工作台</title></head><body><script data-launch src="/desktop.js"></script></body></html>`))
				return
			}
			deny()
			return
		}
		if r.URL.Path == "/session" && r.Method == http.MethodPost {
			lifetime(w, r)
			return
		}
		console.ServeHTTP(w, r)
	}), nil
}
