package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunningComfyJobDoesNotExhaustTaskNoProgress(t *testing.T) {
	const jobID = "synthetic-render"
	task := agentTask{State: "waiting", Goal: "render a video", Checkpoint: "poll the original job"}
	task.Actions = []taskAction{{Tool: "station_comfy", Arguments: `{"action":"job","job_id":"` + jobID + `"}`, Result: `{"job_id":"` + jobID + `","state":"running","backend_state":"in_progress"}`, State: "running"}}
	for run := 1; run <= repeatedNoProgressLimit+2; run++ {
		task.Runs = run
		if task.stopRepeatedNoProgress("saved_checkpoint") || task.State != "waiting" || task.NoProgressRuns != 0 {
			t.Fatalf("active render was stopped on run %d: %+v", run, task)
		}
	}
	task.Actions = append(task.Actions, taskAction{Tool: "station_comfy", Arguments: `{"action":"job","job_id":"` + jobID + `"}`, Result: `{"job_id":"` + jobID + `","state":"failed"}`, State: "failed"})
	for run := repeatedNoProgressLimit + 3; run < repeatedNoProgressLimit*2+3; run++ {
		task.Runs = run
		stopped := task.stopRepeatedNoProgress("saved_checkpoint")
		if run == repeatedNoProgressLimit*2+2 && (!stopped || task.State != "stopped") {
			t.Fatalf("terminal job did not reenable no-progress guard: %+v", task)
		}
	}
}

func TestComfyProgressQuestionDoesNotChangeScheduledTask(t *testing.T) {
	f, tools := trustedAgent(t)
	id := strings.Repeat("a", 64)
	result := json.RawMessage(`{"job_id":"` + id + `","state":"running","backend_state":"in_progress"}`)
	tools.observeComfyJob("run", "", result)
	current := agentTask{ID: "original", Account: tools.trace.Account, Thread: tools.trace.Thread, Sender: tools.trace.Sender,
		Title: "生成", State: "waiting", Next: time.Now().Add(time.Minute), Actions: []taskAction{tools.comfyObservation}}
	current, err := f.manager.agent.saveTask(current)
	if err != nil {
		t.Fatal(err)
	}
	text := "进度如何？"
	tools.trace.OriginalText = &text
	tools.trace.TraceID = "followup-progress"
	tools.observeComfyJob("job", id, result)
	args := json.RawMessage(`{"state":"waiting","key":"new-key","title":"刷新进度","checkpoint":"等待","delay_seconds":300}`)
	got, err := tools.callAgent(t.Context(), "agent_task", args)
	if err != nil || !strings.Contains(got, `"unchanged":true`) || !strings.Contains(got, `"id":"original"`) {
		t.Fatalf("progress changed task: %s %v", got, err)
	}
	got, err = tools.callReminder(t.Context(), json.RawMessage(`{"action":"create","title":"查进度","text":"看看进度","delay_seconds":180}`))
	if err != nil || !strings.Contains(got, "status_only") {
		t.Fatalf("progress scheduled reminder: %s %v", got, err)
	}
	text = "做好后发给我"
	got, err = tools.callAgent(t.Context(), "agent_task", args)
	if err != nil || !strings.Contains(got, `"unchanged":true`) {
		t.Fatalf("same job created duplicate continuation: %s %v", got, err)
	}
	list := f.manager.agent.active(current.Account, current.Thread)
	if len(list) != 1 || !list[0].Next.Equal(current.Next) || list[0].Title != current.Title {
		t.Fatalf("original timer changed: %+v", list)
	}
	tools.observeComfyJob("run", "", json.RawMessage(`{"job_id":"`+strings.Repeat("b", 64)+`","state":"running"}`))
	if got, err = tools.callAgent(t.Context(), "agent_task", args); err != nil || strings.Contains(got, `"unchanged":true`) {
		t.Fatalf("different job reused original: %s %v", got, err)
	}
}

func TestComfyPollPausesWhenOriginalBackendStopped(t *testing.T) {
	a, err := newAgentControl(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	task := agentTask{ID: "original", State: "waiting", Updated: now, Next: now,
		Actions: []taskAction{{Tool: "station_comfy", Arguments: `{"action":"run"}`, Result: `{"job_id":"original","state":"running"}`, State: "running"}}}
	if err := a.task(task); err != nil {
		t.Fatal(err)
	}
	task, _ = a.lookupTask(task.ID, "", "")
	result := `{"job_id":"original","state":"needs_review","reason":"original_backend_not_running"}`
	if err := a.finishComfyPoll(task, "original", json.RawMessage(`{"action":"job","job_id":"original"}`), result, nil, now); err != nil {
		t.Fatal(err)
	}
	paused, _ := a.lookupTask(task.ID, "", "")
	if paused.State != "needs_review" || !paused.Next.IsZero() || paused.runningComfyJobID() != "" || paused.comfyJobReceipt().JobID != "original" {
		t.Fatalf("offline backend left a running timer: %+v", paused)
	}
}

func TestSchedulerPollsOriginalComfyJobUntilReady(t *testing.T) {
	f, tools := trustedAgent(t)
	f.manager.mu.Lock()
	f.manager.config.Companion.Enabled = true
	f.manager.mu.Unlock()
	now := time.Now().UTC()
	id := strings.Repeat("a", 64)
	result := func(state string) string {
		return `{"job_id":"` + id + `","state":"` + state + `"}`
	}
	task := agentTask{ID: "render", Account: "test", Thread: "wxid_owner", Sender: "wxid_owner", OwnerRequested: true,
		State: "waiting", Next: now}
	if err := f.manager.agent.task(task); err != nil {
		t.Fatal(err)
	}
	tools.trace.TaskID = task.ID
	runArgs, _ := json.Marshal(map[string]any{"action": "run", "inputs": map[string]string{"prompt": strings.Repeat("x", 2000)}})
	tools.rememberTaskAction("station_comfy", runArgs, result("running"), nil)
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/session" {
			http.SetCookie(w, &http.Cookie{Name: "station", Value: "synthetic"})
			w.Write([]byte(`{"authenticated":true,"csrf":"test"}`))
			return
		}
		var req struct {
			Action    string
			JobID     string `json:"job_id"`
			JobAction string `json:"job_action"`
		}
		if r.URL.Path != "/api/local/project-tools/comfyui/action" || json.NewDecoder(r.Body).Decode(&req) != nil ||
			req.Action != "job" || req.JobAction != "status" || req.JobID != id {
			t.Errorf("unexpected workstation request: %s %+v", r.URL.Path, req)
			http.Error(w, "unexpected request", 400)
			return
		}
		state := "running"
		if polls.Add(1) == 6 {
			state = "completed"
		}
		w.Write([]byte(`{"result":` + result(state) + `}`))
	}))
	defer server.Close()
	t.Setenv("AGENT_STATION_URL", server.URL)
	for n := 1; n <= 6; n++ {
		in, err := f.manager.claimAgentTask(now.Add(time.Duration(n)*time.Minute), func(string) bool { return false })
		if in != nil || err != nil || polls.Load() != int32(n) {
			t.Fatalf("poll %d: unexpected generation, failure, or poll count %d: %v %v", n, polls.Load(), in, err)
		}
	}
	in, err := f.manager.claimAgentTask(now.Add(7*time.Minute), func(string) bool { return false })
	if err != nil || in == nil || in.TaskID != task.ID || polls.Load() != 6 || !strings.Contains(in.Text, "completed") {
		t.Fatalf("completed job did not resume with its receipt: %v %v", in, err)
	}
}

func TestComfyPollCannotOverwriteCorrection(t *testing.T) {
	a, err := newAgentControl(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	t0 := agentTask{ID: "render", State: "waiting", Updated: now, Actions: []taskAction{{Tool: "station_comfy", Arguments: `{"action":"run"}`, Result: `{"job_id":"old","state":"running"}`, State: "running", At: now}}}
	corrected := t0
	corrected.CorrectionAt = now.Add(time.Second)
	corrected.Updated = corrected.CorrectionAt
	a.data.Tasks[t0.ID] = corrected
	if corrected.runningComfyJobID() != "" {
		t.Fatal("new correction waited on old job")
	}
	err = a.finishComfyPoll(t0, "old", nil, `{"job_id":"old","state":"completed"}`, nil, now.Add(2*time.Second))
	if err != nil || len(a.data.Tasks[t0.ID].Actions) != 1 {
		t.Fatalf("stale receipt was accepted: %v", err)
	}
}

func TestComfyPollReleasesTerminalOrUnverifiedJobs(t *testing.T) {
	a, err := newAgentControl(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ result, state string }{
		{`{"job_id":"original","state":"failed"}`, "failed"},
		{`{"job_id":"original","state":"cancelled"}`, "cancelled"},
		{`{"job_id":"other","state":"completed"}`, "outcome_unknown"},
	} {
		now := time.Now().UTC()
		task := agentTask{ID: "render", State: "waiting", Updated: now, Actions: []taskAction{{Tool: "station_comfy", Arguments: `{"action":"run"}`, Result: `{"job_id":"original","state":"running"}`, State: "running"}}}
		a.data.Tasks[task.ID] = task
		if err := a.finishComfyPoll(task, "original", json.RawMessage(`{"action":"job","job_id":"original"}`), test.result, nil, now); err != nil {
			t.Fatal(err)
		}
		got := a.data.Tasks[task.ID]
		if got.runningComfyJobID() != "" || got.Actions[len(got.Actions)-1].State != test.state {
			t.Fatalf("result %s did not release task correctly", test.state)
		}
		if test.state == "outcome_unknown" {
			if got.comfyJobIDToPoll() != "original" || !got.Next.Equal(now.Add(15*time.Second)) {
				t.Fatalf("uncertain result should schedule a read-only retry: %+v", got)
			}
			if err := a.finishComfyPoll(got, "original", json.RawMessage(`{"action":"job","job_id":"original"}`), test.result, nil, got.Next); err != nil {
				t.Fatal(err)
			}
			if paused := a.data.Tasks[task.ID]; paused.State != "needs_review" || !paused.Next.IsZero() {
				t.Fatalf("second uncertain result kept scheduling: %+v", paused)
			}
		} else if !got.Next.Equal(now) {
			t.Fatalf("verified terminal result did not wake the original task: %+v", got)
		}
	}
}

func TestComfyPollKeepsOriginalJobWhenOtherJobIsInspected(t *testing.T) {
	task := agentTask{Actions: []taskAction{
		{Tool: "station_comfy", Arguments: `{"action":"job","job_id":"original"}`, Result: `{"job_id":"original","state":"running","progress_unavailable":"comfy_direct_failed"}`, State: "running"},
		{Tool: "station_comfy", Arguments: `{"action":"job","job_id":"unrelated"}`, Result: `{"job_id":"unrelated","state":"running"}`, State: "running"},
	}}
	if task.runningComfyJobID() != "" || task.comfyJobIDToPoll() != "original" {
		t.Fatalf("historical or unrelated job was mistaken for the live original: %+v", task.comfyJobReceipt())
	}
}

func TestRestartRechecksInterruptedComfyTaskBeforeNextTimer(t *testing.T) {
	dir := t.TempDir()
	a, err := newAgentControl(dir)
	if err != nil {
		t.Fatal(err)
	}
	task := agentTask{ID: "original", State: "waiting", Next: time.Now().Add(time.Hour),
		Actions: []taskAction{{Tool: "station_comfy", Arguments: `{"action":"job","job_id":"original"}`,
			Result: `{"job_id":"original","state":"needs_review","reason":"original_backend_not_running"}`, State: "needs_review"}}}
	if err := a.task(task); err != nil {
		t.Fatal(err)
	}
	a, err = newAgentControl(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := a.lookupTask(task.ID, "", "")
	if got.State != "waiting" || got.Next.After(time.Now()) || got.comfyJobIDToPoll() != "original" {
		t.Fatalf("restart did not queue the original ID for read-only verification: %+v", got)
	}
}
