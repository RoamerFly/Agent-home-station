package admin

import (
	"encoding/json"
	"strings"
	"testing"

	"wechat-bot/internal/companion"
)

func TestMusicTaskGroupProgressDoesNotGrantReadOrWrite(t *testing.T) {
	f, p := trustedAgent(t)
	f.manager.mu.Lock()
	f.manager.config.GroupRules = []GroupRule{{ID: "room@chatroom", Mode: "mention"}}
	f.manager.config.Companion.Enabled = true
	f.manager.mu.Unlock()
	trace := companion.Input{Channel: "wechat", Account: "test", Thread: "room@chatroom", Sender: "member", TraceID: "progress", IsGroup: true, Mode: "direct"}
	p.SetTrace(trace)
	task := agentTask{ID: "private-task", MusicJob: "public-progress", Account: trace.Account, Thread: trace.Thread, Sender: "private-member", State: "waiting",
		Title: "private-title", LastResult: "private-receipt", OriginTrace: "private-trace", Checkpoint: "private-note",
		RequestedText: "private-request", MusicSpec: &songSpec{Reference: "private-recording", VoiceProfile: "private-voice"}, MusicResources: "private-digest"}
	for _, state := range []string{"waiting", "completed"} {
		task.State = state
		if err := f.manager.agent.task(task); err != nil {
			t.Fatal(err)
		}
		status := "active"
		if state == "completed" {
			status = "history"
			if err := f.manager.agent.retireSettled(); err != nil {
				t.Fatal(err)
			}
		}
		query := func(q string) string {
			t.Helper()
			args, _ := json.Marshal(map[string]string{"status": status, "query": q})
			result, err := p.callAgent(t.Context(), "agent_tasks", args)
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		if result := query(""); strings.Contains(result, "private-") || !strings.Contains(result, "public-progress") || !strings.Contains(result, state) {
			t.Errorf("%s shared task projection", state)
		}
		if result := query("private-title"); !strings.Contains(result, `"total":0`) {
			t.Errorf("%s title oracle", state)
		}
		trace.Sender = task.Sender
		p.SetTrace(trace)
		if result := query("private-title"); !strings.Contains(result, "private-title") || strings.Contains(result, "private-digest") {
			t.Errorf("%s own view lost", state)
		}
		trace.Sender = "member"
		p.SetTrace(trace)
		result, err := p.callAgent(t.Context(), "agent_task", json.RawMessage(`{"id":"private-task","state":"cancelled","checkpoint":"taken over"}`))
		if err == nil || strings.Contains(result, "private-") {
			t.Errorf("%s foreign task ID accepted", state)
		}
		current, ok := f.manager.agent.lookupTask(task.ID, task.Account, task.Thread)
		if !ok || current.State != state || current.Checkpoint != task.Checkpoint || current.MusicResources != task.MusicResources {
			t.Fatalf("%s durable task modified", state)
		}
	}
}

func TestMusicTaskDetailsFollowCurrentAuthority(t *testing.T) {
	f, p := trustedAgent(t)
	own := agentTask{ID: "synthetic", Account: p.trace.Account, Thread: p.trace.Thread, Sender: p.trace.Sender, MusicJob: "example-job", State: "waiting", RequestedText: "private"}
	if !p.canEditTaskRecord(own) {
		t.Fatal("requester lost own task")
	}
	other := own
	other.Sender = "other"
	if view, ok := p.visibleTaskRecord(other); !ok || view.ID == "" || p.canEditTaskRecord(other) {
		t.Fatal("administrator read and edit were conflated")
	}
	cfg := f.manager.agent.config()
	cfg.CrossConversation = false
	cfg.PrivilegedThreads = []string{"another"}
	if err := f.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	if view, ok := p.visibleTaskRecord(other); !ok || view.ID != "" || view.RequestedText != "" {
		t.Fatal("revoked administrator retained full task")
	}
	other.RequestThread = "another"
	if _, ok := p.visibleTaskRecord(other); ok {
		t.Fatal("foreign request disclosed")
	}
	own.OwnerRequested = true
	if _, ok := p.visibleTaskRecord(own); ok {
		t.Fatal("revoked owner request disclosed")
	}
	own.OwnerRequested = false
	p.trace.TaskID = "another"
	if p.canEditTaskRecord(own) {
		t.Fatal("sibling task edited record")
	}
}
