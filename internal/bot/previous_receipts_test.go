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
	if err := CarryReceiptChecks(old, next, "other"); err == nil {
		t.Fatal("foreign account")
	}
	if err := CarryReceiptChecks(old, next, "test"); err != nil {
		t.Fatal(err)
	}
	if err := CarryReceiptChecks(old, next, "test"); err == nil {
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

func TestPreviousReceiptBubblesAndPreparedRetry(t *testing.T) {
	w, _, _, in := planWorker(t, &planReviewModel{})
	w.runtime.Deliveries = []*delivery{
		{Thread: in.Thread, Trace: in.TraceID, Input: in, State: "prepared", Key: "never-entered", PreviousKeys: []string{"early"}, PreviousTexts: []string{"private first"}},
		{Thread: in.Thread, Trace: in.TraceID, Input: in, State: "waiting", Key: "second", Bubble: 1, SubmittedText: "private second", PreviousKeys: []string{"failed"}},
	}
	if err := w.saveRuntime(); err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(t.TempDir(), "next")
	if err := CarryReceiptChecks(w.config.StateDir, next, "test"); err != nil {
		t.Fatal(err)
	}
	w.config.StateDir = next
	if err := w.loadRuntime("server-1"); err != nil {
		t.Fatal(err)
	}
	probe := &receiptProbe{}
	probe.intents = map[string]linuxnative.ToolStatus{}
	for _, k := range []string{"early", "second", "failed"} {
		s := linuxnative.ToolStatus{AccountID: "test", ThreadID: in.Thread, ID: k, State: "accepted", Kind: "text", ServerID: "71"}
		if k == "failed" {
			s.State, s.ServerID = "failed", ""
		}
		probe.intents[k] = s
	}
	w.sender = probe
	var records []Record
	w.config.Record = func(r Record) { records = append(records, r) }
	for range 5 {
		w.checkPreviousReceipts(t.Context())
	}
	if len(w.runtime.ReceiptChecks) != 3 || probe.reads != 3 || len(probe.submissions) != 0 || len(records) != 3 ||
		records[0].SendID != "early" || records[1].Event != "delivery_attempt_ended" || records[2].SendID != "second" {
		t.Fatal("independent attempt evidence", records, w.runtime.ReceiptChecks)
	}
}

func TestPreviousVoiceReceiptAcrossRestart(t *testing.T) {
	w, _, _, in := planWorker(t, &planReviewModel{})
	root := t.TempDir()
	d := &mediaDelivery{Key: "voice-key", Trace: in.TraceID, Input: in, Kind: "voice", ID: "voice-id", State: "cancelling",
		SourceID: "private-source", UserCancelled: true, Title: "private title", SynthesisText: "private speech", URL: "private URL", AssetID: "private asset"}
	d.Status.VoiceChunks = []linuxnative.VoiceChunkStatus{{Index: 0}, {Index: 1}}
	w.runtime.Media = []*mediaDelivery{d,
		{Key: "prepared", State: "prepared", Kind: "file", SourceID: "private-source", Input: in, Trace: in.TraceID},
		{Key: "done", State: "accepted", Kind: "file", ID: "done", Input: in, Trace: in.TraceID},
		{Key: "paused", Paused: true, State: "checking_receipt", Kind: "image", ID: "paused", Input: in, Trace: in.TraceID},
	}
	if err := w.saveRuntime(); err != nil {
		t.Fatal(err)
	}
	move := func(name string) {
		t.Helper()
		next := filepath.Join(root, name)
		if err := CarryReceiptChecks(w.config.StateDir, next, "test"); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(next, "messages-v2.json"))
		if err != nil || strings.Contains(string(raw), "private") {
			t.Fatal("private source leaked", err)
		}
		w.config.StateDir = next
		if err := w.loadRuntime("server-1"); err != nil {
			t.Fatal(err)
		}
		if len(w.runtime.ReceiptChecks) != 2 || len(w.runtime.Media) != 0 || !w.runtime.ReceiptChecks[0].Cancelled ||
			!w.runtime.ReceiptChecks[1].Manual || !w.runtime.ReceiptChecks[1].Paused || w.runtime.ReceiptChecks[1].SourceHash != "" {
			t.Fatal("wrong pending work")
		}
	}
	move("station")
	probe := &receiptProbe{}
	w.sender = probe
	var records []Record
	w.config.Record = func(r Record) { records = append(records, r) }
	s := linuxnative.ToolStatus{AccountID: "test", ThreadID: in.Thread, ID: d.ID, Kind: "send", SourceID: d.SourceID, State: "accepted", ServerID: "82",
		VoiceChunks: []linuxnative.VoiceChunkStatus{{Index: 0, State: "accepted", HasReceipt: true, ServerID: "81"}, {Index: 1, State: "accepted", HasReceipt: true, ServerID: "82"}}}
	check := func(status linuxnative.ToolStatus) {
		t.Helper()
		w.runtime.ReceiptChecks[0].Next = time.Time{}
		probe.intents = map[string]linuxnative.ToolStatus{d.Key: status}
		w.checkPreviousReceipts(t.Context())
		if w.persistErr != nil || len(probe.submissions) != 0 {
			t.Fatal("unexpected send or write failure")
		}
	}
	for _, bad := range []func(*linuxnative.ToolStatus){
		func(v *linuxnative.ToolStatus) { v.AccountID = "other" },
		func(v *linuxnative.ToolStatus) { v.SourceID = "other" },
		func(v *linuxnative.ToolStatus) { v.VoiceChunks = v.VoiceChunks[:1] },
		func(v *linuxnative.ToolStatus) { v.VoiceChunks[1].HasReceipt = false },
		func(v *linuxnative.ToolStatus) { v.VoiceChunks[1].Index = 0 },
	} {
		v := s
		v.VoiceChunks = append([]linuxnative.VoiceChunkStatus(nil), s.VoiceChunks...)
		bad(&v)
		check(v)
		if len(records) != 0 || w.runtime.ReceiptChecks[0].State != "waiting" {
			t.Fatal("unproven voice", v)
		}
	}
	move("independent")
	check(s)
	if len(records) != 1 || records[0].Reason != "previous_voice_receipt_confirmed" || records[0].Content != "" {
		t.Fatal(records)
	}
	page, err := ReadDeliveryEvidence(w.config.StateDir, "test", []string{d.Key})
	got := page[d.Key].Status
	if err != nil || got.Kind != "voice" || got.ServerID != "82" || !got.CancelRequested || len(got.VoiceChunks) != 2 || got.VoiceChunks[0].ServerID != "81" {
		t.Fatal("lost proof", err, got)
	}
	if err := w.loadRuntime("server-1"); err != nil {
		t.Fatal(err)
	}
	w.checkPreviousReceipts(t.Context())
	if len(records) != 1 || probe.reads != 6 {
		t.Fatal("terminal receipt replayed")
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
