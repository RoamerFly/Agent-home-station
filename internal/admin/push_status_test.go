package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"wechat-bot/internal/linuxnative"
)

func TestConsolePushAuthentication(t *testing.T) {
	transport := "heartbeat_polling"
	event := "reconnecting"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/events") {
			pos := "12"
			if r.URL.Query().Get("after") == "12" {
				pos = "13"
			}
			json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"cursor": pos, "kind": "account.push", "data": map[string]string{"reason": "auth_required", "state": event}}}, "nextCursor": pos})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"authenticated": true, "connection": "online", "incomingTransport": transport})
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(strings.Repeat("a", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := linuxnative.NewAdmin(linuxnative.Config{URL: server.URL, Account: "test", TokenFile: file})
	if err != nil {
		t.Fatal(err)
	}
	check := func(sender *linuxnative.Sender, want string) {
		t.Helper()
		status := consoleNativeStatus(context.Background(), sender)
		if status.Connection != want || !status.Authenticated {
			t.Fatalf("status %+v, want %s", status, want)
		}
	}
	read := func(after string) {
		t.Helper()
		if _, err := s.Events(t.Context(), after); err != nil {
			t.Fatal(err)
		}
	}
	check(s, "online")
	read("11")
	check(s, "auth_required")
	other, err := s.ForAccount("other")
	if err != nil {
		t.Fatal(err)
	}
	check(other, "online")
	event = "connected"
	read("12")
	check(s, "online")
	event = "reconnecting"
	read("11")
	check(s, "online")
}
