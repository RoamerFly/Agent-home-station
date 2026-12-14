package admin

import (
	"context"
	"errors"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

func (s *stationSchedule) run(ctx context.Context, store *companion.Store) {
	started := time.Now()
	for ctx.Err() == nil && s.current() {
		items, err := s.list()
		if err != nil {
			s.m.log("station_reminder_storage_failed")
			return
		}
		var next scheduledText
		for _, t := range items {
			if t.State != "waiting" && t.State != "waiting_delivery" {
				continue
			}
			if next.ID == "" || t.Next.Before(next.Next) {
				next = t
			}
		}
		if next.ID == "" {
			select {
			case <-ctx.Done():
				return
			case <-s.m.reminderWake:
				continue
			}
		}
		timer := time.NewTimer(time.Until(next.Next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.m.reminderWake:
			timer.Stop()
			continue
		case <-timer.C:
		}
		if s.m.draining() {
			return
		}
		call, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = s.process(call, store, next, started)
		cancel()
		if err != nil && !errors.Is(err, errScheduleChanged) {
			if ctx.Err() == nil {
				s.m.log("station_reminder_storage_failed")
			}
			return
		}
	}
}

// Changes made in the editor while authorization or a lookup is in flight
// win over the old snapshot. After the durable claim only receipt checks run.
func (s *stationSchedule) transition(t *scheduledText, state, result string) error {
	s.m.remindersMu.Lock()
	defer s.m.remindersMu.Unlock()
	q, err := s.load()
	if err != nil {
		return err
	}
	old, ok := q.Items[t.ID]
	if !ok || old.State != t.State || !old.Updated.Equal(t.Updated) {
		return errScheduleChanged
	}
	t.State, t.LastResult, t.Updated = state, result, time.Now().UTC()
	if state == "waiting_delivery" {
		t.Reminder.Attempts++
		t.Next = t.Updated.Add(bot.DeliveryRetryBackoff(t.Reminder.Attempts))
	}
	return s.save(q, *t)
}

func (s *stationSchedule) process(ctx context.Context, store *companion.Store, t scheduledText, started time.Time) error {
	if ctx.Err() != nil || !s.current() || time.Now().Before(t.Next) || t.State != "waiting" && t.State != "waiting_delivery" {
		return errScheduleChanged
	}
	target := t.Reminder.Target
	send := linuxnative.ToolSend{ThreadID: target, Kind: "text", Text: t.Reminder.Text}
	if a := t.Attachment; a != nil {
		send.Kind, send.Text, send.SourceID = a.Kind, "", a.Upload
	}
	native, ok := s.m.native.(nativeTools)
	if !ok {
		return s.transition(&t, "needs_review", "当前微信服务不支持回执查询")
	}
	key := "reminder-" + t.ID
	send.IdempotencyKey = key
	check := func() error {
		if s.liveKind(ctx, target, send.Kind) != nil || s.checkOrigin(ctx, store, t) != nil {
			return errScheduleAccess
		}
		if t.Attachment != nil {
			return s.validateAttachment(ctx, store, t)
		}
		return nil
	}
	var status linuxnative.ToolStatus
	var err error
	if t.State == "waiting" {
		if t.Reminder.Due.Before(started) {
			return s.transition(&t, "expired", "离线期间已过期，请重新选择发送时间")
		}
		if time.Now().Before(t.Reminder.Due) {
			return errScheduleChanged
		}
		if check() != nil {
			if ctx.Err() != nil {
				return s.transition(&t, "paused", "权限核对中断，请核对后改期")
			}
			return s.transition(&t, "stopped", "当前授权或原消息已变化，未发送")
		}
		status, err = native.LookupSend(ctx, key)
		if errors.Is(err, linuxnative.ErrToolNotFound) {
			if err = s.transition(&t, "waiting_delivery", "已锁定本条消息，正在提交或核对回执"); err != nil {
				return err
			}
			if check() != nil {
				return s.transition(&t, "stopped", "提交前未能核对登录、授权或原消息，未发送")
			}
			status, err = s.m.submitWechat(ctx, native, send)
		} else if err != nil {
			return s.transition(&t, "paused", "原发送编号暂时无法核对，未提交，请核对后改期")
		}
	} else {
		// Even after cancellation of the original authorization we may reconcile
		// an already submitted job for the same login. This never issues a send.
		if s.m.checkWechatSubmission(ctx) != nil {
			return s.transition(&t, "waiting_delivery", "需恢复原微信登录后再核对")
		}
		if t.Reminder.Job != "" {
			status, err = native.ToolSendStatus(ctx, t.Reminder.Job)
		} else {
			status, err = native.LookupSend(ctx, key)
		}
	}
	state, result := "waiting_delivery", "尚无可验证回执，只核对原发送，不重复提交"
	if err == nil && status.ThreadID == target && status.ID != "" && (status.AccountID == "" || status.AccountID == s.account) &&
		matchesScheduledReceipt(send, status) && (t.Reminder.Job == "" || t.Reminder.Job == status.ID) {
		t.Reminder.Job = status.ID
		if send.Kind == "voice" {
			status = scheduledVoiceReceipt(t.Attachment, status)
			if status.State == "partial" {
				result = "语音分段回执不完整，只核对原任务"
			}
		}
		switch status.State {
		case "accepted":
			if status.ServerID != "" {
				t.Reminder.ServerID = status.ServerID
				state, result = "completed", "微信服务已受理"
			}
		case "queued", "submitting", "pending", "running":
			result = "已提交微信，等待受理回执"
		case "cancelled":
			state, result = "cancelled", "微信服务已取消"
		case "failed", "rejected":
			state, result = "failed", "微信服务报告失败，未自动重发"
		}
	}
	if err = s.transition(&t, state, result); err != nil {
		return err
	}
	s.m.record(bot.Record{Event: "station_reminder_delivery", Category: "decision", ThreadID: target, MessageID: t.ID, SendID: t.Reminder.Job, Status: state, Reason: result, Origin: "agent"})
	return nil
}
