package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/linuxnative"
)

type roundReceiptNative struct {
	*scheduleStub
	status      linuxnative.ToolStatus
	lookups     int
	switchLogin bool
}

func (n *roundReceiptNative) ToolSendStatus(_ context.Context, id string) (linuxnative.ToolStatus, error) {
	n.lookups++
	if n.switchLogin {
		n.login = "changed"
	}
	if id != n.status.ID {
		return linuxnative.ToolStatus{}, linuxnative.ErrToolNotFound
	}
	return n.status, nil
}

func TestDesktopCrossRoundReceiptsFollowOrigin(t *testing.T) {
	f, _, b := crossRecoveryFixture(t, 2)
	m := f.manager
	n := &receiptLookupNative{forwardNative: m.native.(*forwardNative), statuses: map[string]linuxnative.ToolStatus{}}
	m.native = n
	trace := b.OriginInput.OriginTraceID
	get := func(thread string, want int) []crossRoundEntry {
		t.Helper()
		rows, err := m.crossRoundReceipts(t.Context(), thread, trace, true)
		if err != nil || len(rows) != want {
			t.Fatalf("cross rows %d, %v", len(rows), err)
		}
		return rows
	}
	get(b.Target, 0)
	rows := get(b.Origin, 2)
	row := rows[1].row
	if row.Part != 2 || row.Total != 2 || row.Destination != b.Target || !row.CanCheck || n.lookups != 0 {
		t.Fatal("bad batch linkage", row)
	}
	status := acceptedCrossPart(b, 1)
	status.AccountID, status.Kind = b.Account, "voice"
	status.VoiceChunks = []linuxnative.VoiceChunkStatus{{Index: 0, State: "accepted", HasReceipt: true, ServerID: "123"}}
	n.statuses[b.Parts[1].Key] = status
	if got := row.Check(t.Context(), n, b.Account); got.State != "accepted" || got.ServerID == "" || n.lookups != 1 || n.submits.Load() != 0 {
		t.Fatal(got)
	}
	saved, err := m.readCrossBatch(b.ID)
	if err != nil || len(saved.Receipts) > 0 {
		t.Fatal("read changed the original journal")
	}
	settings := m.agent.config()
	settings.CrossConversation = false
	if err := m.agent.save(settings); err != nil {
		t.Fatal(err)
	}
	if rows[1].allowed(t.Context()) {
		t.Fatal("stale grant")
	}
	get(b.Origin, 0)
}

func TestDesktopRoundReceiptAcrossSources(t *testing.T) {
	f, original, _ := scheduleFixture(t)
	m := f.manager
	n := &roundReceiptNative{scheduleStub: original, status: linuxnative.ToolStatus{ID: "old-job", ThreadID: "other", AccountID: "test", Kind: "send", State: "accepted", ServerID: "876", SourceID: "private-source"}}
	m.native = n
	m.execution.client = n
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "messages-v2.json"), []byte(`{
		"version":2,"server":"server-1","account":"test","media":[
		{"input":{"thread":"other","account":"test"},"trace":"trace","state":"checking_receipt","key":"private-key","paused":true,"id":"old-job","kind":"file","source_id":"private-source","title":"private-title"},
		{"input":{"thread":"other","account":"test"},"trace":"trace","state":"checking_receipt","key":"missing","id":"old-missing","kind":"image"},
		{"input":{"thread":"owner","account":"test"},"trace":"trace","state":"submitting","key":"foreign","id":"other-job","kind":"file","source_id":"private-source"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	if err := bot.CarryReceiptChecks(root, linked, "test"); err != nil {
		t.Fatal(err)
	}
	m.config.AI = &DesktopAI{Source: "independent", Revision: "r2"}
	dir := m.currentWorkerStateDir()
	if err := bot.CarryReceiptChecks(linked, dir, "test"); err != nil {
		t.Fatal(err)
	}
	read := func() []byte {
		b, err := os.ReadFile(filepath.Join(dir, "messages-v2.json"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := read()
	if bytes.Contains(before, []byte("private-source")) || bytes.Contains(before, []byte("private-title")) {
		t.Fatal("content crossed sources")
	}
	type result struct {
		Items []bot.RoundReceipt `json:"items"`
		Item  bot.RoundReceipt   `json:"item"`
		Scope string             `json:"scope"`
	}
	body := map[string]any{"thread_id": "other", "message_id": "trace"}
	call := func(want int) result {
		t.Helper()
		code, data, _ := f.request("POST", "/api/logs/round/receipts", body, true, true)
		var out result
		if code != want || bytes.Contains(data, []byte("private-")) || bytes.Contains(data, []byte("other-job")) || code == 200 && json.Unmarshal(data, &out) != nil {
			t.Fatalf("status %d %s", code, data)
		}
		return out
	}
	list := call(200)
	if len(list.Items) != 2 || list.Scope == "" || n.lookups != 0 {
		t.Fatal("wrong local list", list)
	}
	body["scope"] = list.Scope
	for _, item := range list.Items {
		if !item.Previous {
			t.Fatal("missing source label")
		}
		body["ref"] = item.Ref
		if item.Job == "old-missing" {
			if item.CanCheck || call(200).Item.State != "missing_source" {
				t.Fatal("unbound lookup allowed")
			}
			continue
		}
		if !item.Paused || !item.CanCheck {
			t.Fatal(item)
		}
		n.status.SourceID = "unrelated"
		if call(200).Item.State != "unconfirmed" {
			t.Fatal("wrong source accepted")
		}
		n.status.SourceID = "private-source"
		if row := call(200).Item; row.State != "accepted" || row.ServerID != "876" || !row.Paused {
			t.Fatal(row)
		}
	}
	if n.lookups != 2 {
		t.Fatal(n.lookups)
	}
	body["scope"] = "changed"
	call(409)
	body["scope"] = list.Scope
	body["thread_id"] = "unauthorized"
	call(409)
	body["thread_id"] = "other"
	m.config.ConnectionPaused = true
	call(409)
	m.config.ConnectionPaused = false
	for _, item := range list.Items {
		if item.Paused {
			body["ref"] = item.Ref
		}
	}
	n.switchLogin = true
	call(409)
	if n.lookups != 3 || len(n.sends) != 0 || !bytes.Equal(before, read()) {
		t.Fatal("manual read changed delivery state")
	}
}
func TestDesktopCrossRoundReceiptsAPI(t *testing.T) {
	f, _, b := crossRecoveryFixture(t, 2)
	f.login()
	m := f.manager
	n := &receiptLookupNative{forwardNative: m.native.(*forwardNative), statuses: map[string]linuxnative.ToolStatus{}}
	m.native = n
	m.bridge = projectTestBridge{windowsBridge{t.TempDir()}}
	m.config.AI = &DesktopAI{Source: "independent", Revision: "r1"}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	stub := &scheduleStub{}
	stub.login = "synthetic"
	m.execution = &wechatExecution{ctx: ctx, cancel: cancel, scope: "synthetic", client: stub}
	defer func() { m.execution = nil }()
	body := map[string]any{"thread_id": b.Origin, "message_id": b.OriginInput.OriginTraceID}
	type result struct {
		Items []bot.RoundReceipt
		Item  bot.RoundReceipt
		Scope string
	}
	call := func(want int) result {
		t.Helper()
		code, data, _ := f.request("POST", "/api/logs/round/receipts", body, true, true)
		var out result
		if code != want || bytes.Contains(data, []byte(b.Parts[1].SourceID)) || code == 200 && json.Unmarshal(data, &out) != nil {
			t.Fatalf("%d %s", code, data)
		}
		return out
	}
	if rows := call(200).Items; len(rows) != 2 || rows[1].CanCheck || rows[1].State != "no_checkpoint" {
		t.Fatal(rows)
	}
	dir := m.currentWorkerStateDir()
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	checkpoint := func(server string) {
		if e := os.WriteFile(filepath.Join(dir, "messages-v2.json"), []byte(`{"version":2,"account":"test","server":"`+server+`"}`), 0600); e != nil {
			t.Fatal(e)
		}
	}
	checkpoint("other-server")
	list := call(200)
	if len(list.Items) != 2 || list.Items[1].Destination != b.Target || list.Items[1].Part != 2 {
		t.Fatal(list)
	}
	body["scope"], body["ref"] = list.Scope, list.Items[1].Ref
	call(409)
	if n.lookups != 0 {
		t.Fatal("wrong server queried")
	}
	checkpoint("server-1")
	s := acceptedCrossPart(b, 1)
	s.Kind, s.AccountID = "voice", b.Account
	s.VoiceChunks = []linuxnative.VoiceChunkStatus{{Index: 0, State: "accepted", HasReceipt: true, ServerID: "101"}, {Index: 1, State: "pending"}}
	key := b.Parts[1].Key
	n.statuses[key] = s
	if row := call(200).Item; row.State == "accepted" || !row.CanCheck || row.Parts != 2 {
		t.Fatal(row)
	}
	s.VoiceChunks[1] = linuxnative.VoiceChunkStatus{Index: 1, State: "accepted", HasReceipt: true, ServerID: "102"}
	n.statuses[key] = s
	if row := call(200).Item; row.State != "accepted" || row.Part != 2 || row.Parts != 2 || row.CanCheck {
		t.Fatal(row)
	}
	cfg := m.agent.config()
	cfg.CrossConversation = false
	if err := m.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	call(409)
	if n.lookups != 2 || n.submits.Load() != 0 {
		t.Fatal("unexpected native calls", n.lookups)
	}
}
