package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type receiptProbe struct {
	reliableFake
	reads int
}

func (n *receiptProbe) LookupSend(ctx context.Context, key string) (linuxnative.ToolStatus, error) {
	n.reads++
	return n.reliableFake.LookupSend(ctx, key)
}
func TestPreviousTextReceiptAcrossSources(t *testing.T) {
	w, _, _, in := planWorker(t, &planReviewModel{})
	root := t.TempDir()
	old := w.config.StateDir
	next := filepath.Join(root, "independent")
	in.Text = "old private history"
	w.runtime.Deliveries = []*delivery{
		{Key: "legacy-key", Thread: in.Thread, Trace: in.TraceID, ID: "native-1", Input: in, State: "waiting", SubmittedText: "private draft"},
		{Key: "unsent", Thread: in.Thread, Trace: "not-posted", Input: in, State: "prepared", Text: "no-submit"},
		{Key: "done", Thread: in.Thread, Trace: "done", Input: in, State: "accepted", SubmittedText: "accepted text"},
	}
	if err := w.saveRuntime(); err != nil {
		t.Fatal(err)
	}
	if err := CarryTextReceiptChecks(old, next, "other"); err == nil {
		t.Fatal("foreign account")
	}
	if err := CarryTextReceiptChecks(old, next, "test"); err != nil {
		t.Fatal(err)
	}
	if err := CarryTextReceiptChecks(old, next, "test"); err == nil {
		t.Fatal("existing directory overwritten")
	}
	data, err := os.ReadFile(filepath.Join(next, "messages-v2.json"))
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "no-submit") || strings.Contains(string(data), "accepted text") {
		t.Fatal("content crossed sources", err)
	}
	w.config.StateDir = next
	if err = w.loadRuntime("other-server"); err == nil {
		t.Fatal("different server")
	}
	if err = w.loadRuntime("server-1"); err != nil {
		t.Fatal(err)
	}
	if len(w.runtime.ReceiptChecks) != 1 || len(w.runtime.Deliveries) != 0 || len(w.runtime.Inbox) != 0 {
		t.Fatal("work was carried with receipt")
	}
	probe := &receiptProbe{}
	w.sender = probe
	allowed := false
	w.config.AuthorizeThread = func(context.Context, string) (bool, error) { return allowed, nil }
	var records []Record
	w.config.Record = func(r Record) { records = append(records, r) }
	item := &w.runtime.ReceiptChecks[0]
	accepted := linuxnative.ToolStatus{ID: "native-1", AccountID: "test", Kind: "text", ThreadID: in.Thread, ServerID: "7002", State: "accepted"}
	check := func(s linuxnative.ToolStatus) {
		item.Next = time.Time{}
		probe.intents = map[string]linuxnative.ToolStatus{"legacy-key": s}
		w.checkPreviousReceipts(t.Context())
		if len(probe.submissions) > 0 || w.persistErr != nil {
			t.Fatal("unexpected submission or checkpoint failure")
		}
	}
	check(accepted)
	if probe.reads != 0 {
		t.Fatal("queried an unauthorized conversation")
	}
	allowed = true
	for _, change := range []func(*linuxnative.ToolStatus){
		func(s *linuxnative.ToolStatus) { s.AccountID = "other" },
		func(s *linuxnative.ToolStatus) { s.ThreadID = "other" },
		func(s *linuxnative.ToolStatus) { s.Kind = "voice" },
		func(s *linuxnative.ToolStatus) { s.ID = "another-intent" },
		func(s *linuxnative.ToolStatus) { s.ServerID = "" },
	} {
		bad := accepted
		change(&bad)
		check(bad)
		if item.State != "waiting" || len(records) > 0 || !item.Next.After(time.Now()) {
			t.Fatal("wrong receipt accepted", bad)
		}
	}
	w.runtime.Inbox = append(w.runtime.Inbox, inboxItem{Phase: "received"})
	w.runtime.Inbox[0].Event.Data.MessageID = in.TraceID
	check(accepted)
	if item.State != "accepted" || item.ServerID != "7002" || len(records) != 1 || records[0].Event != "message_sent" || w.runtime.Inbox[0].Phase != "received" {
		t.Fatal("late receipt affected another task", item, records)
	}
	page, err := ReadDeliveryEvidence(next, "test", []string{"legacy-key"})
	if err != nil || page["legacy-key"].Status.ServerID != "7002" {
		t.Fatal("lost proof", err)
	}
	if err = w.loadRuntime("server-1"); err != nil {
		t.Fatal(err)
	}
	w.checkPreviousReceipts(t.Context())
	if probe.reads != 6 || len(records) != 1 {
		t.Fatal("replayed terminal check")
	}
}

func TestCaptionCorrectionKeepsSenderAndQuoteScope(t *testing.T) {
	p := utterancePlan{Input: companion.Input{Sender: "owner", TraceID: "song"}, MediaCaption: true, Messages: []string{"intro"}}
	m := linuxnative.Message{SenderID: "owner", Body: "不用介绍了，直接发原文件"}
	if !p.correction(m) {
		t.Fatal("caption correction missed")
	}
	m.SenderID = "another"
	if p.correction(m) {
		t.Fatal("unrelated sender")
	}
	m.SenderID = "owner"
	m.ResolvedQuote = &linuxnative.Message{SenderID: "owner", ID: "different"}
	if p.correction(m) {
		t.Fatal("unrelated quote")
	}
	m.ResolvedQuote = nil
	p.MediaCaption = false
	if p.correction(m) {
		t.Fatal("ordinary plan affected")
	}
}
