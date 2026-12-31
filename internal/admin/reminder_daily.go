package admin

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/mcptools"
)

type dailyReminder struct {
	EndTime  string `json:"end_time,omitempty"`
	Time     string `json:"time"`
	Timezone string `json:"timezone"`
}

type dailyReminderOccurrence struct {
	Workflow    string    `json:"workflow,omitempty"`
	BindingKey  string    `json:"binding_key,omitempty"`
	ScheduleID  string    `json:"schedule_id"`
	ID          string    `json:"id"`
	ScheduledAt time.Time `json:"scheduled_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func (d dailyReminder) clock() (time.Time, *time.Location, error) {
	clock, err := time.Parse("15:04", d.Time)
	if err != nil || clock.Format("15:04") != d.Time {
		return time.Time{}, nil, mcptools.ArgumentError("$.daily.time", "请使用 24 小时制 HH:MM")
	}
	if d.EndTime != "" {
		end, err := time.Parse("15:04", d.EndTime)
		if err != nil || end.Format("15:04") != d.EndTime || !end.After(clock) {
			return time.Time{}, nil, mcptools.ArgumentError("$.daily.end_time", "结束时间需晚于同一天的开始时间，使用 HH:MM，固定时间请留空")
		}
	}
	if d.Timezone == "" || d.Timezone == "Local" || strings.HasPrefix(d.Timezone, "/") {
		return time.Time{}, nil, mcptools.ArgumentError("$.daily.timezone", "请填写明确的 IANA 时区，例如 Asia/Shanghai")
	}
	zone, err := time.LoadLocation(d.Timezone)
	if err != nil {
		return time.Time{}, nil, mcptools.ArgumentError("$.daily.timezone", "时区不可识别")
	}
	return clock, zone, nil
}

func (d dailyReminder) next(after time.Time) (time.Time, error) {
	return d.nextFor(after, "")
}

// One pseudorandom wall-clock minute per local date and schedule. Recomputing
// after a restart, edit or missed-run review must not draw a second time.
func (d dailyReminder) nextFor(after time.Time, id string) (time.Time, error) {
	clock, zone, err := d.clock()
	if err != nil {
		return time.Time{}, err
	}
	start := after.In(zone)
	end, _ := time.Parse("15:04", d.EndTime)

	for offset := 0; offset < 8; offset++ {
		// Use calendar days. An absent wall-clock time on a DST transition
		// is skipped, and a repeated wall-clock time selects one occurrence.
		date := time.Date(start.Year(), start.Month(), start.Day()+offset, 0, 0, 0, 0, time.UTC)
		wall := clock
		if d.EndTime != "" {
			minutes := uint64(end.Sub(clock)/time.Minute) + 1
			seed := sha256.Sum256([]byte(id + "\x00" + date.Format(time.DateOnly)))
			wall = clock.Add(time.Duration(binary.BigEndian.Uint64(seed[:8])%minutes) * time.Minute)
		}
		candidate := time.Date(date.Year(), date.Month(), date.Day(), wall.Hour(), wall.Minute(), 0, 0, zone)
		if candidate.Day() == date.Day() && candidate.Hour() == wall.Hour() && candidate.Minute() == wall.Minute() && candidate.After(after) {
			return candidate, nil
		}
	}
	return time.Time{}, errors.New("无法推算下一个每日时段")
}

func dailyOccurrenceID(scheduleID string, slot time.Time) string {
	return agentID("daily-reminder-followup", scheduleID, slot.Format(time.DateOnly))
}

// A later clock time on a date already claimed by this schedule cannot
// produce another run. Show the next actual run immediately after editing.
func (d dailyReminder) nextAfterEdit(now time.Time, scheduleID, lastRunID string) (time.Time, error) {
	due, err := d.nextFor(now, scheduleID)
	if err == nil && lastRunID != "" && lastRunID == dailyOccurrenceID(scheduleID, due) {
		return d.nextFor(due, scheduleID)
	}
	return due, err
}

func (d dailyReminder) occurrence(t agentTask) (*dailyReminderOccurrence, error) {
	_, zone, err := d.clock()
	if err != nil {
		return nil, err
	}
	slot := t.Reminder.Due.In(zone)
	expires := time.Date(slot.Year(), slot.Month(), slot.Day()+1, 0, 0, 0, 0, zone)
	if d.EndTime != "" {
		if slot.Format("15:04") < d.Time || slot.Format("15:04") > d.EndTime {
			return nil, errors.New("到期时间超出每日时段")
		}
		end, _ := time.Parse("15:04", d.EndTime)
		expires = time.Date(slot.Year(), slot.Month(), slot.Day(), end.Hour(), end.Minute()+1, 0, 0, zone)
	}
	return &dailyReminderOccurrence{
		Workflow:    t.Reminder.Workflow,
		BindingKey:  dailyBindingKey(t),
		ScheduleID:  t.ID,
		ID:          dailyOccurrenceID(t.ID, slot),
		ScheduledAt: slot,
		ExpiresAt:   expires,
	}, nil
}

func sameDailyReminder(a, b *dailyReminder) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (m *Manager) dailyOccurrenceAllowed(t agentTask, now time.Time) bool {
	if t.DailyOccurrence == nil {
		return true
	}
	slot := t.DailyOccurrence
	if !now.Before(slot.ExpiresAt) {
		return false
	}
	parent, ok := m.agent.lookupTask(slot.ScheduleID, t.Account, t.Thread)
	return ok && parent.Sender == t.Sender && parent.Reminder != nil && parent.Reminder.Daily != nil &&
		(parent.State == "waiting" || parent.State == "pending") &&
		slot.Workflow == parent.Reminder.Workflow && slot.BindingKey == dailyBindingKey(parent)
}

// The caller owns remindersMu. Creating the same date twice resolves the same
// persisted child, including a crash between the child and parent writes.
func (m *Manager) advanceDailyReminder(t agentTask, now time.Time, startup bool) {
	slot, err := t.Reminder.Daily.occurrence(t)
	if err != nil {
		m.holdDailyReminder(t, "每日规则无效，修改时间后可恢复")
		return
	}
	next, err := t.Reminder.Daily.nextFor(now, t.ID)
	if err != nil {
		m.holdDailyReminder(t, "无法推算下次日期，修改时间后可恢复")
		return
	}
	var followID string
	alreadySaved, exists := m.agent.lookupTask(slot.ID, t.Account, t.Thread)
	switch {
	case exists && alreadySaved.ParentID == t.ID:
		followID = alreadySaved.ID
	case !startup && now.Before(slot.ExpiresAt):
		followID, err = m.scheduleReminderFollowUp(t)
		if err != nil || followID == "" {
			m.holdDailyReminder(t, "执行权限或任务来源需要核对，修改提醒后可恢复")
			return
		}
	}
	t.Next, t.Reminder.Due = next, next
	t.LastResult = "错过本次时段，已安排下次执行"
	if followID != "" {
		t.Reminder.FollowUpTaskID = followID
		t.LastResult = "本次已进入执行回合，下次时间已保存"
	}
	saved, err := m.agent.reminderUpdate(t)
	if err != nil {
		m.log("daily_reminder_state_save_failed")
		return
	}
	if saved {
		event, status := "daily_reminder_skipped", "skipped"
		if followID != "" {
			event, status = "daily_reminder_due", "pending"
		}
		m.record(bot.Record{Event: event, Category: "decision", ThreadID: t.Thread, Sender: t.Sender, MessageID: "reminder-" + slot.ID, RelatedMessageID: t.OriginTrace, Status: status, Content: t.Title, Origin: "reminder"})
	}
}

func (m *Manager) holdDailyReminder(t agentTask, message string) {
	t.State, t.LastResult = "needs_review", message
	if _, err := m.agent.reminderUpdate(t); err != nil {
		m.log("daily_reminder_state_save_failed")
	}
}

// Daily text submission has one key per occurrence. Receipt reconciliation is
// read-only and uses the same scoped ledger as the app's delivery status.
func (t agentTask) dailyTextKey() string {
	return agentID(t.Account, t.DailyOccurrence.ID, "daily-reminder-text")
}

func (m *Manager) reconcileDailyText(t agentTask, now time.Time) (bool, error) {
	if t.DailyOccurrence == nil || t.ID != t.DailyOccurrence.ID {
		return false, nil
	}
	key := t.dailyTextKey()
	m.agent.mu.Lock()
	op, ok := m.agent.data.Operations[key]
	m.agent.mu.Unlock()
	if !ok {
		return false, nil
	}
	var target struct {
		ThreadID string `json:"thread_id"`
	}
	if op.Tool != "wechat_send_text" || op.Thread != t.Thread || json.Unmarshal(op.Arguments, &target) != nil || target.ThreadID != taskDeliveryThread(t) {
		return true, errors.New("daily_reminder_delivery_identity_mismatch")
	}
	receipt, err := m.readAppAgentSend(context.Background(), op)
	switch {
	case err == nil && receipt.State == "accepted" && receipt.ServerID != "":
		t.State, t.Next, t.WorkCompleted = "completed", time.Time{}, true
		t.DeliveryJob = receipt.OperationID
		t.LastResult = "本次报告已取得微信接受回执"
	case now.Before(t.DailyOccurrence.ExpiresAt) && now.Before(op.At.Add(15*time.Minute)) &&
		(err != nil || receipt.State == "submitted_pending" || receipt.State == "submission_unknown" && receipt.Lookup != "identity_mismatch"):
		t.State, t.Next = "waiting", now.Add(time.Minute)
		t.LastResult = "本次报告等待原发送回执"
	default:
		t.State, t.Next = "needs_review", time.Time{}
		t.LastResult = "本次报告未取得微信接受回执，保留原发送记录"
	}
	saved, saveErr := m.agent.updateSnapshot(t)
	if saved && t.State == "needs_review" {
		m.record(bot.Record{Event: "daily_workflow_failed", Category: "error", ThreadID: t.Thread, Sender: t.Sender, MessageID: "reminder-" + t.DailyOccurrence.ID, Status: "needs_review", Reason: "daily_reminder_receipt_unconfirmed", Content: t.LastResult, Origin: "reminder"})
	}
	if saved && t.State == "completed" {
		m.record(bot.Record{Event: "daily_reminder_delivery_accepted", Category: "decision", ThreadID: t.Thread, Sender: t.Sender, MessageID: "reminder-" + t.DailyOccurrence.ID, SendID: t.DeliveryJob, Status: "accepted", Origin: "reminder"})
	}
	return true, saveErr
}
