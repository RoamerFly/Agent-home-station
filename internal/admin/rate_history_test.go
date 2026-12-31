package admin

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/dailyrate"
)

func TestDailyWindowStableAndBounded(t *testing.T) {
	rule := dailyReminder{Time: "09:20", EndTime: "10:00", Timezone: "Asia/Shanghai"}
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, usdZone)
	minutes := map[string]bool{}
	for i := 0; i < 500; i++ {
		due, err := rule.nextFor(now, "example")
		repeat, _ := rule.nextFor(now.UTC(), "example")
		again, _ := rule.nextAfterEdit(now, "example", dailyOccurrenceID("example", due))
		s := due.Format("15:04")
		if err != nil || !repeat.Equal(due) || due.Day() != now.AddDate(0, 0, 1).Day() || s < rule.Time || s > rule.EndTime || !dailyrate.SameDay(again, due.AddDate(0, 0, 1)) {
			t.Fatal(now, due, again, err)
		}
		minutes[s] = true
		now = due
	}
	if len(minutes) != 41 {
		t.Fatal(minutes)
	}
	task := agentTask{ID: "example", Reminder: &reminderSpec{Daily: &rule, Workflow: usdWorkflow, Due: now}}
	slot, err := rule.occurrence(task)
	if err != nil || slot.ExpiresAt.Format("15:04") != "10:01" {
		t.Fatal(slot, err)
	}
	rule.EndTime = "10:05"
	if dailyBindingKey(task) == slot.BindingKey {
		t.Fatal("window edit must invalidate old workflow")
	}
	for _, v := range []string{"9:50", "09:20", "08:40", "25:00"} {
		rule.EndTime = v
		if _, err := rule.nextFor(now, "example"); err == nil {
			t.Fatal(v)
		}
	}
}

func TestDailyRateHistoryScopeAndRetry(t *testing.T) {
	m, p, _, parent, in := dailyWorkflowFixture(t, false)
	child, _ := m.agent.lookupTask(in.TaskID, in.Account, in.Thread)
	current := map[dailyrate.Source]dailyrate.Quote{}
	prior := map[dailyrate.Source]dailyrate.Quote{}
	target := taskDeliveryThread(child)
	path := m.usdPath(child.Account, target, parent.ID)
	p.trace = in
	p.trace.Thread = target
	p.trace.Sender = "another_member"
	for i := 0; i < 2; i++ {
		at := time.Date(2026, 12, 23+i, 9, 20, 0, 0, usdZone)
		child.DailyOccurrence.ScheduledAt = at
		current[dailyrate.Bank] = dailyrate.Quote{Source: dailyrate.Bank, Points: 66800, Published: at}
		prior[dailyrate.Bank] = dailyrate.Quote{Source: dailyrate.Bank, Points: 66710, Published: at.AddDate(0, 0, -1)}
		if err := m.recordUSD(child, current, prior); err != nil {
			t.Fatal(err)
		}
		if err := m.recordUSD(child, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	data, err := readUSD(path)
	if err != nil || len(data.Days) != 2 || data.Days[0].Bank.Rate != "6.6800" || data.Days[0].Bank.PreviousRate != "6.6710" {
		t.Fatal(data, err)
	}
	query := func(payload string) string {
		raw, err := p.callReminder(t.Context(), json.RawMessage(payload))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	raw := query(`{"action":"rate_history","limit":1}`)
	if !strings.Contains(raw, `"publications":2`) || !strings.Contains(raw, `"change":0.0000`) || !strings.Contains(raw, "2026-12-24") || !strings.Contains(raw, `"next_offset":1`) || strings.Contains(raw, parent.ID) {
		t.Fatal(raw)
	}
	raw = query(`{"action":"rate_history","to":"2026-12-23"}`)
	if !strings.Contains(raw, `"total":1`) || strings.Contains(raw, "2026-12-24") {
		t.Fatal(raw)
	}
	p.trace.Thread = "elsewhere@chatroom"
	if raw = query(`{"action":"rate_history"}`); !strings.Contains(raw, `"total":0`) {
		t.Fatal(raw)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if m.recordUSD(child, current, prior) == nil {
		t.Fatal("overwrote damaged history")
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatal(string(b))
	}
}
