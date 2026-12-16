package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/mcptools"
)

type chatFixture struct{ sampleReview }

func (chatFixture) ChatAccount(mid, login string) bool { return mid == "101" && login == "r1" }
func (chatFixture) ChatTools() []mcptools.Tool         { return nil }
func (chatFixture) ChatRead(context.Context, string, string, string, json.RawMessage) (string, error) {
	return "", errConflict
}

func TestChatHistoryAndSwitch(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			close(started)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"synthetic"},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":8}}`))
	}))
	defer srv.Close()
	defer close(release)
	s := &reviewer{New(t.TempDir(), "bilibili"), chatFixture{}, t.Context()}
	cfg, e := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: srv.URL + "/v1", Thinking: "off"}}, false)
	if e != nil {
		t.Fatal(e)
	}
	q := chatRequest{Action: "history", Revision: cfg.Revision, Account: "101", Login: "r1"}
	run := func(in chatRequest) (chatPage, error) { return s.chat(t.Context(), chatFixture{}, in) }
	page, e := run(q)
	if e != nil {
		t.Fatal(e)
	}
	q.Scope = page.Scope
	var lines []chatLine
	if e = s.record("chat-"+page.Scope+".bin", &lines, func() error {
		for i := 0; i < 30; i++ {
			lines = append(lines, chatLine{Role: "user", Text: "old"}, chatLine{Role: "assistant", Text: "answer"})
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	page, e = run(q)
	if e != nil || len(page.Items) != 50 || page.Cursor != 10 {
		t.Fatal("history", e)
	}
	q.Cursor = page.Cursor
	older, e := run(q)
	if e != nil || len(older.Items) != 10 || older.Cursor != 0 {
		t.Fatal("older", e)
	}
	q.Cursor, q.Action, q.ID, q.Text = 0, "send", "first", "question"
	if _, e = run(q); e != nil {
		t.Fatal(e)
	}
	if _, e = run(q); e != nil || calls.Load() != 1 {
		t.Fatal("replay", e)
	}
	tasks, e := s.generations(nil)
	if e != nil || len(tasks) != 1 || tasks[0].Meter.Input != 20 || tasks[0].Meter.Output != 8 {
		t.Fatal("meter", e)
	}
	q.Text = "different"
	if _, e = run(q); !errors.Is(e, errConflict) {
		t.Fatal("duplicate ID", e)
	}
	q.ID = "next"
	q.ReadCache = true
	if _, e = run(q); !errors.Is(e, errChatChanged) {
		t.Fatal("cross-permission context", e)
	}
	q.ReadCache = false
	done := make(chan error, 1)
	go func() { _, err := run(q); done <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("not started")
	}
	if _, e = run(q); e == nil || calls.Load() != 2 {
		t.Fatal("parallel execution", e)
	}
	cfg.Role = "new role"
	if _, e = s.configure(cfg, false); e != nil {
		t.Fatal(e)
	}
	select {
	case e = <-done:
		if !errors.Is(e, errChatChanged) {
			t.Fatal(e)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("did not stop")
	}
	if e = s.record("chat-"+page.Scope+".bin", &lines, nil); e != nil || len(lines) != 62 {
		t.Fatal("late response saved", e)
	}
}
