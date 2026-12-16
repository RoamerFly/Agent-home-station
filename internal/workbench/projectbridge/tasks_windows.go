package projectbridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/tooltask"
)

type StageRecord struct {
	Stage     string             `json:"-"`
	Task      string             `json:"task_id"`
	Operation string             `json:"operation"`
	Path      string             `json:"path"`
	State     string             `json:"state"`
	Progress  *tooltask.Progress `json:"progress,omitempty"`
	Probe     bool               `json:"-"`
	Blocked   bool               `json:"needs_review,omitempty"`
}

// History is an index, never authority to resume. Copy and upload controls
// re-read the original receipt and validate the current grant independently.
func (g Chat) Tasks(ctx context.Context, caller string, raw json.RawMessage, records []StageRecord, tools []mcptools.Tool, check func(context.Context) error) (string, error) {
	q := struct {
		Cursor string `json:"cursor"`
		Limit  int    `json:"limit"`
	}{Limit: 25}
	if tooltask.Decode(raw, &q) != nil || q.Limit < 1 {
		return "", tooltask.ErrInvalid
	}
	if !g.Allows("server_staged_tasks") || check(ctx) != nil {
		return "", tooltask.ErrDenied
	}
	verify := func() bool {
		v, e := WorkVersion(ctx, g.Access(caller))
		return e == nil && v == g.Authorization && check(ctx) == nil
	}
	if !verify() {
		return "", tooltask.ErrDenied
	}
	seen := map[string]bool{}
	items := []StageRecord{}
	found := q.Cursor == ""
	next := ""
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if r.Stage == "" || seen[r.Stage] || !g.Allows(r.Operation) || r.Probe {
			continue
		}
		if r.State == "rejected" {
			continue
		}
		seen[r.Stage] = true
		if r.State == "completed" || r.State == "cancelled" {
			continue
		}
		if !found {
			found = r.Task == q.Cursor
			continue
		}
		if len(items) == q.Limit {
			next = items[len(items)-1].Task
			break
		}
		r.Blocked = r.State != "partial"
		items = append(items, r)
	}
	if !found {
		return "", errors.New("分段任务已变化，请从第一页重新核对")
	}
	resources := map[string]string{}
	selections := map[string]map[string][]string{}
	names := []string{}
	for _, t := range tools {
		names = append(names, t.Name)
		id := strings.TrimPrefix(strings.TrimPrefix(t.Name, "desktop_project_"), "project_workspace_")
		if label := map[string]string{"rvc": "已授权换声与分离模型", "voice": "已登记声线", "synthesize": "本机合成资源", "transcribe": "本机转写模型", "media": "授权媒体服务", "document": "文档与识别资源", "document_output": "文档输出", "audio": "音频处理", "desktop_comfy": "已授权工作流"}[id]; label != "" {
			resources[t.Name] = label
			// Only project schema choices already exposed to this caller are visible.
			if id == "voice" || id == "rvc" {
				var schema struct{ Properties map[string]json.RawMessage }
				if json.Unmarshal(t.InputSchema, &schema) == nil {
					for _, key := range []string{"voice_id", "model"} {
						var choice struct{ Enum []string }
						if json.Unmarshal(schema.Properties[key], &choice) == nil && len(choice.Enum) > 0 {
							if selections[t.Name] == nil {
								selections[t.Name] = map[string][]string{}
							}
							selections[t.Name][key] = choice.Enum
						}
					}
				}
			}
		}
	}
	data, e := json.Marshal(map[string]any{"state": "completed", "tasks": items, "next_cursor": next, "limit": q.Limit, "resource_access": resources, "resource_ids": selections, "root": ".", "available_tools": names, "note": "仅本次授权的历史记录。按原任务先核对进度，待核对记录不得直接重试。"})
	if !verify() {
		return "", tooltask.ErrDenied
	}
	return string(data), e
}
