package admin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"wechat-bot/internal/companion"
)

// One encrypted queue per account, login epoch and station model revision.
// Never feed these records to the independent task executor.
type stationSchedule struct {
	m                    *Manager
	scope, path, account string
	ai                   DesktopAI
}
type scheduledText struct {
	ID          string                   `json:"id"`
	State       string                   `json:"state"`
	Updated     time.Time                `json:"updated"`
	Title       string                   `json:"title"`
	Reminder    reminderSpec             `json:"reminder"`
	LastResult  string                   `json:"last_result,omitempty"`
	Next        time.Time                `json:"next"`
	Origin      *scheduledOrigin         `json:"origin,omitempty"`
	Attachment  *scheduledAttachment     `json:"attachment,omitempty"`
	Occurrence  *dailyReminderOccurrence `json:"daily_occurrence,omitempty"`
	Generated   string                   `json:"generated,omitempty"`
	Fingerprint string                   `json:"fingerprint"`
}
type scheduledOrigin struct {
	Thread, Sender, Trace, Event, Hash, Pin, Epoch, MessageTime string
	Revision                                                    int
}
type scheduledQueue struct {
	Scope, Account string
	Items          map[string]scheduledText
}
type scheduleChange struct {
	reminderEdit
	Action string `json:"action"`
	ID     string `json:"id"`
	Target string `json:"target"`
	Kind   string `json:"kind,omitempty"`
	Key    string `json:"request_key"`
	Scope  string `json:"source_scope"`
}

var errScheduleChanged = errors.New("提醒或 AI 来源已变化，请刷新提醒任务")
var errScheduleStorage = errors.New("当前来源的提醒记录无法读取或保存，已停止处理")
var errScheduleAccess = errors.New("请核对微信登录、工作站连接、角色引擎、任务权限和目标回复范围")

func (m *Manager) stationSchedule() *stationSchedule {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bridge == nil || !m.config.linked() {
		return nil
	}
	return &stationSchedule{m: m, scope: m.desktopRoundScopeLocked(), account: m.native.Account(), ai: *m.config.AI, path: filepath.Join(m.stateDirFor(m.config, m.executionEpoch), "scheduled-text.dat")}
}
func (s *stationSchedule) current() bool {
	if s == nil || s.scope == "" || s.m.native.Account() != s.account {
		return false
	}
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	return s.m.config.linked() && s.ai == *s.m.config.AI && s.scope == s.m.desktopRoundScopeLocked()
}

// Caller holds remindersMu. Preserve deleted request fingerprints so a
// recovered model call cannot recreate a cancelled or completed message.
func (s *stationSchedule) load() (scheduledQueue, error) {
	var q scheduledQueue
	if !s.current() {
		return q, errScheduleChanged
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return scheduledQueue{Scope: s.scope, Account: s.account, Items: map[string]scheduledText{}}, nil
	}
	if err != nil {
		return q, errScheduleStorage
	}
	raw, err := s.m.bridge.protect(s.path, data, false)
	if err != nil || json.Unmarshal(raw, &q) != nil || q.Scope != s.scope || q.Account != s.account || q.Items == nil {
		return q, errScheduleStorage
	}
	return q, nil
}
func (s *stationSchedule) save(q scheduledQueue, t scheduledText) error {
	if !s.current() {
		return errScheduleChanged
	}
	q.Items[t.ID] = t
	raw, err := json.Marshal(q)
	if err != nil || os.MkdirAll(filepath.Dir(s.path), 0700) != nil {
		return errScheduleStorage
	}
	data, err := s.m.bridge.protect(s.path, raw, true)
	if err != nil || writePrivate(s.path, data) != nil {
		return errScheduleStorage
	}
	return nil
}
func (s *stationSchedule) list() ([]scheduledText, error) {
	s.m.remindersMu.Lock()
	defer s.m.remindersMu.Unlock()
	q, e := s.load()
	if e != nil {
		return nil, e
	}
	items := []scheduledText{}
	for _, t := range q.Items {
		if t.State != "deleted" {
			items = append(items, t)
		}
	}
	slices.SortFunc(items, func(a, b scheduledText) int {
		if n := b.Updated.Compare(a.Updated); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return items, nil
}
func (t scheduledText) public() map[string]any {
	out := map[string]any{"station": true, "id": t.ID, "state": t.State, "updated": t.Updated, "title": t.Title, "requested_text": t.Reminder.Text, "reminder": t.Reminder, "last_result": t.LastResult, "due_at": t.Reminder.Due, "from_agent": t.Origin != nil}
	if t.Occurrence != nil {
		out["daily_occurrence"] = t.Occurrence
	}
	if t.Generated != "" {
		out["generated"] = t.Generated
	}
	if a := t.Attachment; a != nil {
		out["attachment"] = map[string]any{"kind": a.Kind, "filename": a.Name, "bytes": a.Bytes, "variant": a.Variant, "sha256": a.Hash, "source_thread_id": a.Thread, "accepted_parts": a.AcceptedParts, "total_parts": a.TotalParts}
	}
	return out
}
func (t scheduledText) active() bool {
	switch t.State {
	case "waiting", "paused", "waiting_delivery", "generating", "needs_review":
		return true
	}
	return false
}

func (s *stationSchedule) live(ctx context.Context, target string) error {
	return s.liveKind(ctx, target, "text")
}
func (s *stationSchedule) liveKind(ctx context.Context, target, kind string) error {
	if !s.current() || ctx.Err() != nil {
		return errScheduleChanged
	}
	m := s.m
	m.mu.Lock()
	lease := m.execution
	cfg := m.config
	m.mu.Unlock()
	settings := m.agent.config()
	if lease == nil || lease.ctx.Err() != nil || !cfg.Enabled || !cfg.linked() || *cfg.AI != s.ai || !cfg.Companion.Enabled || !canSendScheduled(cfg, kind) || !settings.Enabled || !settings.TasksEnabled || !validID(target) || m.draining() || m.checkWechatSubmission(ctx) != nil {
		return errScheduleAccess
	}
	if ok, e := m.authorizeConversation(ctx, target); e != nil || !ok {
		return errScheduleAccess
	}
	if m.bridge.verify(ctx, m.dir, s.ai) != nil || !s.current() {
		return errScheduleAccess
	}
	return ctx.Err()
}
func (s *stationSchedule) checkOrigin(ctx context.Context, store *companion.Store, t scheduledText) error {
	o := t.Origin
	if o == nil {
		return nil
	}
	if t.Attachment != nil {
		cfg := s.m.agent.config()
		if !cfg.StationOriginals || !cfg.StationForward {
			return errScheduleAccess
		}
	}
	if store == nil || o.Sender != t.Reminder.Target || o.Pin == "" || o.Epoch == "" {
		return errScheduleAccess
	}
	ev, e := store.ReadEvent(ctx, []string{companion.ScopeID("wechat", s.account, o.Thread)}, o.Event)
	if e != nil || ev.Role != "user" || ev.Sender != o.Sender || ev.Trace != o.Trace || ev.Hash != o.Hash || ev.Revision != o.Revision || ev.Source == nil {
		return errScheduleAccess
	}
	a := s.m.stationConversationTools(store, s.ai)
	a.SetTrace(companion.Input{Channel: "wechat", Thread: o.Thread, Sender: o.Sender, Account: s.account, TraceID: o.Trace, MessageTime: o.MessageTime, IsGroup: strings.HasSuffix(o.Thread, "@chatroom")})
	a.epoch = o.Epoch
	if a.pin == "" || a.MemoryResultAuthorization() != o.Pin || a.ValidateGenerationSources(ctx) != nil {
		return errScheduleAccess
	}
	return nil
}

func (s *stationSchedule) change(ctx context.Context, c scheduleChange, origin *scheduledOrigin, actor string) (scheduledText, error) {
	var empty scheduledText
	if c.Scope != s.scope || !s.current() {
		return empty, errScheduleChanged
	}
	if c.Kind != "" && (c.Action != "create" || c.Kind != "notify" && c.Kind != "execute") {
		return empty, errors.New("请在创建时选择发送固定文字或让工作站 AI 到时执行")
	}
	if c.Daily != nil && (c.Action != "create" && c.Action != "update" || c.RunAt != "" || c.Delay != nil) {
		return empty, errors.New("每日时间和单次到期时间只能选择一种")
	}
	if c.Kind == "notify" {
		c.Kind = ""
	} // Preserve earlier one-shot request fingerprints.
	if c.Action == "create" {
		if c.Key == "" || c.Text == nil || c.ID != "" {
			return empty, errors.New("请指定消息内容与本次请求编号")
		}
		if e := s.live(ctx, c.Target); e != nil {
			return empty, e
		}
	}
	s.m.remindersMu.Lock()
	defer s.m.remindersMu.Unlock()
	q, e := s.load()
	if e != nil {
		return empty, e
	}
	t, exists := q.Items[c.ID]
	now := time.Now().UTC()
	if c.Action == "create" {
		source := "console"
		if origin != nil {
			source = agentID(origin.Thread, origin.Sender, origin.Trace, origin.Event)
		}
		id := "linked-" + agentID(s.scope, s.account, source, c.Key)
		body, _ := json.Marshal(c)
		fp := agentID(string(body))
		if old, ok := q.Items[id]; ok {
			if old.Fingerprint != fp || old.State == "deleted" {
				return empty, errScheduleChanged
			}
			return old, nil
		}
		t = scheduledText{ID: id, Title: "定时消息", State: "waiting", Reminder: reminderSpec{Kind: "notify", Target: c.Target}, Origin: origin, Fingerprint: fp}
		if c.Kind == "execute" {
			t.Reminder.Kind = "execute"
			t.Title = "定时执行"
		}
	} else if !exists || t.State == "deleted" || c.ExpectedUpdated == nil || !c.ExpectedUpdated.Equal(t.Updated) || actor != "" && (t.Origin == nil || t.Origin.Sender != actor) {
		return empty, errScheduleChanged
	}
	if t.Occurrence != nil && c.Action != "check" {
		return empty, errors.New("请在原每日计划上操作")
	}
	hasTime := c.RunAt != "" || c.Delay != nil
	if t.Reminder.Daily != nil && hasTime || c.Daily != nil && c.Action != "create" && t.Reminder.Daily == nil {
		return empty, errors.New("修改时间时请保持原计划的重复方式")
	}
	switch c.Action {
	case "create", "update":
		if t.State != "waiting" && t.State != "paused" && t.State != "expired" {
			return empty, errScheduleChanged
		}
		if c.Daily != nil {
			t.Reminder.Daily = c.Daily
			if err := t.nextDaily(q, now); err != nil {
				return empty, err
			}
		} else if c.Action == "create" || hasTime {
			due, err := reminderDue(c.RunAt, c.Delay)
			if err != nil {
				return empty, err
			}
			t.Reminder.Due = due.UTC()
			t.Next = t.Reminder.Due
			if t.State == "expired" {
				t.State = "waiting"
			}
		}
		if c.Title != nil {
			t.Title, e = reminderTitle(*c.Title)
			if e != nil {
				return empty, e
			}
		}
		if c.Text != nil {
			if t.Attachment != nil {
				return empty, errors.New("附件任务只允许修改标题和时间")
			}
			if strings.TrimSpace(*c.Text) == "" || len(*c.Text) > 4096 {
				return empty, errors.New("请输入消息，微信单条文字最多 4096 个 UTF-8 字节")
			}
			t.Reminder.Text = *c.Text
		}
		if t.State != "paused" && !t.Reminder.Due.After(now) {
			return empty, errors.New("请先选择新的到期时间")
		}
		t.LastResult = ""
	case "pause":
		if t.State != "waiting" {
			return empty, errScheduleChanged
		}
		t.State = "paused"
	case "resume":
		if t.State != "paused" {
			return empty, errScheduleChanged
		}
		if t.Reminder.Daily != nil {
			if err := t.nextDaily(q, now); err != nil {
				return empty, err
			}
			t.LastResult = ""
		} else if !t.Reminder.Due.After(now) {
			return empty, errors.New("原时间已过，请先修改时间")
		}
		t.State = "waiting"
	case "cancel":
		if t.State != "generating" && t.State != "waiting" && t.State != "paused" && t.State != "expired" {
			return empty, errScheduleChanged
		}
		t.State = "cancelled"
		t.LastResult = "已取消，未提交"
		if t.Reminder.Daily != nil {
			t.LastResult = "已取消后续计划，已提交的轮次只核对回执"
		}
	case "delete":
		if t.active() {
			return empty, errScheduleChanged
		}
		if t.Reminder.Daily != nil {
			for id, child := range q.Items {
				if child.Occurrence == nil || child.Occurrence.ScheduleID != t.ID {
					continue
				}
				if child.active() {
					return empty, errors.New("仍有每日发送待核对，暂不能删除记录")
				}
				delete(q.Items, id)
			}
		}
		t = scheduledText{ID: t.ID, Fingerprint: t.Fingerprint, State: "deleted"}
	case "check":
		if t.State != "waiting_delivery" {
			return empty, errScheduleChanged
		}
		t.Next = now
	default:
		return empty, errScheduleChanged
	}
	if t.Reminder.Daily != nil && (c.Action == "cancel" || c.Action == "pause" || c.Action == "update") {
		if child, ok := q.Items[t.Reminder.FollowUpTaskID]; ok && (child.State == "waiting" || child.State == "generating") {
			child.State, child.LastResult, child.Updated = "cancelled", "每日计划已变更，本轮未提交", now
			q.Items[child.ID] = child
		}
	}
	t.Updated = now
	if e = s.save(q, t); e != nil {
		return empty, e
	}
	s.m.wakeReminderSchedule()
	return t, nil
}
