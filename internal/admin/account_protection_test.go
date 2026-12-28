package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"wechat-bot/internal/linuxnative"
)

func TestProtectionNativeAccount(t *testing.T) {
	var patches, disconnects, events atomic.Int32
	var enabled, failDisconnect atomic.Bool
	enabled.Store(true)
	f, registry := setupAccountsWithNativeRoutes(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/v1/accounts/second":
			if r.Method == "PATCH" {
				var body struct{ AutoConnect *bool }
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.AutoConnect == nil {
					t.Error("missing setting")
					w.WriteHeader(400)
					return true
				}
				enabled.Store(*body.AutoConnect)
				patches.Add(1)
			}
			respond(w, 200, map[string]any{"id": "second", "connection": "disconnected", "autoConnect": enabled.Load()})
		case "/v1/accounts/second/auth/disconnect":
			disconnects.Add(1)
			respond(w, 200, map[string]any{"state": "disconnected", "trustRetained": !failDisconnect.Load()})
		case "/v1/accounts/second/events":
			events.Add(1)
			respond(w, 200, map[string]any{"items": []any{map[string]any{"cursor": "9", "kind": "account.push", "data": map[string]string{"reason": "auth_required", "state": "reconnecting"}}}, "nextCursor": "9"})
		default:
			return false
		}
		return true
	})
	m := registry.lookup("second").manager
	post := func(action string, confirm bool, want int) {
		t.Helper()
		code, data, _ := f.request("POST", "/api/wechat/protection?account=second", map[string]any{"action": action, "account": "second", "confirm": confirm}, true, true)
		if code != want {
			t.Fatalf("%s %d %s", action, code, data)
		}
	}
	post("pause", false, 400)
	if _, err := m.native.Events(t.Context(), "8"); err != nil {
		t.Fatal(err)
	}
	if !m.connectionPaused() || f.manager.connectionPaused() {
		t.Fatal("account gate")
	}
	deadline := time.Now().Add(5 * time.Second)
	for m.BotStatus().LastEvent != "wechat_account_protected" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond * 10)
	}
	v := m.protectionSnapshot()
	if v.Reason != "auth_required" || v.Cursor != 9 || v.Issue != "" || enabled.Load() || disconnects.Load() != 1 || patches.Load() != 1 {
		t.Fatalf("pause: %+v", v)
	}
	if _, err := m.native.Events(t.Context(), "8"); err == nil || events.Load() != 1 {
		t.Fatal("protected event read")
	}
	if err := m.setConnectionRunning(t.Context(), true); err == nil || m.Toggle(true) == nil || m.checkWechatSubmission(t.Context()) == nil {
		t.Fatal("protection bypass")
	}
	if code, _, _ := f.request("POST", "/api/wechat/login?account=second", map[string]any{}, true, true); code != 409 {
		t.Fatal(code)
	}
	code, body, _ := f.request("GET", "/api/wechat/protection-summary", nil, true, false)
	if code != 200 || !strings.Contains(string(body), `"active":1`) || strings.Contains(string(body), "second") {
		t.Fatal(code, string(body))
	}
	// Reopen with a fresh sender. A saved protection must survive boot.
	n, err := f.manager.native.(accountFactory).ForAccount("second")
	if err != nil {
		t.Fatal(err)
	}
	reopened := &Manager{native: n, dir: m.dir}
	reopened.initProtection()
	if !reopened.connectionPaused() || reopened.protectionSnapshot().Reason != "auth_required" {
		t.Fatal("lost persisted block")
	}
	post("release", false, 400)
	post("release", true, 200)
	if m.connectionPaused() || m.Config().Enabled || !enabled.Load() || m.BotStatus().State != "disabled" {
		t.Fatal("implicit start")
	}
	if _, err := m.native.Events(t.Context(), "8"); err != nil || m.connectionPaused() {
		t.Fatal("old event retriggered", err)
	}
	failDisconnect.Store(true)
	post("pause", true, 200)
	if m.protectionSnapshot().Issue == "" || !m.connectionPaused() {
		t.Fatal("silent disconnect failure")
	}
	post("release", true, 409)
	failDisconnect.Store(false)
	post("pause", true, 200)
	post("release", true, 200)
}

func TestProtectionMissedRange(t *testing.T) {
	f, _, _, parent := dailyReportFixture(t)
	m := f.manager
	v := m.protectionSnapshot()
	v.Account = m.native.Account()
	v.Reason = "owner"
	due := parent.Reminder.Due
	m.collectMissed(&v, due.Add(-time.Second))
	if len(v.Missed) != 0 {
		t.Fatal("early")
	}
	m.collectMissed(&v, due.Add(49*time.Hour))
	item := v.Missed[parent.ID]
	if !item.Last.Equal(due.Add(48*time.Hour)) || !item.Due.Equal(due) || item.Text == "" {
		t.Fatal(item)
	}
	v.Reason = ""
	if err := m.storeProtection(v); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(m.protectionPath())
	if err != nil || strings.Contains(string(raw), item.Text) {
		t.Fatal("private reminder copied")
	}
	if err := m.reviewProtection("review", parent.ID, due); err == nil {
		t.Fatal("stale review")
	}
	if err := m.reviewProtection("review", parent.ID, item.Last); err != nil {
		t.Fatal(err)
	}
	current, ok := m.agent.lookupTask(parent.ID, parent.Account, parent.Thread)
	if !ok || !current.Reminder.Due.Equal(due) || current.Reminder.FollowUpTaskID != "" {
		t.Fatal("review modified task")
	}
	v = m.protectionSnapshot()
	v.Reason = "owner"
	m.collectMissed(&v, due.Add(49*time.Hour))
	if len(v.Missed) != 0 {
		t.Fatal("review lost")
	}
	m.collectMissed(&v, due.Add(73*time.Hour))
	if !v.Missed[parent.ID].Due.Equal(due.Add(72 * time.Hour)) {
		t.Fatal("next reminder lost")
	}
}

func TestProtectionAdoptsDisconnectedAccount(t *testing.T) {
	var calls atomic.Int32
	_, a := setupAccountsWithNativeRoutes(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/v1/accounts/second":
			respond(w, 200, map[string]any{"id": "second", "autoConnect": false, "connection": "disconnected"})
		case "/v1/accounts/second/auth/disconnect":
			calls.Add(1)
			respond(w, 200, map[string]any{"state": "disconnected", "trustRetained": true})
		default:
			return false
		}
		return true
	})
	m := a.lookup("second").manager
	if m.protectionSnapshot().Reason != "native_paused" || calls.Load() != 1 || m.checkWechatSubmission(context.Background()) == nil {
		t.Fatal("existing pause not adopted")
	}
}

func TestProtectionCorruptionAndLoginSignals(t *testing.T) {
	var disconnects atomic.Int32
	f, _ := setupAccountsWithNativeRoutes(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/v1/accounts/second":
			respond(w, 200, map[string]any{"id": "second", "autoConnect": r.Method != "PATCH", "connection": "disconnected"})
		case "/v1/accounts/second/auth/disconnect":
			disconnects.Add(1)
			respond(w, 200, map[string]any{"state": "disconnected", "trustRetained": true})
		default:
			return false
		}
		return true
	})
	n, err := f.manager.native.(accountFactory).ForAccount("second")
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{native: n, dir: t.TempDir()}
	if err := os.WriteFile(m.protectionPath(), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	m.initProtection()
	backup, _ := filepath.Glob(m.protectionPath() + ".invalid-*")
	if !m.connectionPaused() || len(backup) != 1 || m.protectionSnapshot().Reason != "record_error" || disconnects.Load() != 1 {
		t.Fatal("damaged record did not fail closed")
	}
	s := &Server{manager: m}
	for _, state := range []string{"expired", "cancelled", "awaiting_approval", "failed"} {
		if s.observeLoginProtection(linuxnative.LoginOperation{State: state}) {
			t.Fatal("false alarm", state)
		}
	}
	if !s.observeLoginProtection(linuxnative.LoginOperation{State: "challenge_required"}) || !s.observeLoginProtection(linuxnative.LoginOperation{Code: "auth_required"}) {
		t.Fatal("challenge ignored")
	}
}
