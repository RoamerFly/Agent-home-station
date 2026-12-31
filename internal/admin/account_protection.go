package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wechat-bot/internal/linuxnative"
)

type protectionNative interface {
	BindProtection(func() bool, int64, func(int64))
	SetAutoConnect(context.Context, bool) error
	DisconnectRetainingTrust(context.Context) error
}

type accountProtection struct {
	blocked            atomic.Bool
	preserveUnreadable bool
	mu                 sync.Mutex
	record             protectionRecord
}

type protectionRecord struct {
	Account  string                    `json:"account"`
	Reason   string                    `json:"reason,omitempty"`
	Since    time.Time                 `json:"since"`
	Cursor   int64                     `json:"cursor,omitempty"`
	Issue    string                    `json:"issue,omitempty"`
	Missed   map[string]missedReminder `json:"missed,omitempty"`
	Reviewed map[string]time.Time      `json:"reviewed,omitempty"`
}
type missedReminder struct {
	Task  string    `json:"task"`
	Due   time.Time `json:"due"`
	Last  time.Time `json:"last"`
	Title string    `json:"title"`
	Text  string    `json:"text"`
}

func (m *Manager) protectionPath() string { return filepath.Join(m.dir, "account-protection.json") }

// Snapshot by value so slow native operations never hold the status lock.
func (m *Manager) protectionSnapshot() protectionRecord {
	p := &m.protection
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.record
	v.Missed = make(map[string]missedReminder, len(p.record.Missed))
	for k, item := range p.record.Missed {
		v.Missed[k] = item
	}
	v.Reviewed = make(map[string]time.Time, len(p.record.Reviewed))
	for k, t := range p.record.Reviewed {
		v.Reviewed[k] = t
	}
	return v
}
func (m *Manager) storeProtection(v protectionRecord) error {
	// Store only identifiers and dates. In particular, linked reminders must
	// remain in their encrypted schedule, not in a plaintext copy.
	disk := v
	disk.Missed = make(map[string]missedReminder, len(v.Missed))
	for k, item := range v.Missed {
		item.Title = ""
		item.Text = ""
		disk.Missed[k] = item
	}
	if m.protection.preserveUnreadable {
		return errors.New("原保护记录不可读，已停止自动操作，请核对磁盘和备份")
	}
	data, err := json.Marshal(disk)
	if err == nil {
		err = writePrivate(m.protectionPath(), data)
	}
	if err != nil {
		return errors.New("账号保护记录保存失败，请检查磁盘后重试暂停")
	}
	m.protection.mu.Lock()
	m.protection.record = v
	m.protection.mu.Unlock()
	return nil
}

func (m *Manager) initProtection() {
	n, ok := m.native.(protectionNative)
	if !ok {
		return
	}
	p := &m.protection
	account := m.native.Account()
	data, err := os.ReadFile(m.protectionPath())
	var v protectionRecord
	if errors.Is(err, os.ErrNotExist) {
		v.Account = account
	}
	invalid := !errors.Is(err, os.ErrNotExist) && (err != nil || json.Unmarshal(data, &v) != nil || v.Account != account || v.Cursor < 0)
	if invalid {
		p.preserveUnreadable = err != nil || writePrivate(m.protectionPath()+".invalid-"+randomToken(), data) != nil
		v = protectionRecord{Account: account, Reason: "record_error", Since: time.Now()}
	}
	p.record = v
	p.blocked.Store(v.Reason != "")
	if listener, ok := n.(interface{ BindRetryLimit(func(int64)) }); ok {
		listener.BindRetryLimit(func(cursor int64) { m.tripProtection("retry_limit", cursor) })
	}
	n.BindProtection(p.blocked.Load, v.Cursor, func(cursor int64) { m.tripProtection("auth_required", cursor) })
	if invalid {
		m.pauseAccount(v.Reason, 0)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	status, e := m.native.Status(ctx)
	if v.Reason != "" {
		if v.Issue != "" || e == nil && (status.Connection == "online" || status.AutoConnect != nil && *status.AutoConnect) {
			m.pauseAccount(v.Reason, v.Cursor)
		}
	} else if e == nil && m.nativePaused(status) {
		m.pauseAccount(nativeStopReason(status), 0)
	}
}
func nativeStopReason(s linuxnative.Status) string {
	if s.Reconnect != nil && (s.Reconnect.Stopped == "retry_limit" || s.Reconnect.Stopped == "auth_required") {
		return s.Reconnect.Stopped
	}
	return "native_paused"
}
func (m *Manager) nativePaused(s linuxnative.Status) bool {
	return s.AccountID == m.native.Account() && s.AutoConnect != nil && !*s.AutoConnect && s.Connection == "disconnected"
}

// Called on the worker's event path. Close admission and cancel before returning
// the event page. Never wait for the worker from its own goroutine.
func (m *Manager) tripProtection(reason string, cursor int64) {
	if _, ok := m.native.(protectionNative); !ok || !m.protection.blocked.CompareAndSwap(false, true) {
		return
	}
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	go m.pauseAccount(reason, cursor)
}
func (m *Manager) pauseAccount(reason string, cursor int64) {
	m.op.Lock()
	defer m.op.Unlock()
	m.protection.blocked.Store(true)
	v := m.protectionSnapshot()
	v.Account = m.native.Account()
	if v.Reason == "" {
		v.Reason = reason
		v.Since = time.Now()
	}
	if cursor > v.Cursor {
		v.Cursor = cursor
	}
	v.Issue = "暂停处理中，尚未确认断开"
	_ = m.storeProtection(v)
	// Also leave a disabled bot in config for an older build.
	cfg := m.runtimeConfig()
	cfg.Enabled = false
	m.mu.Lock()
	m.config.Enabled = false
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	var issues []string
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil || writePrivate(filepath.Join(m.dir, "config.json"), data) != nil {
		issues = append(issues, "停用配置未保存")
	}
	if n, ok := m.native.(protectionNative); ok {
		for _, fn := range []func(context.Context) error{func(ctx context.Context) error { return n.SetAutoConnect(ctx, false) }, n.DisconnectRetainingTrust} {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := fn(ctx)
			cancel()
			if err != nil {
				issues = append(issues, err.Error())
			}
		}
	} else {
		issues = append(issues, "原生服务未支持保留资料断开")
	}
	if m.stop() != nil {
		issues = append(issues, "Agent 停止尚未确认")
	}
	v.Issue = strings.Join(issues, "。")
	if err := m.storeProtection(v); err != nil {
		v.Issue = err.Error() + "。" + v.Issue
		m.protection.mu.Lock()
		m.protection.record = v
		m.protection.mu.Unlock()
	}
	m.log("wechat_account_protected")
}

// Keep one range per schedule, including across a restart. The scheduler still
// owns original tasks and receipt reconciliation. Never create a send job here.
func (m *Manager) collectMissed(v *protectionRecord, now time.Time) {
	if (v.Reason == "" && len(v.Missed) == 0) || m.agent == nil {
		return
	}
	var tasks []agentTask
	linked := m.stationSchedule()
	var queue scheduledQueue
	if linked != nil {
		m.remindersMu.Lock()
		var err error
		queue, err = linked.load()
		m.remindersMu.Unlock()
		if err != nil {
			v.Issue = "工作站提醒记录不可读，请核对来源和权限"
			return
		}
		for _, item := range queue.Items {
			if item.Occurrence == nil && item.Attachment == nil {
				r := item.Reminder
				tasks = append(tasks, agentTask{ID: item.ID, Title: item.Title, RequestedText: r.Text, State: item.State, Reminder: &r})
			}
		}
	} else {
		tasks = m.agent.active(m.native.Account(), "")
	}
	for k, old := range v.Missed {
		old.Title = "历史提醒（请核对原任务）"
		old.Text = ""
		v.Missed[k] = old
	}
	for _, t := range tasks {
		r := t.Reminder
		if old, ok := v.Missed[t.ID]; ok && r != nil {
			old.Title = t.Title
			old.Text = t.RequestedText
			v.Missed[t.ID] = old
		}
		if v.Reason == "" || r == nil || r.Job != "" || r.Due.IsZero() || r.Due.After(now) || t.State != "waiting" && t.State != "pending" {
			continue
		}
		claimed := func(id string) bool {
			if linked != nil {
				_, ok := queue.Items["linked-"+id]
				return ok
			}
			child, ok := m.agent.lookupTask(id, t.Account, t.Thread)
			return ok && child.ParentID == t.ID
		}
		due, last := r.Due, r.Due
		if r.Daily != nil {
			_, zone, err := r.Daily.clock()
			if err != nil {
				continue
			}
			due = due.In(zone)
			if reviewed := v.Reviewed[t.ID]; !due.After(reviewed) {
				due, err = r.Daily.nextFor(reviewed, t.ID)
				if err != nil {
					continue
				}
			}
			if claimed(dailyOccurrenceID(t.ID, due)) {
				due, err = r.Daily.nextFor(due, t.ID)
				if err != nil {
					continue
				}
			}
			local := now.In(zone)
			midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone)
			for back := 0; back < 8; back++ {
				last, err = r.Daily.nextFor(midnight.AddDate(0, 0, -back).Add(-time.Nanosecond), t.ID)
				if err == nil && !last.After(now) {
					break
				}
			}
			if err != nil || last.Before(due) || last.After(now) {
				continue
			}
		} else if r.FollowUpTaskID != "" || !due.After(v.Reviewed[t.ID]) {
			continue
		} else if claimed(agentID("reminder-followup", t.ID)) {
			continue
		}
		if old, ok := v.Missed[t.ID]; ok && old.Due.Before(due) {
			due = old.Due
		}
		v.Missed[t.ID] = missedReminder{t.ID, due, last, t.Title, t.RequestedText}
	}
}

func (m *Manager) protectionView() map[string]any {
	v := m.protectionSnapshot()
	m.collectMissed(&v, time.Now())
	return map[string]any{"active": m.protection.blocked.Load(), "reason": v.Reason, "since": v.Since, "issue": v.Issue, "missed": v.Missed}
}

func (m *Manager) reviewProtection(action, id string, last time.Time) error {
	m.op.Lock()
	defer m.op.Unlock()
	v := m.protectionSnapshot()
	m.collectMissed(&v, time.Now())
	if action == "review" {
		item, ok := v.Missed[id]
		if !ok || !last.Equal(item.Last) {
			return errors.New("提醒记录已变化，请刷新后核对")
		}
		delete(v.Missed, id)
		v.Reviewed[id] = last
		return m.storeProtection(v)
	}
	if !m.protection.blocked.Load() || v.Reason == "" || v.Issue != "" {
		return errors.New("暂停未确认或状态已变化，请核对后重试")
	}
	n, ok := m.native.(protectionNative)
	if !ok {
		return errors.New("原生服务不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	next := v
	next.Reason = ""
	next.Since = time.Time{}
	err := n.SetAutoConnect(ctx, true)
	if err == nil {
		err = m.storeProtection(next)
	}
	if err != nil {
		// A lost PATCH response is ambiguous. Restore the safe preference even
		// when the enabling call reported failure.
		rollback, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if n.SetAutoConnect(rollback, false) != nil {
			v.Issue = "解除未完成，自动连接状态未知，请重试暂停"
			if m.storeProtection(v) != nil {
				m.protection.mu.Lock()
				m.protection.record = v
				m.protection.mu.Unlock()
			}
			return errors.New(v.Issue)
		}
		return err
	}
	m.protection.blocked.Store(false)
	m.setState("disabled")
	m.log("wechat_account_released")
	return nil
}

// Only counts cross the workstation boundary, even in multi-account mode.
func (s *Server) protectionSummary(w http.ResponseWriter, r *http.Request) {
	managers := []*Manager{s.manager}
	if a := s.accounts; a != nil {
		a.mu.Lock()
		managers = nil
		for _, item := range a.items {
			if item.manager != nil && !item.record.Removed {
				managers = append(managers, item.manager)
			}
		}
		a.mu.Unlock()
	}
	var active, issues, missed int
	for _, m := range managers {
		v := m.protectionSnapshot()
		if m.protection.blocked.Load() {
			active++
		}
		if v.Issue != "" {
			issues++
		}
		m.collectMissed(&v, time.Now())
		missed += len(v.Missed)
	}
	respond(w, 200, map[string]int{"active": active, "issues": issues, "missed": missed})
}

func (s *Server) accountProtection(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action  string    `json:"action"`
		Account string    `json:"account"`
		Confirm bool      `json:"confirm"`
		Task    string    `json:"task"`
		Last    time.Time `json:"last"`
		Prompt  string    `json:"prompt"`
	}
	if !decode(w, r, &in) {
		return
	}
	m := s.manager
	if in.Account != m.native.Account() || !in.Confirm {
		fail(w, 400, "请核对当前账号并确认操作")
		return
	}
	switch in.Action {
	case "pause":
		m.pauseAccount("owner", 0)
	case "release", "review":
		if err := m.reviewProtection(in.Action, in.Task, in.Last); err != nil {
			fail(w, 409, err.Error())
			return
		}
		if in.Action == "release" {
			s.loginMu.Lock()
			s.operation = ""
			s.loginMu.Unlock()
		}
	case "draft":
		if (!m.protection.blocked.Load() && len(m.protectionSnapshot().Missed) == 0) || strings.TrimSpace(in.Prompt) == "" {
			fail(w, 400, "请在保护中或核对提醒时填写拟稿要求")
			return
		}
		cfg := m.runtimeConfig()
		cfg.SystemPrompt = "仅拟一条待主人核对的微信草稿，返回纯文本。无法查询外部信息，缺少的事实和数字标记为待核实，不能声称已经发送。"
		if cfg.linked() {
			draft, err := m.bridge.reply(r.Context(), m.dir, *cfg.AI, cfg.SystemPrompt, []map[string]string{{"role": "user", "content": in.Prompt}})
			if err != nil {
				fail(w, 502, "工作站拟稿失败，未发消息。可手写草稿")
				return
			}
			respond(w, 200, map[string]string{"draft": draft})
			return
		}
		model, err := m.inMemoryModel(cfg)
		if err != nil {
			fail(w, 400, "独立模型不可用，可手写草稿")
			return
		}
		defer model.CloseIdleConnections()
		draft, err := model.Complete(r.Context(), in.Prompt)
		if err != nil {
			fail(w, 502, "拟稿失败，未发消息。可手写草稿")
			return
		}
		respond(w, 200, map[string]string{"draft": draft})
		return
	default:
		fail(w, 400, "未知操作")
		return
	}
	respond(w, 200, m.protectionView())
}
