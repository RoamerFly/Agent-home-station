package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type scheduleModelStub struct {
	projectTestBridge
	calls       int
	readHistory bool
	during      func()
}

func (b *scheduleModelStub) reply(_ context.Context, _ string, a DesktopAI, _ string, messages []map[string]string) (string, error) {
	b.calls++
	if b.during != nil {
		b.during()
	}
	if a.Source != "station" || a.Grant != "test-grant" {
		return "", errStationChanged
	}
	if b.readHistory {
		if b.calls == 1 {
			return `{"action":"tool","tool":"wechat_read","arguments":{}}`, nil
		}
		raw, _ := json.Marshal(messages)
		if !strings.Contains(string(raw), "合成授权消息") {
			return "", errStationChanged
		}
	}
	return `{"action":"reply","messages":["本次生成的结果"]}`, nil
}

func TestStationDailyCalendarAndReceipts(t *testing.T) {
	f, n, store := scheduleFixture(t)
	m := f.manager
	q := m.stationSchedule()
	post := func(c map[string]any, want int) scheduledText {
		t.Helper()
		c["source_scope"] = q.scope
		code, body, _ := f.request("POST", "/api/agent/station-reminders", c, true, true)
		var v scheduledText
		if code != want || code == 200 && (json.Unmarshal(body, &v) != nil || v.ID == "") {
			t.Fatalf("status %d %s", code, body)
		}
		return v
	}
	day := dailyReminder{Time: "09:00", Timezone: "Asia/Shanghai"}
	req := map[string]any{"action": "create", "request_key": "daily", "daily": day, "text": "固定文字", "target": "other", "delay_seconds": 1}
	post(req, 409)
	delete(req, "delay_seconds")
	parent := post(req, 200)
	if parent.Reminder.Daily == nil || post(req, 200).ID != parent.ID {
		t.Fatal("daily rule not persisted")
	}
	edit := func(v scheduledText, op string) scheduledText {
		return post(map[string]any{"id": v.ID, "action": op, "expected_updated": v.Updated}, 200)
	}
	parent = edit(edit(parent, "pause"), "resume")
	get := func(id string) scheduledText {
		q = m.stationSchedule()
		items, e := q.list()
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range items {
			if v.ID == id {
				return v
			}
		}
		t.Fatalf("missing %s", id)
		return scheduledText{}
	}
	now := time.Now().UTC()
	// Use midnight UTC as today's slot, without changing the host clock.
	setDue := func(due time.Time) {
		state, e := q.load()
		if e != nil {
			t.Fatal(e)
		}
		parent.Reminder.Daily = &dailyReminder{Time: "00:00", Timezone: "UTC"}
		parent.Next, parent.Reminder.Due = due, due
		if e = q.save(state, parent); e != nil {
			t.Fatal(e)
		}
	}
	today := now.Truncate(24 * time.Hour)
	setDue(today.AddDate(0, 0, -3))
	if e := q.advanceDaily(parent, now, now); e != nil {
		t.Fatal(e)
	}
	parent = get(parent.ID)
	if parent.Reminder.FollowUpTaskID != "" || !parent.Next.After(now) {
		t.Fatal("offline dates replayed")
	}
	setDue(today)
	if e := q.advanceDaily(parent, time.Time{}, now); e != nil {
		t.Fatal(e)
	}
	if e := q.advanceDaily(parent, time.Time{}, now); !errors.Is(e, errScheduleChanged) {
		t.Fatal("stale scheduler advanced twice")
	}
	parent = get(parent.ID)
	child := get(parent.Reminder.FollowUpTaskID)
	if child.Occurrence == nil || child.ID == parent.ID || !parent.Next.Equal(today.Add(24*time.Hour)) {
		t.Fatal(parent, child)
	}
	slot, e := parent.dailySlot()
	if e != nil || slot.ID == child.ID {
		t.Fatal("reused the previous delivery key")
	}
	n.uncertain = true
	if e := q.process(t.Context(), store, child, time.Time{}); e != nil {
		t.Fatal(e)
	}
	child = get(child.ID)
	if child.State != "waiting_delivery" || len(n.sends) != 1 || n.sends[0].Text != "固定文字" {
		t.Fatal(child, n.sends)
	}
	parent = edit(parent, "cancel")
	post(map[string]any{"action": "delete", "id": parent.ID, "expected_updated": parent.Updated}, 409)
	n.receipt = linuxnative.ToolStatus{ID: "receipt", Kind: "text", ThreadID: "other", State: "accepted", ServerID: "server"}
	child = edit(child, "check")
	if child.State != "completed" {
		t.Fatal("manual check did not return the original receipt", child)
	}
	if get(child.ID).Reminder.ServerID != "server" || get(parent.ID).State != "cancelled" || len(n.sends) != 1 {
		t.Fatal("did not settle independently")
	}
	edit(parent, "delete")
}

func TestStationScheduledExecution(t *testing.T) {
	f, n, store := scheduleFixture(t)
	m := f.manager
	b := &scheduleModelStub{projectTestBridge: m.bridge.(projectTestBridge)}
	m.bridge = b
	q := m.stationSchedule()
	create := func(key string) scheduledText {
		delay := int64(600)
		text := "到时写一句鼓励的话"
		task, e := q.change(t.Context(), scheduleChange{Kind: "execute", Action: "create", Scope: q.scope, Target: "other", Key: key, reminderEdit: reminderEdit{Text: &text, Delay: &delay}}, nil, "")
		if e != nil {
			t.Fatal(e)
		}
		task.Next = time.Now().Add(-time.Second)
		task.Reminder.Due = task.Next
		return task
	}
	first := create("model")
	if e := q.process(t.Context(), store, first, time.Time{}); e != nil {
		t.Fatal(e)
	}
	items, _ := q.list()
	if items[0].State != "completed" || len(n.sends) != 1 || n.sends[0].Text != "本次生成的结果" || b.calls != 1 {
		t.Fatalf("execution %+v, calls=%d, sends=%+v", items, b.calls, n.sends)
	}
	second := create("cancel-model")
	b.during = func() {
		items, _ := q.list()
		for _, v := range items {
			if v.ID != second.ID {
				continue
			}
			if _, e := q.change(t.Context(), scheduleChange{ID: v.ID, Scope: q.scope, Action: "cancel", reminderEdit: reminderEdit{ExpectedUpdated: &v.Updated}}, nil, ""); e != nil {
				t.Fatal(e)
			}
		}
	}
	if e := q.process(t.Context(), store, second, time.Time{}); !errors.Is(e, errScheduleChanged) || len(n.sends) != 1 || b.calls != 2 {
		t.Fatal(e, b.calls, n.sends)
	}
}

func TestStationDailyOwnerExecution(t *testing.T) {
	f, n, store := scheduleFixture(t)
	m := f.manager
	b := &scheduleModelStub{projectTestBridge: m.bridge.(projectTestBridge), readHistory: true}
	m.bridge = b
	q := m.stationSchedule()
	in := companion.Input{Channel: "wechat", Account: "test", Thread: "room@chatroom", IsGroup: true, Sender: "owner", TraceID: "daily-owner", Text: "合成授权消息", MessageTime: time.Now().Format(time.RFC3339Nano)}
	in.Source = &companion.SourceRef{InstanceID: store.SourceInstanceID(), MessageID: in.TraceID, ServerID: "origin", Sender: in.Sender, MessageType: 1, Revision: 1, OccurredAt: in.MessageTime}
	if e := store.Observe(in, m.config.Companion, time.Now()); e != nil {
		t.Fatal(e)
	}
	a := m.stationConversationTools(store, *m.config.AI)
	a.SetTrace(in)
	raw, e := a.Call(t.Context(), "agent_reminder", json.RawMessage(`{"action":"create","kind":"execute","daily":{"time":"00:00","timezone":"UTC"},"text":"读取本群消息并概括","request_key":"daily-owner"}`))
	var parent scheduledText
	if e != nil || json.Unmarshal([]byte(raw), &parent) != nil || parent.Reminder.Target != "owner" || parent.Reminder.Kind != "execute" || !a.PrivateReplyRequired() {
		t.Fatal(e, raw)
	}
	state, _ := q.load()
	parent = state.Items[parent.ID]
	parent.Next = time.Now().UTC().Truncate(24 * time.Hour)
	parent.Reminder.Due = parent.Next
	if e := q.save(state, parent); e != nil {
		t.Fatal(e)
	}
	if e := q.process(t.Context(), store, parent, time.Time{}); e != nil {
		t.Fatal(e)
	}
	state, _ = q.load()
	child := state.Items[state.Items[parent.ID].Reminder.FollowUpTaskID]
	if e := q.process(t.Context(), store, child, time.Time{}); e != nil {
		t.Fatal(e)
	}
	if len(n.sends) != 1 || n.sends[0].ThreadID != "owner" || n.sends[0].Text != "本次生成的结果" || b.calls != 2 {
		tasks, _ := q.list()
		t.Fatalf("calls=%d sends=%+v tasks=%+v", b.calls, n.sends, tasks)
	}
}
