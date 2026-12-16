package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"wechat-bot/internal/companion"
)

func TestStationToolRechecksRoleAfterCatalogue(t *testing.T) {
	for _, action := range []string{"status", "restart", "repair", "enable", "overview"} {
		t.Run(action, func(t *testing.T) {
			f, p := trustedAgent(t)
			var writes, catalogues atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/session" {
					http.SetCookie(w, &http.Cookie{Name: "station", Value: "test"})
					w.Write([]byte(`{"authenticated":true,"csrf":"test"}`))
					return
				}
				if r.Method != http.MethodGet {
					writes.Add(1)
					return
				}
				catalogues.Add(1)
				// A former owner can still be a workspace member. Never
				// use the earlier owner's right to restart a busy service.
				c := f.manager.agent.config()
				c.OwnerIDs = nil
				if action == "overview" {
					c.Host.Mode = "disabled"
				}
				if err := f.manager.agent.save(c); err != nil {
					t.Error(err)
				}
				w.Write([]byte(`{"tools":[{"id":"web-search","installed":true,"enabled":true,"revision":3,"state":"running"}]}`))
			}))
			defer server.Close()
			t.Setenv("AGENT_STATION_URL", server.URL)
			if action == "overview" {
				view, err := p.ToolOverview(t.Context())
				if err != nil || view != nil {
					t.Fatal(view, err)
				}
			} else {
				reply, err := p.callStationTool(t.Context(), action, json.RawMessage(`{"tool_id":"web-search","execution_host":"station"}`))
				if err == nil || err.Error() != "station_tool_not_authorized" || reply != "" {
					t.Fatal(reply, err)
				}
			}
			if writes.Load() != 0 || catalogues.Load() != 1 {
				t.Fatal("unexpected requests", writes.Load(), catalogues.Load())
			}
		})
	}
}

func TestStationToolInactiveTaskCannotManageLocalPackage(t *testing.T) {
	f, p := trustedAgent(t)
	installPublicWebFixture(t, f)
	p.trace.TaskID = "missing-task"
	for _, id := range []string{"web-search", "music-bridge"} {
		args, _ := json.Marshal(map[string]string{"tool_id": id, "execution_host": "wechat"})
		if reply, err := p.callStationTool(t.Context(), "start", args); err == nil || err.Error() != "station_tool_not_authorized" || reply != "" {
			t.Fatal(id, reply, err)
		}
	}
}

func TestStationToolMusicPackageRespectsBridgeOwner(t *testing.T) {
	f, p := trustedAgent(t)
	c := f.manager.agent.config()
	c.OwnerIDs = nil
	if err := f.manager.agent.save(c); err != nil {
		t.Fatal(err)
	}
	if !p.workspaceExecutionAllowed() || p.privileged() {
		t.Fatal("expected workspace member")
	}
	for _, action := range []string{"stop", "repair", "restart"} {
		reply, err := p.callStationTool(t.Context(), action, json.RawMessage(`{"tool_id":" music ","execution_host":"wechat"}`))
		if reply != "" || err == nil || err.Error() != "wechat_music_control_requires_owner" {
			t.Fatal(action, reply, err)
		}
	}
	for _, code := range []string{"managed_service_owner_busy", "tool_busy_wait_for_completion", "private-fixture"} {
		err := wechatToolControlError(errors.New(code))
		if strings.Contains(err.Error(), "private-fixture") || code != "private-fixture" && err.Error() != "tool_busy_wait_for_completion" {
			t.Fatal(err)
		}
	}
}

func TestMusicServiceStatusHidesVoiceAndPrivateFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" || r.Method != http.MethodGet {
			t.Error("unexpected action")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ready":true,"bridge_version":13,"singing_voice_profile":"private-fixture"}`))
	}))
	defer server.Close()
	f := setup(t)
	cfg := readLegacySpeechTestConfig(t, f.manager)
	cfg.YuEEnabled, cfg.YuEEndpoint, cfg.YuEToken = true, server.URL, "synthetic-only"
	writeLegacySpeechMigrationFixture(t, f.manager, cfg)
	installLegacyLocalMusicPlugin(t, f.manager)
	p, _, err := f.manager.toolAccess()
	if err != nil {
		t.Fatal(err)
	}
	defer p.hub.Close()
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "filehelper", Sender: "synthetic", TraceID: "status"})

	f.manager.mu.Lock()
	f.manager.config.Companion.Permissions.SendVoice = false
	f.manager.config.Companion.Permissions.SendFile = false
	f.manager.mu.Unlock()
	for _, name := range []string{"music_local_start", "music_sampling_options", "music_reference_inspect", "music_rvc_start", "music_lyrics_compare"} {
		if p.enabled(name) {
			t.Fatal("read-only member can call", name)
		}
	}
	if !p.enabled("music_local_status") {
		t.Fatal("cannot query existing job")
	}
	raw, err := p.Call(t.Context(), "music_service_status", json.RawMessage(`{}`))
	if err != nil || strings.Contains(raw, "private-fixture") || !strings.Contains(raw, `"bridge_version":13`) || !strings.Contains(raw, `"ready":true`) {
		t.Fatal(raw, err)
	}
	h := yueHealth{State: "bridge_unavailable", Message: "private-fixture", SingingVoiceProfile: "private-fixture"}
	b, _ := json.Marshal(h.agentStatus())
	if strings.Contains(string(b), "private-fixture") || !strings.Contains(string(b), "bridge_unavailable") {
		t.Fatal(string(b))
	}
}

func TestMusicServiceWindowsPreflightPrecedesLaunch(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows supervisor")
	}
	_, p, _ := musicServiceFixture(t)
	p.trace.TaskID = "missing-task"
	// This fixture has no launch registration. Reaching launch would
	// return a registration error instead of rejecting the inactive task.
	if _, err := p.controlMusicService(t.Context(), "start"); err == nil || err.Error() != "music_local_request_not_authorized" {
		t.Fatal(err)
	}
}
