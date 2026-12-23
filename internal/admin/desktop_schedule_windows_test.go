package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type scheduleStub struct {
	historyNativeStub
	uncertain bool
	receipt   linuxnative.ToolStatus
}

func (n *scheduleStub) LookupSend(ctx context.Context, key string) (linuxnative.ToolStatus, error) {
	if n.receipt.ID != "" && len(n.sends) > 0 && key == n.sends[len(n.sends)-1].IdempotencyKey {
		return n.receipt, nil
	}
	return linuxnative.ToolStatus{}, linuxnative.ErrToolNotFound
}
func (n *scheduleStub) Submit(ctx context.Context, r linuxnative.ToolSend) (linuxnative.ToolStatus, error) {
	out, e := n.historyNativeStub.Submit(ctx, r)
	if n.uncertain {
		return linuxnative.ToolStatus{}, errors.New("synthetic timeout")
	}
	return out, e
}
func scheduleFixture(t *testing.T) (*webFixture, *scheduleStub, *companion.Store) {
	f := setup(t)
	f.login()
	m := f.manager
	n := &scheduleStub{}
	n.login = "synthetic"
	m.native = n
	m.bridge = projectTestBridge{windowsBridge{t.TempDir()}}
	cfg := defaults()
	cfg.Enabled, cfg.PrivateEnabled, cfg.Companion.Enabled = true, true, true
	cfg.Companion.Permissions.Remember, cfg.Companion.Permissions.ReplyText, cfg.Companion.Permissions.ObserveGroups = true, true, true
	cfg.DirectIDs = []string{"owner", "other"}
	cfg.GroupRules = []GroupRule{{ID: "room@chatroom", Name: "工作群"}}
	cfg.AI = &DesktopAI{Source: "station", Grant: "test-grant", Revision: "r1"}
	m.config = cfg
	settings := agentDefaults()
	settings.OwnerIDs = []string{"owner"}
	settings.PrivilegedThreads = []string{"*"}
	settings.CrossConversation = true
	m.agent.settings = settings
	ctx, cancel := context.WithCancelCause(t.Context())
	m.execution = &wechatExecution{ctx: ctx, cancel: cancel, scope: n.login, client: n}
	store, release, e := m.acquireStationMemory(m.currentWorkerStateDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { cancel(nil); m.execution = nil; release() })
	return f, n, store
}

func TestStationReminderConsoleAndRecovery(t *testing.T) {
	f, n, store := scheduleFixture(t)
	m := f.manager
	q := m.stationSchedule()
	code, body, _ := f.request("GET", "/api/agent", nil, true, true)
	if code != 200 || !bytes.Contains(body, []byte(q.scope)) {
		t.Fatalf("schedule unavailable %d", code)
	}
	post := func(c map[string]any, want int) scheduledText {
		t.Helper()
		c["source_scope"] = q.scope
		code, body, _ := f.request("POST", "/api/agent/station-reminders", c, true, true)
		if code != want {
			t.Fatalf("%s: %d %s", c["action"], code, body)
		}
		var got scheduledText
		if want == 200 && (json.Unmarshal(body, &got) != nil || got.ID == "") {
			t.Fatal(string(body))
		}
		return got
	}
	req := map[string]any{"action": "create", "target": "other", "text": "私密测试消息", "request_key": "stable", "delay_seconds": 90}
	a := post(req, 200)
	if b := post(req, 200); b.ID != a.ID || b.State != "waiting" {
		t.Fatal("duplicate")
	}
	raw, e := os.ReadFile(q.path)
	if e != nil || bytes.Contains(raw, []byte("私密测试消息")) {
		t.Fatal("unprotected queue")
	}
	change := func(task scheduledText, action string, want int) scheduledText {
		return post(map[string]any{"id": task.ID, "action": action, "expected_updated": task.Updated}, want)
	}
	b := change(a, "pause", 200)
	change(a, "cancel", 409)
	c := post(map[string]any{"action": "update", "id": b.ID, "expected_updated": b.Updated, "delay_seconds": 120, "text": "new"}, 200)
	if c.State != "paused" || c.Reminder.Text != "new" {
		t.Fatal(c)
	}
	d := change(c, "resume", 200)
	change(d, "cancel", 200)
	change(d, "resume", 409)
	if post(req, 200).State != "cancelled" {
		t.Fatal("cancelled task recreated")
	}
	req["target"] = "forbidden"
	post(req, 409)
	req["target"] = "other"
	req["request_key"] = "recover"
	x := post(req, 200)
	// Simulate the clock reaching the pending job, then a lost response.
	advance := func(x scheduledText) scheduledText {
		q = m.stationSchedule()
		items, _ := q.list()
		for _, v := range items {
			if v.ID == x.ID {
				x = v
				break
			}
		}
		x.Next = time.Now().Add(-time.Second)
		x.Reminder.Due = x.Next
		return x
	}
	n.uncertain = true
	process := func(x scheduledText, started time.Time) scheduledText {
		t.Helper()
		if e := q.process(t.Context(), store, x, started); e != nil {
			t.Fatal(e)
		}
		items, e := m.stationSchedule().list()
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range items {
			if v.ID == x.ID {
				return v
			}
		}
		t.Fatal("lost task")
		return scheduledText{}
	}
	x = process(advance(x), time.Time{})
	if x.State != "waiting_delivery" || len(n.sends) != 1 {
		t.Fatal(x)
	}
	change(x, "cancel", 409)
	x = process(advance(x), time.Now())
	if x.State != "waiting_delivery" || len(n.sends) != 1 {
		t.Fatal("resubmitted")
	}
	n.receipt = linuxnative.ToolStatus{ThreadID: "other", ID: "native-job", Kind: "text", ServerID: "server-receipt", State: "accepted"}
	x = process(advance(x), time.Now())
	if x.State != "completed" || x.Reminder.ServerID != "server-receipt" || len(n.sends) != 1 {
		t.Fatal(x)
	}
	req["request_key"] = "late"
	if expired := process(advance(post(req, 200)), time.Now()); expired.State != "expired" || len(n.sends) != 1 {
		t.Fatal(expired)
	}
	m.config.AI.Revision = "r2"
	if list, e := m.stationSchedule().list(); e != nil || len(list) != 0 {
		t.Fatal("cross revision")
	}
	post(req, 409)
	m.config.AI.Source = "independent"
	post(req, 409)
}
func TestStationScheduledOwnerMessage(t *testing.T) {
	f, n, store := scheduleFixture(t)
	m := f.manager
	q := m.stationSchedule()
	in := companion.Input{Channel: "wechat", Account: "test", Thread: "room@chatroom", IsGroup: true, Sender: "owner", TraceID: "request", Text: "请稍后提醒我", MessageTime: time.Now().Format(time.RFC3339Nano)}
	in.Source = &companion.SourceRef{InstanceID: store.SourceInstanceID(), MessageID: in.TraceID, ServerID: "source", MessageType: 1, Sender: in.Sender, Revision: 1, OccurredAt: in.MessageTime}
	if err := store.Observe(in, m.config.Companion, time.Now()); err != nil {
		t.Fatal(err)
	}
	a := m.stationConversationTools(store, *m.config.AI)
	a.SetTrace(in)
	call := func(raw string) string {
		t.Helper()
		out, e := a.Call(t.Context(), "agent_reminder", json.RawMessage(raw))
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	call(`{"action":"create","delay_seconds":1,"request_key":"one","text":"请查收"}`)
	call(`{"action":"list"}`)
	if !a.PrivateReplyRequired() {
		t.Fatal("exposed to group")
	}
	ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); q.run(ctx, store) }()
	var items []scheduledText
	for ctx.Err() == nil {
		items, _ = q.list()
		// waiting_delivery is persisted before the fake transport returns.
		// Do not cancel the worker or assert the receipt from that snapshot.
		if len(items) == 1 && items[0].State != "waiting" && items[0].State != "waiting_delivery" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	stop()
	<-done
	if len(items) != 1 || items[0].State != "completed" || len(n.sends) != 1 || n.sends[0].ThreadID != "owner" {
		t.Fatalf("%+v %+v", items, n.sends)
	}
	call(`{"action":"create","delay_seconds":60,"request_key":"two","text":"撤权测试"}`)
	items, _ = q.list()
	task := items[0]
	task.Next = time.Now().Add(-time.Second)
	task.Reminder.Due = task.Next
	m.agent.settings.CrossConversation = false
	if err := q.process(t.Context(), store, task, time.Time{}); err != nil {
		t.Fatal(err)
	}
	items, _ = q.list()
	if items[0].State != "stopped" || len(n.sends) != 1 {
		t.Fatal("revoked task sent")
	}
}
