package admin

import (
	"context"
	"encoding/json"
	"slices"

	"wechat-bot/internal/mcptools"
)

func stationForwardTool() mcptools.Tool {
	return agentTool("wechat_forward_file", "应本人明确请求将授权会话内收到的附件转给发起人本人私聊。先用 wechat_read 确认来源和版本。立即转发传 immediate=true，定时传 run_at 或 delay_seconds。相同请求复用 request_key。排队不等于送达，使用 agent_reminder 的 list/check 核对，未提交前可取消。", `{"type":"object","additionalProperties":false,"required":["source_thread_id","event_id","expected_revision","media_index","request_key"],"properties":{"source_thread_id":{"type":"string","minLength":1},"event_id":{"type":"string","minLength":1},"expected_revision":{"type":"integer","minimum":1},"media_index":{"type":"integer","minimum":0},"request_key":{"type":"string","minLength":1},"immediate":{"type":"boolean"},"run_at":{"type":"string"},"delay_seconds":{"type":"integer","minimum":1}}}`)
}
func (a *stationConversationAccess) forwardToOwner(ctx context.Context, args json.RawMessage) (any, error) {
	cfg := a.m.agent.config()
	if !cfg.StationOriginals || !cfg.StationForward || !cfg.TasksEnabled {
		return nil, errScheduleAccess
	}
	raw, err := normalizeListedToolArgs("wechat_forward_file", args, []mcptools.Tool{stationForwardTool()})
	if err != nil {
		return nil, err
	}
	var r forwardSelection
	if json.Unmarshal(raw, &r) != nil || !slices.Contains(a.allowed, r.Thread) {
		return nil, errScheduleAccess
	}
	q := a.m.stationSchedule()
	if q == nil || q.scope != a.scope {
		return nil, errScheduleChanged
	}
	origin, err := a.scheduleOrigin(ctx)
	if err != nil {
		return nil, err
	}
	r.Target = a.trace.Sender
	t, err := q.forward(ctx, a.store, r, origin)
	if err != nil {
		return nil, err
	}
	return t.public(), nil
}
