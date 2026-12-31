package admin

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
)

func stationReminderTools() []mcptools.Tool {
	return []mcptools.Tool{
		agentTool("agent_clock", "读取当前时间和时区，安排提醒前核对。", `{"type":"object","properties":{},"additionalProperties":false}`),
		agentTool("agent_reminder", "工作站模式下管理本人私聊的单次和每日提醒。仅按明确请求创建，群内请求也只提醒发起人私聊。先查 agent_clock。create 提供 text、稳定 request_key 和 run_at（带时区）、delay_seconds 或 daily（HH:MM 与 IANA 时区）三选一。kind=notify 原文发送，只有明确要求到时使用工作站 AI 时才传 execute，可查已授权会话，只返回本人私聊文字，不操作其他工具。离线错过的每日任务不补发。list 按更新时间倒序，默认每页 20 条。修改、暂停、恢复、取消时提供 id 和列表的 updated 作为 expected_updated。已提交只能核对，不重复发。", `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["create","list","pause","resume","update","cancel","check"]},"kind":{"type":"string","enum":["notify","execute"]},"destination":{"type":"string","enum":["private","current"]},"id":{"type":"string"},"title":{"type":"string"},"text":{"type":"string"},"request_key":{"type":"string","minLength":1},"expected_updated":{"type":"string"},"run_at":{"type":"string"},"daily":{"type":"object","properties":{"time":{"type":"string"},"end_time":{"type":"string","description":"仅明确要求每天随机时填写同日结束时间 HH:MM，含首尾分钟"},"timezone":{"type":"string"}},"required":["time","timezone"],"additionalProperties":false},"delay_seconds":{"type":"integer","minimum":1},"query":{"type":"string"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1},"status":{"type":"string","enum":["active","all","history"]}}}`),
	}
}
func (a *stationConversationAccess) scheduleTool(ctx context.Context, name string, args json.RawMessage) (any, error) {
	if !a.m.agent.config().TasksEnabled {
		return nil, errScheduleAccess
	}
	raw, e := normalizeListedToolArgs(name, args, stationReminderTools())
	if e != nil {
		return nil, e
	}
	if name == "agent_clock" {
		now := time.Now()
		zone, offset := now.Zone()
		return map[string]any{"now": now.Format(time.RFC3339Nano), "utc": now.UTC().Format(time.RFC3339Nano), "unix_seconds": now.Unix(), "timezone": zone, "utc_offset_seconds": offset}, nil
	}
	var r struct {
		scheduleChange
		Destination, Query, Status string
		Offset, Limit              int
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil, argumentError("$", "请核对时间或参数格式")
	}
	queue := a.m.stationSchedule()
	if queue == nil || queue.scope != a.scope {
		return nil, errScheduleChanged
	}
	if r.Action == "list" {
		items, err := queue.list()
		if err != nil {
			return nil, err
		}
		matches := []map[string]any{}
		for _, t := range items {
			if t.Origin == nil || t.Origin.Sender != a.trace.Sender || t.Reminder.Target != a.trace.Sender {
				continue
			}
			if r.Status == "active" && !t.active() || r.Status == "history" && t.active() || !strings.Contains(strings.ToLower(t.Title+"\n"+t.Reminder.Text), strings.ToLower(r.Query)) {
				continue
			}
			matches = append(matches, t.public())
		}
		if r.Offset > len(matches) {
			return nil, argumentError("$.offset", "超出任务列表长度")
		}
		if r.Limit == 0 {
			r.Limit = 20
		}
		next := r.Offset + min(len(matches)-r.Offset, r.Limit)
		return map[string]any{"items": matches[r.Offset:next], "effective_limit": r.Limit, "next_offset": next, "has_more": next < len(matches), "total": len(matches)}, nil
	}
	r.Scope = queue.scope
	var origin *scheduledOrigin
	if r.Action == "create" {
		if a.trace.IsGroup && r.Destination == "current" {
			return nil, argumentError("$.destination", "此来源的提醒仅发起人本人私聊可收，请确认私聊目标")
		}
		origin, e = a.scheduleOrigin(ctx)
		if e != nil {
			return nil, e
		}
		r.Target = a.trace.Sender
	}
	t, e := queue.change(ctx, r.scheduleChange, origin, a.trace.Sender)
	if e != nil {
		return nil, e
	}
	return t.public(), nil
}

func (a *stationConversationAccess) scheduleOrigin(ctx context.Context) (*scheduledOrigin, error) {
	if a.trace.FreshRoundRetry || a.trace.FreshRoundLineage {
		return nil, errScheduleAccess
	}
	ref, ok := a.store.SourceForInput(a.trace)
	if !ok || ref.EventID == "" {
		return nil, errScheduleAccess
	}
	ev, e := a.store.ReadEvent(ctx, []string{companion.ScopeID("wechat", a.trace.Account, a.trace.Thread)}, ref.EventID)
	if e != nil || ev.Role != "user" || ev.Trace != a.trace.TraceID || ev.Sender != a.trace.Sender || ev.Source == nil {
		return nil, errScheduleAccess
	}
	return &scheduledOrigin{Thread: a.trace.Thread, Sender: a.trace.Sender, Trace: a.trace.TraceID, Event: ev.ID, Revision: ev.Revision, Hash: ev.Hash, Pin: a.MemoryResultAuthorization(), Epoch: a.epoch, MessageTime: a.trace.MessageTime}, nil
}
