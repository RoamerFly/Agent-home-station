package bot

import (
	"context"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type scopedWindow struct {
	*fakeSource
	window linuxnative.MessageWindow
}

func (s scopedWindow) MessageWindow(context.Context, string, string, int, int) (linuxnative.MessageWindow, error) {
	return s.window, nil
}

func TestScopedHistoryWindowAndStoredQuote(t *testing.T) {
	ctx := context.Background()
	w, c, _, _ := planWorker(t, &planReviewModel{})
	w.config.ScopeHistory = true
	const thread = "room@chatroom"
	original := fixtureMessage("one", thread, "来自当前来源", "incoming")
	original.SenderID = "member"
	original.ServerID = "110"
	current := fixtureMessage("two", thread, "当前请求", "incoming")
	current.SenderID = "member"
	current.ServerID = "111"
	outgoing := fixtureMessage("reply", thread, "已核对的回复", "outgoing")
	outgoing.SenderID = "self"
	outgoing.ServerID = "112"
	w.runtime.Inbox = []inboxItem{{Event: fixtureEvent("1", original.ID, thread, "incoming", "sync")}}
	w.recordIncoming(original)
	d := &delivery{Thread: thread, Trace: original.ID, State: "accepted", Key: "receipt", ServerID: outgoing.ServerID, Text: outgoing.Body, Input: NativeMessageInput(original)}
	w.runtime.Deliveries = []*delivery{d}
	forged := original
	forged.Body = "伪造内容"
	other := outgoing
	other.ServerID = "999"
	window := linuxnative.MessageWindow{Anchor: current, Before: []linuxnative.Message{forged, other, original, outgoing}}
	w.source = scopedWindow{&fakeSource{}, window}
	in := NativeMessageInput(current)
	w.addMentionContext(ctx, c, current, nil, &in)
	if len(in.UnreadMessages) != 2 {
		t.Fatalf("unexpected mention context: %#v", in.UnreadMessages)
	}
	w.addOrdinaryGroupContext(ctx, c, current, &in)
	if len(in.GroupTimeline) != 2 {
		t.Fatalf("unexpected group context: %#v", in.GroupTimeline)
	}
	for _, events := range [][]companion.ConversationEvent{in.UnreadMessages, in.GroupTimeline} {
		for _, e := range events {
			if e.Text != original.Body && e.Text != outgoing.Body {
				t.Fatal("untrusted history exposed", e)
			}
		}
	}
	if err := w.saveRuntime(); err != nil {
		t.Fatal(err)
	}
	for _, m := range []linuxnative.Message{original, outgoing} {
		if !CheckpointHistory(ctx, w.config.StateDir, c.Store)(m) {
			t.Fatal("same-source manual quote rejected", m)
		}
		if CheckpointHistory(ctx, t.TempDir(), c.Store)(m) {
			t.Fatal("empty checkpoint granted access")
		}
	}
	w.config.MentionHistoryAllowed = func(context.Context, linuxnative.Message) bool { return false }
	if w.mentionHistoryVisible(ctx, original, thread) {
		t.Fatal("host revocation ignored")
	}
	w.config.MentionHistoryAllowed = nil
	for _, change := range []func(*delivery){
		func(d *delivery) { d.Input.TaskID = "old-task" },
		func(d *delivery) { d.Input.ConversationDelivery = true },
		func(d *delivery) {
			d.Input.Source = &companion.SourceRef{Account: "test", Thread: "other", MessageID: "one"}
		},
		func(d *delivery) { d.Input.RequestScopedReply = true },
		func(d *delivery) { d.State = "waiting" },
		func(d *delivery) { d.SubmittedText = "different" },
		func(d *delivery) { d.Input.Account = "other" },
	} {
		changed := *d
		change(&changed)
		w.runtime.Deliveries[0] = &changed
		if w.historyVisible(ctx, outgoing) {
			t.Fatal("unverified delivery exposed")
		}
	}
	w.runtime.Deliveries[0] = d
	quoted := outgoing
	quoted.Type = 49
	quoted.Quote = &linuxnative.QuoteReference{ServerID: original.ServerID, Type: original.Type}
	if w.historyVisible(ctx, quoted) {
		t.Fatal("unbound quoted reply admitted")
	}
	d.Quote = &linuxnative.ToolQuote{ServerID: original.ServerID, MessageID: original.ID}
	if !w.historyVisible(ctx, quoted) {
		t.Fatal("verified quoted reply unavailable")
	}
	quoted.Quote.ServerID = "other"
	if w.historyVisible(ctx, quoted) {
		t.Fatal("quoted anchor changed")
	}
	w.runtime.Inbox[0].RestrictedReply = true
	if err := w.saveRuntime(); err != nil {
		t.Fatal(err)
	}
	if err := w.loadRuntime("server-1"); err != nil {
		t.Fatal(err)
	}
	if w.mentionHistoryVisible(ctx, outgoing, thread) || CheckpointHistory(ctx, w.config.StateDir, c.Store)(outgoing) {
		t.Fatal("temporary reply restriction lost on restart")
	}
}

func TestScopedHistoryClearAndResume(t *testing.T) {
	ctx := context.Background()
	w, c, _, in := planWorker(t, &planReviewModel{})
	w.config.ScopeHistory = true
	record := func(m linuxnative.Message) {
		w.runtime.Inbox = append(w.runtime.Inbox, inboxItem{Event: fixtureEvent("3", m.ID, m.ThreadID, "incoming", "sync"), RecallGeneration: w.mentionRecallGeneration(m.ThreadID)})
		w.recordIncoming(m)
		if w.persistErr != nil {
			t.Fatal(w.persistErr)
		}
	}
	m := fixtureMessage("incoming", "filehelper", "清空前", "incoming")
	m.SenderID = "one"
	record(m)
	if !w.historyVisible(ctx, m) {
		t.Fatal("valid incoming missing")
	}
	if err := c.Store.Clear(companion.ScopeID("wechat", in.Account, in.Thread)); err != nil {
		t.Fatal(err)
	}
	if w.historyVisible(ctx, m) || CheckpointHistory(ctx, w.config.StateDir, c.Store)(m) {
		t.Fatal("cleared history revived")
	}
	m.ID, m.Body = "new", "清空后"
	record(m)
	if !w.historyVisible(ctx, m) {
		t.Fatal("new context blocked")
	}
	w.runtime.Inbox[1].Updated = time.Now().Add(-8 * 24 * time.Hour)
	w.runtime.Inbox[1].Phase = "retrying_model"
	if err := w.pruneInbox(); err != nil {
		t.Fatal(err)
	}
	if !w.historyVisible(ctx, m) {
		t.Fatal("pruned active retry")
	}
}
