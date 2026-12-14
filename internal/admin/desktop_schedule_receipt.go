package admin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"wechat-bot/internal/linuxnative"
)

func (t scheduledText) deliveryRequest() linuxnative.ToolSend {
	send := linuxnative.ToolSend{ThreadID: t.Reminder.Target, Kind: "text", Text: t.Reminder.Text, IdempotencyKey: "reminder-" + t.ID}
	if t.Reminder.Kind == "execute" {
		send.Text = t.Generated
	}
	if a := t.Attachment; a != nil {
		send.Kind, send.Text, send.SourceID = a.Kind, "", a.Upload
	}
	return send
}

type scheduledReceiptReader interface {
	LookupSend(context.Context, string) (linuxnative.ToolStatus, error)
	ToolSendStatus(context.Context, string) (linuxnative.ToolStatus, error)
}

func (t scheduledText) lookupReceipt(ctx context.Context, native scheduledReceiptReader) (linuxnative.ToolStatus, error) {
	if t.Reminder.Job != "" {
		return native.ToolSendStatus(ctx, t.Reminder.Job)
	}
	return native.LookupSend(ctx, t.deliveryRequest().IdempotencyKey)
}

// A paused Agent has no worker lease. A read can still use the login binding
// from the original queue, without claiming a new execution epoch.
func (s *stationSchedule) receiptLogin(ctx context.Context) bool {
	if !s.current() || s.m.connectionPaused() || ctx.Err() != nil {
		return false
	}
	m := s.m
	m.mu.Lock()
	lease, epoch := m.execution, m.executionEpoch
	m.mu.Unlock()
	if lease != nil {
		return lease.verify(ctx) == nil
	}
	client, ok := m.native.(executionIdentity)
	if !ok {
		return false
	}
	binding, err := m.readWechatBinding()
	if err != nil || binding.Digest == "" || binding.Epoch != epoch {
		return false
	}
	live, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	login, err := client.ExecutionScope(live)
	return err == nil && login != "" && live.Err() == nil && binding.Digest == fmt.Sprintf("%x", sha256.Sum256([]byte(login)))
}

// Never wake the submission path to perform a user-requested check. The
// worker can race this read, so transition also verifies the saved version.
func (s *stationSchedule) checkReceipt(ctx context.Context, c scheduleChange, actor string) (scheduledText, error) {
	var empty scheduledText
	s.m.remindersMu.Lock()
	q, err := s.load()
	s.m.remindersMu.Unlock()
	if err != nil {
		return empty, err
	}
	t, ok := q.Items[c.ID]
	if !ok || t.ID != c.ID || c.ExpectedUpdated == nil || !t.Updated.Equal(*c.ExpectedUpdated) ||
		t.Reminder.Daily != nil || (t.State != "waiting_delivery" && t.State != "needs_review") ||
		actor != "" && (t.Origin == nil || t.Origin.Sender != actor || t.Reminder.Target != actor) {
		return empty, errScheduleChanged
	}
	native, ok := s.m.native.(scheduledReceiptReader)
	if !ok {
		return empty, errors.New("当前微信服务不支持回执查询，未重新发送")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	loginErr := errors.New("请恢复原微信登录和连接后再核对回执，未重新发送")
	if !s.receiptLogin(ctx) {
		return empty, loginErr
	}
	status, readErr := t.lookupReceipt(ctx, native)
	if !s.receiptLogin(ctx) {
		return empty, loginErr
	}
	if err = s.applyReceipt(&t, t.deliveryRequest(), status, readErr); err != nil {
		return empty, err
	}
	if t.State == "waiting_delivery" {
		s.m.wakeReminderSchedule()
	}
	return t, nil
}
