package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"wechat-bot/internal/companion"
)

func TestYuERequestsUseNativeAccountRatherThanQuotedTrace(t *testing.T) {
	f := setup(t)
	want := accountDirectory(f.manager.native.Account())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Wechat-Agent-Account") != want {
			t.Error("missing server-derived account binding")
		}
		w.Header().Set("X-Wechat-Agent-Account", want)
		w.Write([]byte(`{"ready":true,"bridge_version":9}`))
	}))
	defer server.Close()
	{
		legacySpeechFixture := readLegacySpeechTestConfig(t, f.manager)
		legacySpeechFixture.YuEEnabled = true
		legacySpeechFixture.YuEEndpoint = server.URL
		legacySpeechFixture.YuEToken = "synthetic-scope-token"
		writeLegacySpeechMigrationFixture(t, f.manager, legacySpeechFixture)
	}
	installLegacyLocalMusicPlugin(t, f.manager)
	p := &permittedTools{manager: f.manager, trace: companion.Input{Account: "quoted-other-account"}}
	if _, _, e := p.yueRequest(legacyLocalMusicAdminContext(t, f.manager), "GET", "/health", nil, ""); e != nil {
		t.Fatal(e)
	}
}

func TestYuEWrongAccountStopsBeforeClaimingOrSubmittingGeneration(t *testing.T) {
	for _, withHeader := range []bool{true, false} {
		t.Run(map[bool]string{true: "response_header", false: "error_body"}[withHeader], func(t *testing.T) {
			posts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					posts++
				}
				if withHeader {
					w.Header().Set("X-Wechat-Agent-Account", accountDirectory("other"))
				}
				w.WriteHeader(http.StatusConflict)
				w.Write([]byte(`{"error":"music_account_scope_mismatch","private":"not-to-be-returned"}`))
			}))
			defer server.Close()
			f := setup(t)
			{
				legacySpeechFixture := readLegacySpeechTestConfig(t, f.manager)
				legacySpeechFixture.YuEEnabled = true
				legacySpeechFixture.YuEEndpoint = server.URL
				legacySpeechFixture.YuEToken = "synthetic-scope-token"
				writeLegacySpeechMigrationFixture(t, f.manager, legacySpeechFixture)
			}
			installLegacyLocalMusicPlugin(t, f.manager)
			p, _, _ := f.manager.toolAccess()
			p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "filehelper", Sender: "owner", TraceID: "wrong-account-request"})
			health := p.probeYuE(context.Background())
			if health.Ready || health.State != "account_scope_mismatch" {
				t.Fatal(health)
			}
			_, e := p.callYuE(context.Background(), "music_local_start", json.RawMessage(`{"title":"晚风归家","style":"warm female pop","lyrics":"[verse]\n迎着晚风回家","duration_seconds":60,"kind":"voice"}`))
			_, code := safeToolFailure(e)
			if code != "yue_account_scope_mismatch" || posts != 0 || len(f.manager.agent.data.Operations) != 0 || len(f.manager.agent.list("test", "filehelper")) != 0 {
				t.Fatal(e, posts)
			}
		})
	}
}

func TestYuESharedProgressDoesNotReadPrivateAudio(t *testing.T) {
	f := setup(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Wechat-Agent-Account", accountDirectory("test"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/jobs/scoped-job":
			w.Write([]byte(`{"id":"scoped-job","state":"completed","recipe":{"lyrics":"private"},"voice_profile_id":"private"}`))
		case "/jobs/old-job":
			w.Write([]byte(`{"id":"old-job","state":"running","lyrics":"private"}`))
		case "/jobs/wrong-job":
			w.Write([]byte(`{"id":"foreign","state":"queued"}`))
		default:
			t.Error("unexpected transport", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer server.Close()
	config := readLegacySpeechTestConfig(t, f.manager)
	config.YuEEnabled, config.YuEEndpoint, config.YuEToken = true, server.URL, "synthetic-test-token"
	writeLegacySpeechMigrationFixture(t, f.manager, config)
	installLegacyLocalMusicPlugin(t, f.manager)
	f.manager.config.Companion.Permissions.SendFile = true
	access := &permittedTools{manager: f.manager, trace: companion.Input{Channel: "wechat", Account: "test", Thread: "filehelper", Sender: "observer", TraceID: "fresh"}}
	task := agentTask{ID: "task-a", Account: "test", Thread: "filehelper", Sender: "requester", State: "waiting", MusicJob: "scoped-job"}
	if err := f.manager.agent.task(task); err != nil {
		t.Fatal(err)
	}
	f.manager.agent.mu.Lock()
	for _, id := range []string{"scoped-job", "old-job", "wrong-job"} {
		f.manager.agent.data.Operations[id] = agentOperation{ID: id, Thread: "filehelper", Tool: "music_local_start", State: "succeeded", Result: `{"id":"` + id + `"}`}
	}
	f.manager.agent.mu.Unlock()
	for _, id := range []string{"scoped-job", "old-job"} {
		if _, err := access.newLocalMusicPluginPolicy(t.Context(), "GET", "/jobs/"+id+"/audio", nil, ""); err == nil {
			t.Errorf("unbound audio read %s", id)
		}
		raw, err := access.callYuE(t.Context(), "music_local_status", json.RawMessage(`{"job_id":"`+id+`","kind":"file"}`))
		var state map[string]any
		if err != nil || json.Unmarshal([]byte(raw), &state) != nil || state["id"] != id || state["state"] == nil || len(state) != 2 {
			t.Errorf("expected only shared state, got %s %v", raw, err)
		}
	}
	if out, err := access.callYuE(t.Context(), "music_local_status", json.RawMessage(`{"job_id":"wrong-job"}`)); err == nil || out != "" {
		t.Error("wrong job status", out, err)
	}
	access.trace.Sender = task.Sender
	if _, err := access.newLocalMusicPluginPolicy(t.Context(), "GET", "/jobs/scoped-job/audio", nil, ""); err != nil {
		t.Fatal(err)
	}
	task.ID = "task-b"
	if err := f.manager.agent.task(task); err != nil {
		t.Fatal(err)
	}
	if _, err := access.newLocalMusicPluginPolicy(t.Context(), "GET", "/jobs/scoped-job/audio", nil, ""); err == nil {
		t.Error("ambiguous task selected")
	}
}
