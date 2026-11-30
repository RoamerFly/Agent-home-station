package admin

import (
	"strings"
	"testing"
	"time"
)

func TestCancelledTaskClosesChildAndAllResultAttempts(t *testing.T) {
	f := setup(t)
	id := strings.Repeat("a", 64)
	task := agentTask{ID: id, Account: "test", Thread: "owner", Sender: "owner", OriginTrace: "original", State: "cancelled", Updated: time.Now()}
	child := agentTask{ID: "child", ParentID: id, Account: "test", Thread: "owner", Sender: "owner", State: "waiting", Next: time.Now(), Updated: time.Now()}
	f.manager.agent.mu.Lock()
	f.manager.agent.data.Tasks[id] = task
	f.manager.agent.data.Tasks[child.ID] = child
	f.manager.agent.mu.Unlock()
	// Record a historical process completion attempt, not a new chat message.
	f.manager.mu.Lock()
	f.manager.logs = append(f.manager.logs, LogEntry{Event: "task_execution_waiting", ThreadID: task.Thread, MessageID: "process-result-" + id + "-123456.123456789"})
	f.manager.mu.Unlock()
	if err := f.manager.finishTaskCancellation(t.Context(), task); err != nil {
		t.Fatal(err)
	}
	got, ok := f.manager.agent.lookupTask(child.ID, "test", "owner")
	if !ok || got.State != "cancelled" || !got.Next.IsZero() {
		t.Fatalf("child left scheduled: %+v", got)
	}
	s := &Server{manager: f.manager}
	for _, trace := range []string{"original", "process-result-" + id + "-123456.123456789"} {
		closed, err := s.roundWasClosed("owner", trace)
		if err != nil || !closed {
			t.Fatalf("attempt not closed: %s %v", trace, err)
		}
	}
}

func TestContinuationResultKindsAndArchivedCancellation(t *testing.T) {
	f := setup(t)
	id := strings.Repeat("b", 64)
	f.manager.agent.mu.Lock()
	f.manager.agent.archived[id] = agentTask{ID: id, Account: "test", Thread: "owner", State: "cancelled", Updated: time.Now()}
	f.manager.agent.mu.Unlock()
	for _, kind := range []string{"process", "plugin", "device", "music"} {
		trace := kind + "-result-" + id + "-123456.123456789"
		if continuationTaskID(trace) != id {
			t.Fatal("result ownership missing", kind)
		}
		states := (&Server{manager: f.manager}).logTaskStates([]LogEntry{{ThreadID: "owner", MessageID: trace}})
		if states["owner\x00"+id].State != "cancelled" {
			t.Fatal("archived cancellation not joined", states)
		}
	}
	if continuationTaskID("process-result-"+id+"-not-a-time") != "" {
		t.Fatal("malformed trace treated as task")
	}
}
