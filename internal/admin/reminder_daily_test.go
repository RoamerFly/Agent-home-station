package admin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

func TestDailyReminderCalendarAndDST(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	after := time.Date(2026, 12, 8, 7, 0, 0, 0, shanghai)
	d := dailyReminder{Time: "07:00", Timezone: "Asia/Shanghai"}
	got, err := d.next(after)
	if err != nil || got.Format(time.RFC3339) != "2026-12-09T07:00:00+08:00" {
		t.Fatal(got, err)
	}
	d = dailyReminder{Time: "02:30", Timezone: "America/New_York"}
	after, _ = time.Parse(time.RFC3339, "2026-03-07T02:30:00-05:00")
	got, err = d.next(after)
	if err != nil || got.Format(time.RFC3339) != "2026-03-09T02:30:00-04:00" {
		t.Fatal("missing DST clock time should be skipped", got, err)
	}
}

func TestDailyEditAfterMorningRun(t *testing.T) {
	morning := dailyReminder{Time: "09:20", Timezone: "Asia/Shanghai"}
	now := time.Date(2026, 12, 23, 2, 5, 0, 0, time.UTC)
	task := agentTask{ID: "schedule"}
	task.Reminder = &reminderSpec{Due: now.Add(-45 * time.Minute)}
	slot, err := morning.occurrence(task)
	if err != nil {
		t.Fatal(err)
	}
	noon := dailyReminder{Time: "12:10", Timezone: morning.Timezone}
	for last, want := range map[string]string{
		slot.ID: "2026-12-24T12:10:00+08:00",
		"":      "2026-12-23T12:10:00+08:00",
		dailyOccurrenceID(task.ID, slot.ScheduledAt.AddDate(0, 0, -1)): "2026-12-23T12:10:00+08:00",
	} {
		got, err := noon.nextAfterEdit(now, task.ID, last)
		if err != nil || got.Format(time.RFC3339) != want {
			t.Fatalf("next after edit = %v, %v, want %s", got, err, want)
		}
	}
}

func dailyReportFixture(t *testing.T) (*webFixture, *permittedTools, *friendReminderNative, agentTask) {
	t.Helper()
	f, p, n := memberReminder(t)
	args := json.RawMessage(`{"action":"create","kind":"execute","text":"查最新美元汇率后发到亲子群","request_key":"daily-rate","daily":{"time":"07:00","timezone":"Asia/Shanghai"},"delivery_group":"亲子群"}`)
	if _, err := p.Call(t.Context(), "agent_reminder", args); err == nil {
		t.Fatal("ordinary member registered a recurring execution")
	}
	c := f.manager.agent.config()
	c.OwnerIDs = []string{p.trace.Sender}
	c.PrivilegedThreads = []string{p.trace.Thread}
	c.CrossConversation, c.ReadConversations = true, true
	if err := f.manager.agent.save(c); err != nil {
		t.Fatal(err)
	}
	n.contacts = []map[string]any{{"roomId": "family@chatroom", "displayName": "亲子群"}, {"roomId": "other@chatroom", "displayName": "其他群"}}
	for _, i := range []int{0, 1} {
		reply, err := p.Call(t.Context(), "agent_reminder", args)
		if err != nil || !strings.Contains(reply, "family@chatroom") && i == 0 {
			t.Fatal(reply, err)
		}
	}
	data := f.manager.agent.list(p.trace.Account, p.trace.Thread)
	if len(data) != 1 || data[0].Reminder.Daily == nil {
		t.Fatal("duplicate or missing schedule", data)
	}
	return f, p, n, data[0]
}

func TestDailyReminderPersistsDistinctRunsAndStopsDeliveryWhenCancelled(t *testing.T) {
	f, p, native, initial := dailyReportFixture(t)
	m := f.manager
	origin := p.trace
	m.processDueReminders(t.Context(), initial.Next, false)
	m.processDueReminders(t.Context(), initial.Next, false)
	next, _ := m.agent.lookupTask(initial.ID, initial.Account, initial.Thread)
	if next.State != "waiting" || !next.Next.After(initial.Next) || next.Reminder.FollowUpTaskID == "" {
		t.Fatal("schedule did not advance once", next)
	}
	child, _ := m.agent.lookupTask(next.Reminder.FollowUpTaskID, initial.Account, initial.Thread)
	if child.DailyOccurrence == nil || child.DeliveryThread != "family@chatroom" || child.Goal != initial.RequestedText || child.ParentID != initial.ID {
		t.Fatal("date execution did not retain the goal and bound destination", child)
	}
	in, err := m.claimAgentTask(initial.Next, func(string) bool { return false })
	if err != nil || in == nil || in.TaskID != child.ID || !strings.Contains(in.Text, "family@chatroom") {
		t.Fatal("could not claim scheduled execution", in, err)
	}
	p.SetTrace(*in)
	if !p.taskDeliveryAllowed("family@chatroom") || p.taskDeliveryAllowed("other@chatroom") ||
		m.taskReplyReady(*in, companion.Decision{Action: "reply", Messages: []string{"wrong conversation"}}) {
		t.Fatal("scheduled execution could use an unbound destination")
	}
	firstKey := p.operationID("wechat_send_text", json.RawMessage(`{"request_key":"model-first","text":"synthetic"}`))
	p.trace.TraceID = "resumed-model-attempt"
	if again := p.operationID("wechat_send_text", json.RawMessage(`{"request_key":"model-retry","text":"another draft"}`)); firstKey != again {
		t.Fatal("retries did not share one text submission key")
	}
	// Verify the real text execution adapter with a synthetic native receipt.
	native.status = linuxnative.ToolStatus{ID: "daily-synthetic-receipt", ThreadID: "family@chatroom", State: "queued"}
	sent, err := p.Call(t.Context(), "wechat_send_text", json.RawMessage(`{"request_key":"report","thread_id":"family@chatroom","text":"合成汇率验收内容"}`))
	if err != nil || !strings.Contains(sent, "queued") || len(native.requests) != 1 {
		t.Fatal("bound delivery did not obtain the fake native receipt", sent, len(native.requests), err)
	}
	if _, err := p.Call(t.Context(), "wechat_send_text", json.RawMessage(`{"request_key":"report-retry","thread_id":"family@chatroom","text":"重复内容"}`)); err == nil || len(native.requests) != 1 {
		t.Fatal("alternative model draft silently re-sent")
	}
	if err := m.finishAgentTask(*in, "silent"); err != nil {
		t.Fatal(err)
	}
	child, _ = m.agent.lookupTask(child.ID, initial.Account, initial.Thread)
	if child.State != "waiting" {
		t.Fatal("queued send did not enter receipt polling", child)
	}
	restored, err := newAgentControl(m.agent.dir)
	if err != nil {
		t.Fatal(err)
	}
	m.agent = restored
	native.status.State, native.status.ServerID = "accepted", "1542395"
	if result, err := m.claimAgentTask(child.Next, func(string) bool { return false }); err != nil || result != nil {
		t.Fatal("receipt-only continuation invoked the model", result, err)
	}
	child, _ = m.agent.lookupTask(child.ID, initial.Account, initial.Thread)
	if child.State != "completed" || child.DeliveryJob != native.status.ID || len(native.requests) != 1 {
		t.Fatal("accepted receipt did not close the daily occurrence", child)
	}
	m.prepareReminderSchedule(initial.Next.Add(time.Minute))
	m.processDueReminders(t.Context(), next.Next, false)
	tomorrow, _ := m.agent.lookupTask(initial.ID, initial.Account, initial.Thread)
	if tomorrow.Reminder.FollowUpTaskID == child.ID || !tomorrow.Next.After(next.Next) {
		t.Fatal("tomorrow did not produce its own execution record", tomorrow)
	}
	tomorrowChild, _ := m.agent.lookupTask(tomorrow.Reminder.FollowUpTaskID, initial.Account, initial.Thread)
	p.SetTrace(origin)
	cancel, _ := json.Marshal(map[string]string{"action": "cancel", "id": initial.ID})
	if _, err := p.Call(t.Context(), "agent_reminder", cancel); err != nil {
		t.Fatal(err)
	}
	if m.dailyOccurrenceAllowed(tomorrowChild, next.Next) {
		t.Fatal("cancelled schedule still authorized delivery")
	}
	m.processDueReminders(t.Context(), tomorrow.Next, false)
	parent, _ := m.agent.lookupTask(initial.ID, initial.Account, initial.Thread)
	if parent.State != "cancelled" || len(native.requests) != 1 {
		t.Fatal("cancel changed past receipt or caused a new submission")
	}
}

func TestDailyReminderOfflineSkipsMissedDatesWithoutReplay(t *testing.T) {
	f, _, _, initial := dailyReportFixture(t)
	now := initial.Next.AddDate(0, 0, 2).Add(time.Hour)
	f.manager.prepareReminderSchedule(now)
	got, _ := f.manager.agent.lookupTask(initial.ID, initial.Account, initial.Thread)
	if got.State != "waiting" || got.Reminder.FollowUpTaskID != "" || !got.Next.Equal(initial.Next.AddDate(0, 0, 3)) {
		t.Fatal("startup queued missed reports or lost future schedule", got)
	}
	f.manager.processDueReminders(t.Context(), got.Next, false)
	got, _ = f.manager.agent.lookupTask(initial.ID, initial.Account, initial.Thread)
	if got.Reminder.FollowUpTaskID == "" {
		t.Fatal("next valid day was not scheduled")
	}
}
