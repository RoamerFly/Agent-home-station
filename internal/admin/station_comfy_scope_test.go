package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStationComfyScopeAndLegacyRun(t *testing.T) {
	f, tools := managedAccountPair(t)
	p := tools[0]
	scope := p.stationComfyScope()
	if scope == "" || scope == tools[1].stationComfyScope() {
		t.Fatal("account not isolated")
	}
	start := p.trace
	next := start
	next.TraceID = "next-request"
	p.SetTrace(next)
	if scope != p.stationComfyScope() {
		t.Fatal("scope changed across turns")
	}
	next.Sender = "other"
	p.SetTrace(next)
	if other := p.stationComfyScope(); other == "" || other == scope {
		t.Fatal("sender not isolated")
	}
	next = start
	next.Thread = "other@chatroom"
	p.SetTrace(next)
	if other := p.stationComfyScope(); other == "" || other == scope {
		t.Fatal("thread not isolated")
	}
	p.SetTrace(start)
	for _, raw := range []string{`{"action":"job","wechat_scope":"forged"}`, `{"action":"job","legacy_job_id":"fake"}`} {
		if _, err := p.callStationComfy(t.Context(), json.RawMessage(raw)); err == nil || err.Error() != "station_comfy_arguments_invalid" {
			t.Fatalf("scope passed by model: %v", err)
		}
	}
	id, foreign := strings.Repeat("a", 64), strings.Repeat("c", 64)
	now := time.Now().UTC()
	task := agentTask{ID: "legacy-render", Account: start.Account, Thread: start.Thread, Sender: start.Sender, State: "waiting", Actions: []taskAction{
		{Tool: "station_comfy", Arguments: `{"action":"run"}`, Result: `{"state":"running","job_id":"` + id + `"}`, State: "running", At: now},
		{Tool: "station_comfy", Arguments: `{"action":"status"}`, Result: `{"state":"running","job_id":"` + foreign + `"}`, State: "running", At: now},
	}}
	if err := f.manager.agent.task(task); err != nil {
		t.Fatal(err)
	}
	start.TaskID = task.ID
	p.SetTrace(start)
	if p.legacyComfyRun(id) != id || p.legacyComfyRun(foreign) != "" {
		t.Fatal("run proof missing or poll granted access")
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/session" {
			http.SetCookie(w, &http.Cookie{Name: "station", Value: "test"})
			w.Write([]byte(`{"authenticated":true,"csrf":"test"}`))
			return
		}
		var req map[string]any
		if r.URL.Path != "/api/local/project-tools/comfyui/action" || json.NewDecoder(r.Body).Decode(&req) != nil || req["wechat_scope"] != scope {
			t.Error("unscoped request")
			http.Error(w, "denied", 409)
			return
		}
		switch calls.Add(1) {
		case 1:
			if req["legacy_job_id"] != id || req["job_id"] != id {
				t.Error("legacy run proof lost")
			}
		case 2:
			if req["legacy_job_id"] != nil || req["job_action"] != "cancel" {
				t.Error("poll acquired ownership")
			}
		case 3:
			if req["action"] != "run" || req["shared_only"] != true || req["legacy_job_id"] != nil {
				t.Error("run scope incorrect")
			}
		default:
			t.Error("unexpected request")
		}
		resultID := id
		if req["job_action"] == "cancel" {
			resultID = foreign
		}
		w.Write([]byte(`{"result":{"job_id":"` + resultID + `","state":"running"}}`))
	}))
	defer server.Close()
	t.Setenv("AGENT_STATION_URL", server.URL)
	for _, args := range []string{`{"action":"status","job_id":"` + id + `"}`, `{"action":"job","job_action":"cancel","job_id":"` + foreign + `"}`, `{"action":"run","workflow_id":"smoke"}`} {
		if _, err := p.callStationComfy(t.Context(), json.RawMessage(args)); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 {
		t.Fatal("missing requests")
	}
	task.CorrectionAt = now.Add(time.Second)
	if err := f.manager.agent.task(task); err != nil {
		t.Fatal(err)
	}
	if p.legacyComfyRun(id) != "" {
		t.Fatal("old run survived correction")
	}
	task.State = "cancelled"
	if err := f.manager.agent.task(task); err != nil {
		t.Fatal(err)
	}
	if p.stationComfyScope() != "" {
		t.Fatal("cancelled task retained scope")
	}
}

func TestStationComfyRechecksBeforeStaging(t *testing.T) {
	_, p := trustedAgent(t)
	scope := p.stationComfyScope()
	id := "work-" + strings.Repeat("a", 64)
	data := []byte("synthetic image")
	digest := sha256.Sum256(data)
	var checks, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/local/project-tools/comfyui/action":
			if checks.Add(1) != 2 {
				http.Error(w, "denied", 409)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]string{"artifact_id": id, "job_id": strings.Repeat("a", 64), "wechat_scope": scope}})
		case "/api/local/artifacts/" + id:
			reads.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"artifact_id": id, "filename": "synthetic.png", "sha256": hex.EncodeToString(digest[:]), "status": "registered", "bytes": len(data)})
		case "/api/local/artifacts/" + id + "/download":
			reads.Add(1)
			w.Write(data)
		default:
			t.Error("unexpected path")
		}
	}))
	defer server.Close()
	for _, want := range []int32{0, 2} {
		out, err := p.attachStationComfyArtifact(t.Context(), stationToolSession{BaseURL: server.URL}, id)
		if out != "" || err == nil || err.Error() != "station_comfy_artifact_not_authorized" || reads.Load() != want {
			t.Fatal(out, err, reads.Load())
		}
	}
	if checks.Load() != 3 {
		t.Fatal("missing second check")
	}
}
