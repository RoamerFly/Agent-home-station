package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStationToolLegacySettingsStayPrivate(t *testing.T) {
	_, p := trustedAgent(t)
	// Simulate an older host that ignores the new query and returns full
	// settings even when the client has requested an agent projection.
	view := map[string]any{"id": "external-tools", "name": "External", "installed": true, "enabled": true, "state": "idle", "runtime_ready": true, "revision": 4,
		"voice_profiles": []string{"private-fixture"}, "workflows": []string{"private-fixture"}, "configuration": "private-fixture",
		"reason": "private-fixture", "backends": []any{map[string]any{"name": "同步 HTTP 连接", "kind": "api", "state": "configured", "origin": "https://private-fixture.invalid", "model": "private-fixture", "credential": "api_key", "key_configured": true}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/session" {
			http.SetCookie(w, &http.Cookie{Name: "station", Value: "test"})
			w.Write([]byte(`{"authenticated":true,"csrf":"test"}`))
			return
		}
		if r.URL.Query().Get("view") != "agent" {
			t.Error("requested full settings")
		}
		switch r.URL.Path {
		case "/api/local/project-tools":
			_ = json.NewEncoder(w).Encode(map[string]any{"tools": []any{view}})
		case "/api/local/project-tools/external-tools":
			_ = json.NewEncoder(w).Encode(map[string]any{"tool": view, "repair_state": "needs_configuration", "reason": "private-fixture", "next_action": "configure_tool", "debug": "private-fixture"})
		default:
			t.Error("unexpected path")
		}
	}))
	defer server.Close()
	t.Setenv("AGENT_STATION_URL", server.URL)
	for _, action := range []string{"status", "repair"} {
		reply, err := p.callStationTool(t.Context(), action, json.RawMessage(`{"tool_id":"external-tools","execution_host":"station"}`))
		if err != nil || strings.Contains(reply, "private-fixture") || strings.Contains(reply, "api_key") || !strings.Contains(reply, `"state":"configured"`) || !strings.Contains(reply, `"revision":4`) {
			t.Fatal(action, err, reply)
		}
		if action == "repair" && !strings.Contains(reply, `"next_action":"configure_tool"`) {
			t.Fatal("lost recovery hint")
		}
	}
	overview, err := p.ToolOverview(t.Context())
	raw, _ := json.Marshal(overview)
	if err != nil || strings.Contains(string(raw), "private-fixture") || !strings.Contains(string(raw), "同步 HTTP 连接") {
		t.Fatal(err, string(raw))
	}
}
