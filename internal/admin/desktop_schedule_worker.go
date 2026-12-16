package admin

import (
	"context"
	"errors"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

func (s *stationSchedule) run(ctx context.Context, store *companion.Store) {
	started := time.Now()
	// Model calls can take longer than a send. Let the same scheduler keep
	// handling fixed messages, calendar changes and outstanding receipts.
	ctx, cancelRun := context.WithCancel(ctx)
	var generated chan error
	var generatingID string
	defer func() {
		cancelRun()
		if generated != nil {
			<-generated
		}
	}()
	for ctx.Err() == nil && s.current() {
		items, err := s.list()
		if err != nil {
			s.m.log("station_reminder_storage_failed")
			return
		}
		var next scheduledText
		for _, t := range items {
			if generated != nil && (t.ID == generatingID || t.needsModel() || t.State == "generating") {
				continue
			}
			if t.State != "waiting" && t.State != "waiting_delivery" && t.State != "generating" {
				continue
			}
			if next.ID == "" || t.Next.Before(next.Next) {
				next = t
			}
		}
		var due <-chan time.Time
		var timer *time.Timer
		if next.ID != "" {
			timer = time.NewTimer(time.Until(next.Next))
			due = timer.C
		}
		stopTimer := func() {
			if timer != nil {
				timer.Stop()
			}
		}
		select {
		case <-ctx.Done():
			stopTimer()
			return
		case <-s.m.reminderWake:
			stopTimer()
			continue
		case err = <-generated:
			generated = nil
			stopTimer()
			if err != nil && !errors.Is(err, errScheduleChanged) {
				s.m.log("station_reminder_storage_failed")
				return
			}
			continue
		case <-due:
		}
		if s.m.draining() {
			return
		}
		if next.needsModel() {
			generatingID = next.ID
			generated = make(chan error, 1)
			go func(task scheduledText, done chan<- error) {
				done <- s.process(ctx, store, task, started)
			}(next, generated)
			continue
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
	if slot := t.Occurrence; slot != nil {
		// A held one-shot cannot be edited independently of its parent.
		if state == "paused" {
			state = "failed"
			t.State = state
		}
		if state == "stopped" || state == "failed" && t.Reminder.Attempts == 0 {
			parent := q.Items[slot.ScheduleID]
			if parent.State == "waiting" && parent.Reminder.FollowUpTaskID == t.ID {
				parent.State, parent.LastResult, parent.Updated = "paused", "本轮未能执行，请核对后恢复计划", t.Updated
				q.Items[parent.ID] = parent
			}
		}
	}
	if state == "waiting_delivery" {
		t.Reminder.Attempts++
		t.Next = t.Updated.Add(bot.DeliveryRetryBackoff(t.Reminder.Attempts))
	}
	return s.save(q, *t)
}

func (s *stationSchedule) process(ctx context.Context, store *companion.Store, t scheduledText, started time.Time) error {
	if ctx.Err() != nil || !s.current() || time.Now().Before(t.Next) {
		return errScheduleChanged
	}
	if t.State == "generating" {
		return s.transition(&t, "failed", "上次生成中断，未自动重复调用模型")
	}
	if t.State != "waiting" && t.State != "waiting_delivery" {
		return errScheduleChanged
	}
	if t.Reminder.Daily != nil {
		return s.advanceDaily(t, started, time.Now().UTC())
	}
	target := t.Reminder.Target
	send := t.deliveryRequest()
	native, ok := s.m.native.(nativeTools)
	if !ok {
		if t.State == "waiting" {
			return s.transition(&t, "paused", "当前微信服务不支持回执查询，未提交，请恢复服务后改期")
		}
		return s.transition(&t, "needs_review", "当前微信服务不支持回执查询，请恢复原服务后手动核对")
	}
	check := func() error {
		if t.Occurrence != nil && !time.Now().Before(t.Occurrence.ExpiresAt) {
			return errScheduleAccess
		}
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
		if t.Reminder.Due.Before(started) || t.Occurrence != nil && !time.Now().Before(t.Occurrence.ExpiresAt) {
			if t.Occurrence != nil {
				return s.transition(&t, "expired", "本轮已过期，未补发")
			}
			return s.transition(&t, "expired", "离线期间已过期，请重新选择发送时间")
		}
		if time.Now().Before(t.Reminder.Due) {
			return errScheduleChanged
		}
		if reason := check(); reason != nil {
			if ctx.Err() != nil {
				return s.transition(&t, "paused", "权限核对中断，请核对后改期")
			}
			return s.transition(&t, "stopped", stoppedReason(reason))
		}
		status, err = native.LookupSend(ctx, send.IdempotencyKey)
		if errors.Is(err, linuxnative.ErrToolNotFound) {
			if t.needsModel() {
				if err = s.transition(&t, "generating", "正在使用工作站 AI 执行"); err != nil {
					return err
				}
				text, e := s.generate(ctx, store, t)
				if e != nil || check() != nil {
					return s.transition(&t, "failed", "工作站 AI 未能返回可投递的文字或授权已变化，未发送")
				}
				t.Generated, send.Text = text, text
			}
			if err = s.transition(&t, "waiting_delivery", "已锁定本条消息，正在提交或核对回执"); err != nil {
				return err
			}
			if reason := check(); reason != nil {
				return s.transition(&t, "stopped", stoppedReason(reason))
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
		status, err = t.lookupReceipt(ctx, native)
	}
	return s.applyReceipt(&t, send, status, err)
}

func stoppedReason(reason error) string {
	if errors.Is(reason, errOriginal) {
		return "未能核对原附件或消息版本，已停止转发。请在原会话检查附件及读取权限，未发送"
	}
	return "当前登录、授权或原消息已变化，未发送"
}

func (s *stationSchedule) applyReceipt(t *scheduledText, send linuxnative.ToolSend, status linuxnative.ToolStatus, err error) error {
	target := t.Reminder.Target
	state, result := "waiting_delivery", "尚无可验证回执，只核对原发送，不重复提交"
	if t.State == "needs_review" {
		state = "needs_review"
	}
	if err == nil && status.ThreadID == target && status.ID != "" && (status.AccountID == "" || status.AccountID == s.account) &&
		wechatapp.MatchesScheduledReceipt(send, status) && (t.Reminder.Job == "" || t.Reminder.Job == status.ID) {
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
			state, result = "waiting_delivery", "已提交微信，等待受理回执"
		case "needs_review":
			state, result = "needs_review", "微信服务未确认结果，请核对原会话和回执，不会自动重发"
		case "cancelled":
			state, result = "cancelled", "微信服务已取消"
		case "failed", "rejected":
			state, result = "failed", "微信服务报告失败，未自动重发"
		}
	}
	if err = s.transition(t, state, result); err != nil {
		return err
	}
	s.m.record(bot.Record{Event: "station_reminder_delivery", Category: "decision", ThreadID: target, MessageID: t.ID, SendID: t.Reminder.Job, Status: state, Reason: result, Origin: "agent"})
	return nil
}
