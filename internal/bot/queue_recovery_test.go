package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

func savedQueueFixture(t *testing.T) *Worker {
	t.Helper()
	w := newTestWorker(t, &fakeSource{}, &fakeModel{}, &fakeSender{})
	w.runtime = &runtimeState{Version: 1, Server: "server-1", Account: "test", Inbox: []inboxItem{{Event: fixtureEvent("5", "fresh", "filehelper", "incoming", "remote_sync"), Phase: "received"}}}
	if err := w.saveRuntime(); err != nil {
		t.Fatal(err)
	}
	return w
}
func queueBytes(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func TestQueueRecoveryCommitWindows(t *testing.T) {
	for _, scenario := range []string{"missing", "corrupt", "between stamp and primary", "before stamp", "bad mirror", "foreign", "both", "lost stamp", "changed during run", "server mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			w := savedQueueFixture(t)
			p := w.queuePaths()
			old := queueBytes(t, p[0])
			oldStamp := queueBytes(t, p[2])
			w.runtime.Inbox[0].Phase = "replied"
			w.runtime.Deliveries = []*delivery{{State: "accepted", Trace: "fresh", Key: "only-once"}}
			if err := w.saveRuntime(); err != nil {
				t.Fatal(err)
			}
			current := queueBytes(t, p[0])
			write := func(i int, b []byte) {
				t.Helper()
				if err := atomicQueueBytes(p[i], b); err != nil {
					t.Fatal(err)
				}
			}
			remove := func(i int) {
				t.Helper()
				if err := os.Remove(p[i]); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "missing":
				remove(0)
			case "corrupt":
				write(0, []byte("{"))
			case "between stamp and primary":
				write(0, old)
			case "before stamp":
				write(0, old)
				write(2, oldStamp)
				current = old
			case "bad mirror":
				write(1, []byte("bad"))
			case "foreign", "both", "lost stamp", "server mismatch", "changed during run":
				server := "server-1"
				switch scenario {
				case "foreign":
					write(0, bytes.ReplaceAll(current, []byte("server-1"), []byte("server-2")))
				case "both":
					write(0, []byte("{"))
					remove(1)
				case "lost stamp":
					remove(2)
				case "server mismatch":
					remove(0)
					server = "other"
				case "changed during run":
					write(0, []byte("{"))
					if !errors.Is(w.saveRuntime(), errQueueConflict) {
						t.Fatal("external change overwritten")
					}
					return
				}
				if err := w.loadRuntime(server); err == nil {
					t.Fatal("ambiguous queue accepted")
				}
				return
			}
			for i := 0; i < 2; i++ {
				if err := w.loadRuntime("server-1"); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(current, queueBytes(t, p[0])) {
					t.Fatal("recovered wrong version")
				}
				raw, err := expandQueue(queueBytes(t, p[1]))
				if err != nil || !bytes.Equal(current, raw) {
					t.Fatal("mirror not restored")
				}
			}
			if scenario == "corrupt" {
				files, _ := filepath.Glob(p[0] + ".damaged-*")
				if len(files) != 1 || string(queueBytes(t, files[0])) != "{" {
					t.Fatal("damaged bytes lost")
				}
			}
		})
	}
}

func TestQueueIdleAndReviewAccounting(t *testing.T) {
	w := savedQueueFixture(t)
	w.runtime.ReceiptChecks = []receiptCheck{{State: "waiting"}, {State: "awaiting_evidence", Kind: "voice"}, {State: "accepted"}}
	w.runtime.Deliveries = []*delivery{{State: "accepted"}, {State: "awaiting_evidence"}}
	w.runtime.Media = []*mediaDelivery{{State: "needs_review"}, {State: "checking_receipt"}}
	if err := w.saveRuntime(); err != nil {
		t.Fatal(err)
	}
	before := w.queueSnapshot
	for range 3 {
		if err := w.saveRuntime(); err != nil {
			t.Fatal(err)
		}
	}
	for i, v := range before.files {
		if v != w.queueSnapshot.files[i] {
			t.Fatal("idle write")
		}
	}
	s := w.syncStatus("5")
	if s.Checking != 2 || s.HeldText != 1 || s.HeldMedia != 2 || s.Inbox != 1 || s.QueueBytes <= 0 {
		t.Fatal(s)
	}
	for _, phase := range []string{"backlog_grouped", "waiting_tool_retry", "retrying_tool", "needs_review", "blocked", "interrupted"} {
		w.runtime.Inbox[0].Phase = phase
		w.runtime.Inbox[0].Updated = time.Now().Add(-10 * 24 * time.Hour)
		if err := w.pruneInbox(); err != nil {
			t.Fatal(err)
		}
		if len(w.runtime.Inbox) == 0 {
			t.Fatal("discarded", phase)
		}
	}
}

type nativeTailFixture struct {
	*fakeSource
	snapshots int
}

func (s *nativeTailFixture) InitialEventCursor(context.Context) (string, bool, error) {
	s.snapshots++
	return "30000", true, nil
}
func TestNewSourceWithReceiptStartsAtSnapshotOnlyOnce(t *testing.T) {
	s := &nativeTailFixture{fakeSource: &fakeSource{}}
	w := newTestWorker(t, s.fakeSource, &fakeModel{}, &fakeSender{})
	w.source = s
	opts := DefaultOptions()
	w.config.Options = &opts
	prior := runtimeState{Version: 1, Server: "server-1", Account: "test", ReceiptChecks: []receiptCheck{{Key: "old-key", Trace: "old-trace", Thread: "filehelper", Manual: true, State: "awaiting_evidence"}}}
	if err := atomicState(w.queuePaths()[0], prior); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		s.onPage = func(after string) {
			if after != "30000" {
				t.Fatal("unexpected tail", after)
			}
			cancel()
		}
		err := w.Run(ctx)
		cancel()
		if err != nil || s.snapshots != 1 || len(w.runtime.ReceiptChecks) != 1 || w.runtime.ReceiptChecks[0].Key != "old-key" {
			t.Fatal(err, s.snapshots)
		}
	}
}

func TestStartupOnlyClaimsCommittedMessages(t *testing.T) {
	ctl := fixtureEvent("1", "new", "filehelper", "incoming", "remote_sync")
	ctl.Kind = "operation.updated"
	s := &fakeSource{events: []linuxnative.Event{ctl, fixtureEvent("2", "new", "filehelper", "incoming", "remote_sync"), fixtureEvent("3", "new", "filehelper", "incoming", "remote_sync")}}
	w := newTestWorker(t, s, &fakeModel{}, &fakeSender{})
	w.runtime = &runtimeState{Version: 1, Server: "server-1", Account: "test"}
	path := filepath.Join(w.config.StateDir, "checkpoint.json")
	state := checkpoint{Version: 1, ServerID: "server-1", Account: "test", Cursor: "0"}
	for range 2 {
		if err := w.captureStartupUnread(t.Context(), path, &state); err != nil {
			t.Fatal(err)
		}
		if len(w.runtime.Inbox) != 1 || len(state.Seen) != 1 || state.Cursor != "3" {
			t.Fatal("message lost or duplicated")
		}
		state.Cursor = "0"
	}
}

func TestArchiveRetainsActiveAndVerifiesBeforePruning(t *testing.T) {
	w := savedQueueFixture(t)
	w.runtime.Inbox[0].Phase = "completed"
	w.runtime.Inbox = append(w.runtime.Inbox, inboxItem{Event: fixtureEvent("6", "active", "filehelper", "incoming", "remote_sync"), Phase: "waiting_tool_retry"})
	w.runtime.Deliveries = []*delivery{{Trace: "active", State: "accepted"}, {Trace: "old", State: "accepted"}, {Trace: "unclear", State: "awaiting_evidence"}}
	dir := filepath.Join(w.config.StateDir, "queue-archive")
	if err := os.WriteFile(dir, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	if w.pruneInbox() == nil || len(w.runtime.Inbox) != 2 || w.pruneDeliveries() == nil || len(w.runtime.Deliveries) != 3 {
		t.Fatal("pruned without archive")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	expected, err := json.Marshal(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.pruneInbox(); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.gz"))
	if len(files) != 1 {
		t.Fatal("missing archive")
	}
	raw, err := expandQueue(queueBytes(t, files[0]))
	if err != nil || !bytes.Equal(raw, expected) {
		t.Fatal("not lossless")
	}
	if err = w.pruneDeliveries(); err != nil {
		t.Fatal(err)
	}
	if len(w.runtime.Inbox) != 1 || w.runtime.Inbox[0].Event.Data.MessageID != "active" || len(w.runtime.Deliveries) != 2 || w.runtime.Deliveries[0].Trace != "active" || w.runtime.Deliveries[1].Trace != "unclear" {
		t.Fatal("lost pending evidence")
	}
}
func TestFullDeliveryQueueChecksExistingReceiptBeforeArchival(t *testing.T) {
	w := savedQueueFixture(t)
	n := &reliableFake{intents: map[string]linuxnative.ToolStatus{}}
	w.sender = n
	for range 3000 {
		w.runtime.Deliveries = append(w.runtime.Deliveries, &delivery{Trace: "done", Thread: "filehelper", Bubble: 0, State: "accepted"})
	}
	_, err := w.sendText(t.Context(), companion.Input{TraceID: "done", Thread: "filehelper"}, 0, "fixture")
	if err != nil || len(n.submissions) != 0 || len(w.runtime.Deliveries) != 3000 {
		t.Fatal("resubmission at capacity", err)
	}
}

func TestCheckpointReplicaRepairAndConflicts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "checkpoint.json")
	c := checkpoint{Version: 1, ServerID: "fixture", Account: "one", Cursor: "21"}
	c.remember("seen")
	if err := saveCheckpoint(p, c); err != nil {
		t.Fatal(err)
	}
	shadow := p + ".recovery"
	for _, test := range []string{"missing", "damaged", "older", "conflict", "foreign"} {
		other := c
		switch test {
		case "missing":
			if err := os.Remove(shadow); err != nil {
				t.Fatal(err)
			}
		case "damaged":
			if err := atomicQueueBytes(shadow, []byte("{")); err != nil {
				t.Fatal(err)
			}
		default:
			switch test {
			case "older":
				other.Cursor = "20"
			case "conflict":
				other.Seen = nil
			case "foreign":
				other.Account = "two"
			}
			other.Digest = other.checksum()
			if err := writeCheckpoint(shadow, other); err != nil {
				t.Fatal(err)
			}
		}
		before := queueBytes(t, p)
		_, _, err := loadCheckpoint(p, c.ServerID, c.Account)
		if test == "conflict" || test == "foreign" {
			if err == nil || !bytes.Equal(before, queueBytes(t, p)) || bytes.Equal(before, queueBytes(t, shadow)) {
				t.Fatal("conflicting evidence overwritten", test)
			}
		} else if err != nil || !bytes.Equal(before, queueBytes(t, shadow)) {
			t.Fatal(test, err)
		}
	}
}
