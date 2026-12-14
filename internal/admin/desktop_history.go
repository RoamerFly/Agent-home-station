package admin

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
)

func (a *stationConversationAccess) historyTools() []mcptools.Tool {
	tools := stationHistoryTools()
	if a.m.agent != nil && a.m.agent.config().TasksEnabled {
		tools = append(tools, stationReminderTools()...)
	}
	if a.m.agent != nil && a.m.agent.config().StationOriginals {
		tools = append(tools, stationOriginalTool())
		if cfg := a.m.agent.config(); cfg.StationForward && cfg.TasksEnabled {
			tools = append(tools, stationForwardTool())
		}
	}
	return tools
}

func stationHistoryTools() []mcptools.Tool {
	const paging = `"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1}`
	const part = `"offset":{"type":"integer","minimum":0},"length":{"type":"integer","minimum":1}`
	return []mcptools.Tool{
		agentTool("wechat_conversations", "按会话 ID 或群名查询本账号当前工作站来源本地保存的授权会话，按 ID 排序，默认每页 20 条。", `{"type":"object","additionalProperties":false,"properties":{"query":{"type":"string"},`+paging+`}}`),
		agentTool("wechat_read", "查本地已保存的消息，默认当前会话，按时间倒序。sender 为 ID，时间用 RFC3339。默认 10 条，用 next_cursor 或 next_offset 续查。预览截断时用 wechat_message_read。", `{"type":"object","additionalProperties":false,"properties":{"thread_id":{"type":"string","minLength":1},"kind":{"type":"string","enum":["messages"]},"query":{"type":"string"},"sender":{"type":"string"},"since":{"type":"string"},"before":{"type":"string"},"before_message_id":{"type":"string"},"media_kind":{"type":"string","enum":["video","share","video_or_share","image","voice","file"]},"cursor":{"type":"string"},`+paging+`}}`),
		agentTool("wechat_message_read", "按 wechat_read 返回的事件 ID 和版本读取消息正文 text 或指定 media_index 的已保存识别结果 observation、证据摘录 excerpt。按字符分页，默认 1200 字。", `{"type":"object","additionalProperties":false,"required":["event_id","expected_revision"],"properties":{"thread_id":{"type":"string","minLength":1},"event_id":{"type":"string","minLength":1},"expected_revision":{"type":"integer","minimum":1},"part":{"type":"string","enum":["text","observation","excerpt"]},"media_index":{"type":"integer","minimum":0},`+part+`}}`),
		agentTool("tool_output_read", "按 result_id 在本次请求内分段读取较长的微信查询结果。offset 和 length 按字符，默认 1200 字。", `{"type":"object","additionalProperties":false,"required":["result_id"],"properties":{"result_id":{"type":"string","minLength":1},`+part+`}}`),
	}
}

type stationHistoryRequest struct {
	Thread                                     string `json:"thread_id"`
	Query, Sender, Since, Before, Cursor, Part string
	Anchor                                     string `json:"before_message_id"`
	MediaKind                                  string `json:"media_kind"`
	Event                                      string `json:"event_id"`
	Revision                                   int    `json:"expected_revision"`
	Media                                      *int   `json:"media_index"`
	Result                                     string `json:"result_id"`
	Offset, Limit, Length                      int
	ExpectedHash                               string `json:"expected_sha256"`
}

func (a *stationConversationAccess) historyQuery(ctx context.Context, name string, args json.RawMessage) (any, error) {
	raw, err := normalizeListedToolArgs(name, args, a.historyTools())
	if err != nil {
		return nil, err
	}
	var r stationHistoryRequest
	if json.Unmarshal(raw, &r) != nil {
		return nil, argumentError("$", "请检查参数格式和整数范围")
	}
	if name == "tool_output_read" {
		value, ok := a.outputs[r.Result]
		if !ok {
			return nil, memoryRecordUnavailable{}
		}
		return r.segment(value, map[string]any{"result_id": r.Result})
	}
	if name == "wechat_conversations" {
		return a.conversations(r)
	}
	if r.Thread == "" {
		r.Thread = a.trace.Thread
	}
	if !slices.Contains(a.allowed, r.Thread) {
		return nil, errHistoryGrant
	}
	// A fresh generation must never see discarded assistant attempts or previous
	// interpretations of the same incoming attachments through a secondary path.
	if r.Thread == a.trace.Thread && (a.trace.FreshRoundRetry || a.trace.FreshRoundLineage) {
		return nil, memoryRecordUnavailable{}
	}
	if name == "wechat_file_read" {
		return a.readOriginal(ctx, r)
	}
	scopes := []string{companion.ScopeID("wechat", a.trace.Account, r.Thread)}
	if name == "wechat_message_read" {
		ev, e := a.store.ReadEvent(ctx, scopes, r.Event)
		if e != nil || ev.RequestScoped || ev.Role != "user" && ev.Role != "assistant" {
			return nil, memoryRecordUnavailable{}
		}
		if ev.Revision != r.Revision {
			return nil, companion.ErrMemoryConflict
		}
		body := ev.Text
		if r.Part == "" {
			r.Part = "text"
		}
		meta := map[string]any{"thread_id": r.Thread, "event_id": ev.ID, "revision": ev.Revision, "part": r.Part, "complete": ev.Complete}
		if r.Part != "text" {
			if r.Media == nil || *r.Media >= len(ev.IncomingMedia) {
				return nil, argumentError("$.media_index", "请指定该消息已保存的附件序号")
			}
			m := ev.IncomingMedia[*r.Media]
			meta["media_index"], meta["state"], meta["version"], meta["observed_range"] = *r.Media, m.ObservationState, m.ObservationVersion, m.ObservedRange
			body = m.Observation
			if r.Part == "excerpt" {
				body = m.ObservationExcerpt
			}
		} else if r.Media != nil {
			return nil, argumentError("$.media_index", "正文无需指定附件序号")
		}
		return r.segment(body, meta)
	}
	page, err := a.store.SearchMemory(ctx, companion.MemoryQuery{ConversationOnly: true, Scopes: scopes, Originals: true, Order: "time_desc", Query: r.Query, Subject: r.Sender, Since: r.Since, Before: r.Before, BeforeMessageID: r.Anchor, MediaKind: r.MediaKind, Limit: r.Limit, Offset: r.Offset, Cursor: r.Cursor})
	if err != nil {
		return nil, localAgentError(err)
	}
	items := []map[string]any{}
	for _, hit := range page.Items {
		e := hit.Event
		if e == nil || e.RequestScoped || e.Scope != scopes[0] {
			return nil, errHistoryGrant
		}
		attachments := []map[string]any{}
		for i, m := range e.IncomingMedia {
			attachments = append(attachments, map[string]any{"media_index": i, "kind": m.Kind, "filename": m.Filename, "uploader": m.UploaderID, "state": m.ObservationState, "version": m.ObservationVersion, "observed_range": m.ObservedRange})
		}
		items = append(items, map[string]any{"event_id": e.ID, "revision": e.Revision, "message_id": e.Trace, "sender": e.Sender, "sender_name": e.SenderName, "at": e.At, "role": e.Role, "text": e.Text, "text_bytes": e.TextBytes, "complete": e.Complete, "attachments": attachments})
	}
	return map[string]any{"thread_id": r.Thread, "messages": items, "coverage": page.Coverage, "effective_limit": page.EffectiveLimit, "has_more": page.HasMore, "next_offset": page.NextOffset, "next_cursor": page.NextCursor}, nil
}

func (a *stationConversationAccess) conversations(r stationHistoryRequest) (any, error) {
	cfg := a.m.Config().Config
	labels := map[string]string{}
	for _, rule := range cfg.GroupRules {
		if rule.Name != "" {
			labels[rule.ID] = rule.Name
		}
	}
	saved := map[string]time.Time{}
	for _, s := range a.store.Summaries(cfg.Companion, time.Now()) {
		if s.Channel == "wechat" && s.ID == companion.ScopeID("wechat", a.trace.Account, s.Thread) {
			saved[s.Thread] = s.LastInteraction
		}
	}
	items := []map[string]any{}
	for _, id := range a.allowed {
		last, ok := saved[id]
		if !ok || !strings.Contains(strings.ToLower(id+"\n"+labels[id]), strings.ToLower(r.Query)) {
			continue
		}
		items = append(items, map[string]any{"thread_id": id, "name": labels[id], "last_interaction": last})
	}
	if r.Limit == 0 {
		r.Limit = 20
	}
	if r.Offset > len(items) {
		return nil, argumentError("$.offset", "超出会话列表长度")
	}
	next := r.Offset + min(len(items)-r.Offset, r.Limit)
	return map[string]any{"conversations": items[r.Offset:next], "total": len(items), "effective_limit": r.Limit, "next_offset": next, "has_more": next < len(items), "coverage": "local_station_history"}, nil
}

func (r stationHistoryRequest) segment(value string, out map[string]any) (any, error) {
	text := []rune(value)
	if r.Offset > len(text) {
		return nil, argumentError("$.offset", "超出内容长度")
	}
	if r.Length == 0 {
		r.Length = 1200
	}
	next := r.Offset + min(len(text)-r.Offset, r.Length)
	out["text"], out["offset"], out["next_offset"], out["total"], out["has_more"] = string(text[r.Offset:next]), r.Offset, next, len(text), next < len(text)
	return out, nil
}

func (a *stationConversationAccess) RetainToolOutput(ctx context.Context, name, result string) (string, error) {
	if !a.read || !a.EphemeralToolResult(name) || name == "tool_output_read" || a.ValidateGenerationSources(ctx) != nil {
		return "", errHistoryGrant
	}
	if a.outputs == nil {
		a.outputs = map[string]string{}
	}
	id := agentID(a.pin, a.trace.TraceID, name, result)
	a.outputs[id] = result
	return id, nil
}
