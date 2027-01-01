package bot

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
	"wechat-bot/internal/linuxnative"
)

func TestRecoverClaimsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	c := checkpoint{Version: 1, ServerID: "fixture", Account: "one", Cursor: "43"}
	c.remember("example")
	if err := saveCheckpoint(path, c); err != nil {
		t.Fatal(err)
	}
	for _, damage := range []func() error{func() error { return os.Remove(path) }, func() error { return os.WriteFile(path, []byte("{"), 0600) }} {
		if err := damage(); err != nil {
			t.Fatal(err)
		}
		got, ok, err := loadCheckpoint(path, "fixture", "one")
		if err != nil || !ok || !got.contains("example") || got.Cursor != "43" {
			t.Fatal(got, err)
		}
	}
	if _, _, err := loadCheckpoint(path, "fixture", "two"); err == nil {
		t.Fatal("wrong account")
	}
	if err := os.WriteFile(path+".recovery", []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadCheckpoint(path, "fixture", "one"); err == nil {
		t.Fatal("lost both records")
	}
}
func TestGapHistoryHonorsLiveDeadline(t *testing.T) {
	w := Worker{config: Config{MaxAge: time.Minute}, runtime: &runtimeState{Inbox: []inboxItem{{Event: fixtureEvent("11", "one", "filehelper", "incoming", "gap_history")}}}}
	msg := fixtureMessage("one", "filehelper", "hello", "incoming")
	now := time.Now()
	msg.CreatedAt = now.Add(-2 * time.Minute).Format(time.RFC3339)
	if w.messageInTime(msg, now) {
		t.Fatal("late reply")
	}
	msg.CreatedAt = now.Format(time.RFC3339)
	if !w.messageInTime(msg, now) {
		t.Fatal("fresh message skipped")
	}
}

func TestExpiredWindowRestartRestoresOnlyFreshWork(t *testing.T) {
	stale := fixtureMessage("stale", "filehelper", "/ai stale", "outgoing")
	stale.CreatedAt = time.Now().Add(-15 * time.Minute).Format(time.RFC3339)
	fresh := fixtureMessage("fresh", "filehelper", "/ai fresh", "outgoing")
	s := &fakeSource{messages: map[string]linuxnative.Message{"stale": stale, "fresh": fresh}, events: []linuxnative.Event{
		fixtureEvent("10005", "stale", "filehelper", "outgoing", "gap_history"),
		fixtureEvent("10006", "fresh", "filehelper", "outgoing", "gap_history"),
		fixtureEvent("10007", "fresh", "filehelper", "outgoing", "remote_sync")}}
	model := &fakeModel{answer: "ok"}
	sender := &fakeSender{}
	w := newTestWorker(t, s, model, sender)
	opts := DefaultOptions()
	opts.RandomDelay = false
	w.config.Options = &opts
	path := filepath.Join(w.config.StateDir, "checkpoint.json")
	if err := saveCheckpoint(path, checkpoint{Version: 1, ServerID: "server-1", Account: "test", Cursor: "3"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	model.before = func(prompt string) {
		if prompt != "fresh" {
			t.Fatalf("unexpected late replay %q", prompt)
		}
	}
	sender.after = cancel
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	next, err := New(w.config, s, model, sender)
	if err != nil {
		t.Fatal(err)
	}
	reboot, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	s.onPage = func(after string) {
		if after != "10007" {
			t.Fatal("wrong cursor", after)
		}
		stop()
	}
	if err := next.Run(reboot); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 || sender.calls != 1 {
		t.Fatal(model.calls, sender.calls)
	}
}

func TestLostBothCheckpointsNeverStartsAtTail(t *testing.T) {
	s := &fakeSource{}
	w := newTestWorker(t, s, &fakeModel{}, &fakeSender{})
	path := filepath.Join(w.config.StateDir, "checkpoint.json")
	if err := atomicState(path+".started", true); err != nil {
		t.Fatal(err)
	}
	s.onPage = func(string) { t.Fatal("skipped missing history") }
	if err := w.Run(t.Context()); err == nil {
		t.Fatal("no checkpoint error")
	}
}
