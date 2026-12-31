package linuxnative

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginExecutionScope(t *testing.T) {
	id := strings.Repeat("a1", 32)
	for _, tt := range []struct {
		name, slot, scope, connection string
		authenticated, want           bool
	}{
		{"online", "desktop", id, "online", true, true},
		{"old client", "desktop", "", "online", true, false},
		{"unverified", "desktop", id, "online", false, false},
		{"wrong account", "second", id, "online", true, false},
		{"offline", "desktop", id, "reconnecting", true, false},
		{"short", "desktop", id[:60], "online", true, false},
		{"uppercase", "desktop", strings.ToUpper(id), "online", true, false},
		{"bad digest", "desktop", strings.Repeat("z", 64), "online", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Error("identity must be read-only")
				}
				json.NewEncoder(w).Encode(map[string]any{"id": tt.slot, "authenticated": tt.authenticated, "connection": tt.connection, "executionScope": tt.scope})
			}))
			defer srv.Close()
			base, err := loopbackURL(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			s := &Sender{base: base, account: "desktop", client: srv.Client()}
			ctx := context.Background()
			got, err := s.ExecutionScope(ctx)
			if (err == nil) != tt.want || (tt.want && got != id) || (!tt.want && got != "") {
				t.Fatalf("unexpected scope result %v", err)
			}
			status, err := s.Status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(status)
			if err != nil || strings.Contains(strings.ToLower(string(raw)), "scope") || strings.Contains(string(raw), id) {
				t.Fatal("exposed login identity")
			}
		})
	}
}

func TestIdentityReadSkipsHistoricalSummary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("identityOnly") != "true" {
			t.Error("full status requested")
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "desktop", "authenticated": true, "connection": "online", "executionScope": strings.Repeat("ba", 32)})
	}))
	defer srv.Close()
	base, err := loopbackURL(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := &Sender{base: base, account: "desktop", client: srv.Client()}
	if _, err = s.ExecutionScope(context.Background()); err != nil {
		t.Fatal(err)
	}
}
