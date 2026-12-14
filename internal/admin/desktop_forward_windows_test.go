package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type forwardStationStub struct {
	originalFixture
	nativeTools
	uploads     int
	sent        []linuxnative.ToolSend
	receipt     linuxnative.ToolStatus
	lookups     int
	changeLogin bool
}

func (n *forwardStationStub) UploadVerified(_ context.Context, name, mime string, r io.Reader, size int64, digest string) (linuxnative.UploadSource, error) {
	data, e := io.ReadAll(r)
	if e != nil || string(data) != n.body || int64(len(data)) != size || digest != fmt.Sprintf("%x", sha256.Sum256(data)) {
		return linuxnative.UploadSource{}, errOriginal
	}
	n.uploads++
	return linuxnative.UploadSource{ID: fmt.Sprintf("private-upload-%d", n.uploads), Filename: name, ContentType: mime, ByteLength: size}, nil
}
func (n *forwardStationStub) LookupSend(_ context.Context, key string) (linuxnative.ToolStatus, error) {
	if n.receipt.ID != "" && len(n.sent) > 0 && key == n.sent[len(n.sent)-1].IdempotencyKey {
		return n.receipt, nil
	}
	return linuxnative.ToolStatus{}, linuxnative.ErrToolNotFound
}
func (n *forwardStationStub) ToolSendStatus(_ context.Context, job string) (linuxnative.ToolStatus, error) {
	n.lookups++
	if n.changeLogin {
		n.login = "different"
	}
	if job != n.receipt.ID {
		return linuxnative.ToolStatus{}, linuxnative.ErrToolNotFound
	}
	return n.receipt, nil
}
func (n *forwardStationStub) Submit(_ context.Context, r linuxnative.ToolSend) (linuxnative.ToolStatus, error) {
	n.sent = append(n.sent, r)
	return linuxnative.ToolStatus{}, context.DeadlineExceeded
}

func TestStationAttachmentForward(t *testing.T) {
	f, old, store := scheduleFixture(t)
	m := f.manager
	m.config.Companion.Permissions.SendFile = true
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	msg := linuxnative.Message{AccountID: "test", ID: "file-1", ThreadID: "room@chatroom", SenderID: "someone", Direction: "incoming", Type: 49, ServerID: "101", CreatedAt: now.Format(time.RFC3339), Body: "<msg><appmsg><title>说明.txt</title><type>6</type></appmsg></msg>"}
	n := &forwardStationStub{originalFixture: originalFixture{repairFixtureNative: repairFixtureNative{Native: old, login: old.login, msg: msg}, body: "synthetic bytes"}}
	m.native = n
	m.execution.client = n
	in := bot.NativeMessageInput(msg)
	in.IsGroup = true
	if e := store.Observe(in, m.config.Companion, now); e != nil {
		t.Fatal(e)
	}
	ref, ok := store.SourceForInput(in)
	if !ok {
		t.Fatal("missing source")
	}
	data, _ := json.Marshal(msg)
	item := map[string]any{"event": map[string]any{"data": map[string]string{"messageId": msg.ID, "threadId": msg.ThreadID, "direction": "incoming"}}, "received_recorded": true, "history_hash": fmt.Sprintf("%x", sha256.Sum256(data))}
	state, _ := json.Marshal(map[string]any{"version": 2, "server": "server-1", "account": "test", "inbox": []any{item}})
	if e := os.WriteFile(filepath.Join(m.currentWorkerStateDir(), "messages-v2.json"), state, 0600); e != nil {
		t.Fatal(e)
	}
	q := m.stationSchedule()
	path := "/api/memory/" + companion.ScopeID("wechat", "test", msg.ThreadID) + "." + q.scope + "/sources/" + ref.EventID + "/forward"
	args := map[string]any{"request_key": "first", "expected_revision": ref.Revision, "media_index": 0, "immediate": true, "target_thread_id": "foreign"}
	post := func(want int) scheduledText {
		t.Helper()
		code, b, _ := f.request("POST", path, args, true, true)
		if code != want || bytes.Contains(b, []byte("private-upload-")) {
			t.Fatalf("got %d %s", code, b)
		}
		var row scheduledText
		if want == 200 {
			if json.Unmarshal(b, &row) != nil || row.ID == "" {
				t.Fatal(string(b))
			}
			list, e := q.list()
			if e != nil {
				t.Fatal(e)
			}
			for _, v := range list {
				if v.ID == row.ID {
					return v
				}
			}
			t.Fatal("item missing from persisted queue")
		}
		return row
	}
	post(409)
	if n.transfers != 0 {
		t.Fatal("unauthorized destination downloaded")
	}
	args["target_thread_id"] = "other"
	first := post(200)
	if post(200).ID != first.ID || n.uploads != 1 || len(n.sent) > 0 || first.State != "waiting" {
		t.Fatal("staging or deduplication failed")
	}
	args["target_thread_id"] = "owner"
	post(409)
	process := func(row scheduledText) scheduledText {
		t.Helper()
		if e := q.process(ctx, store, row, time.Time{}); e != nil {
			t.Fatal(e)
		}
		items, _ := m.stationSchedule().list()
		for _, v := range items {
			if v.ID == row.ID {
				return v
			}
		}
		t.Fatal("lost delivery")
		return scheduledText{}
	}
	row := process(first)
	if len(n.sent) != 1 || row.State != "waiting_delivery" || n.sent[0].Kind != "file" || n.sent[0].ThreadID != "other" || n.sent[0].SourceID != first.Attachment.Upload {
		t.Fatal(row, n.sent)
	}
	n.receipt = linuxnative.ToolStatus{ID: "job", ThreadID: "other", Kind: "file", SourceID: "wrong", State: "accepted", ServerID: "123"}
	row.Next = now
	row = process(row)
	if row.State != "waiting_delivery" {
		t.Fatal("foreign receipt accepted")
	}
	n.receipt.SourceID = first.Attachment.Upload
	n.receipt.State, n.receipt.ServerID = "needs_review", ""
	row.Next = now
	row = process(row)
	if row.State != "needs_review" || row.Reminder.Job != "job" {
		t.Fatal(row)
	}
	// Simulate an Agent pause and disappearance of the original attachment.
	// Only the durable upload ID and the original login may settle the job.
	lease := m.execution
	m.execution = nil
	n.msg = linuxnative.Message{}
	n.receipt.State, n.receipt.ServerID = "accepted", "123"
	binding, _ := json.Marshal(wechatBinding{Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(n.login))), Epoch: m.executionEpoch})
	if e := os.WriteFile(filepath.Join(m.dir, "execution-binding"), binding, 0600); e != nil {
		t.Fatal(e)
	}
	checkReceipt := func(want int) scheduledText {
		t.Helper()
		code, body, _ := f.request("POST", "/api/agent/station-reminders", map[string]any{"action": "check", "id": row.ID, "source_scope": q.scope, "expected_updated": row.Updated}, true, true)
		var result scheduledText
		if code != want || code == 200 && json.Unmarshal(body, &result) != nil || bytes.Contains(body, []byte("private-upload-")) {
			t.Fatalf("check %d %s", code, body)
		}
		return result
	}
	n.changeLogin = true
	checkReceipt(409)
	n.changeLogin = false
	checkReceipt(409)
	if n.lookups != 1 {
		t.Fatal("foreign login reached original job")
	}
	n.login = old.login
	n.receipt.SourceID = "wrong"
	next := checkReceipt(200)
	if next.State != "needs_review" || next.Reminder.ServerID != "" {
		t.Fatal("wrong source settled the job")
	}
	n.receipt.SourceID = first.Attachment.Upload
	checkReceipt(409) // stale button
	row = next
	completed := checkReceipt(200)
	if completed.State != "completed" || completed.Reminder.ServerID != "123" || n.lookups != 3 || n.transfers != 1 || n.uploads != 1 || len(n.sent) != 1 {
		t.Fatal("receipt not reconciled by read alone", completed, n.lookups, n.transfers, n.uploads, len(n.sent))
	}
	m.execution = lease
	n.msg = msg
	args["request_key"] = "deferred"
	args["immediate"] = false
	args["delay_seconds"] = 300
	later := post(200)
	if !later.Next.After(now.Add(299 * time.Second)) {
		t.Fatal("delay ignored")
	}
	if _, e := q.change(ctx, scheduleChange{Action: "cancel", ID: later.ID, Scope: q.scope, reminderEdit: reminderEdit{ExpectedUpdated: &later.Updated}}, nil, ""); e != nil {
		t.Fatal(e)
	}
	if post(200).State != "cancelled" {
		t.Fatal("recreated cancelled task")
	}
	args["request_key"] = "revoked"
	args["immediate"] = true
	delete(args, "delay_seconds")
	revoked := post(200)
	m.config.Companion.Permissions.SendFile = false
	if process(revoked).State != "stopped" || len(n.sent) != 1 {
		t.Fatal("revoked file submitted")
	}
	m.config.Companion.Permissions.SendFile = true
	args["request_key"] = "changed"
	altered := post(200)
	n.msg.Body = "replaced"
	if stopped := process(altered); stopped.State != "stopped" || !bytes.Contains([]byte(stopped.LastResult), []byte("原附件")) || len(n.sent) != 1 {
		t.Fatal("source changed")
	}
	n.msg = msg
	ask := companion.Input{Channel: "wechat", Account: "test", Thread: "owner", Sender: "owner", TraceID: "request", Text: "把说明发给我", MessageTime: now.Format(time.RFC3339)}
	ask.Source = &companion.SourceRef{InstanceID: store.SourceInstanceID(), MessageID: ask.TraceID, ServerID: "102", MessageType: 1, Sender: ask.Sender, Revision: 1, OccurredAt: ask.MessageTime}
	if e := store.Observe(ask, m.config.Companion, now); e != nil {
		t.Fatal(e)
	}
	m.agent.settings.StationOriginals = true
	a := m.stationConversationTools(store, *m.config.AI)
	call := func(allow bool) {
		t.Helper()
		a.SetTrace(ask)
		raw, _ := json.Marshal(args)
		out, e := a.Call(ctx, "wechat_forward_file", raw)
		if allow != (e == nil) {
			t.Fatalf("forward result %s %v", out, e)
		}
	}
	args["event_id"] = ref.EventID
	args["source_thread_id"] = msg.ThreadID
	args["request_key"] = "owner-copy"
	delete(args, "target_thread_id")
	call(false)
	m.agent.settings.StationForward = true
	args["target_thread_id"] = "other"
	call(false)
	delete(args, "target_thread_id")
	call(true)
	items, _ := q.list()
	if items[0].Origin == nil || items[0].Reminder.Target != "owner" {
		t.Fatal("wrong target")
	}
	m.agent.settings.StationForward = false
	if process(items[0]).State != "stopped" || len(n.sent) != 1 {
		t.Fatal("owner access revoked")
	}
}
func TestStationForwardVoiceReceipt(t *testing.T) {
	a := &scheduledAttachment{}
	s := linuxnative.ToolStatus{Kind: "voice", State: "accepted", ServerID: "12", VoiceChunks: []linuxnative.VoiceChunkStatus{{Index: 0, HasReceipt: true, ServerID: "12", State: "accepted"}, {Index: 1, State: "prepared"}}}
	if scheduledVoiceReceipt(a, s).State != "partial" || a.AcceptedParts != 1 {
		t.Fatal("premature completion")
	}
	s.VoiceChunks[1] = linuxnative.VoiceChunkStatus{Index: 1, HasReceipt: true, ServerID: "13", State: "accepted"}
	if scheduledVoiceReceipt(a, s).State != "accepted" || a.AcceptedParts != 2 {
		t.Fatal("missing receipts")
	}
	s.VoiceChunks[1].Index = 2
	if scheduledVoiceReceipt(a, s).State != "partial" {
		t.Fatal("missing middle receipt admitted")
	}
}
