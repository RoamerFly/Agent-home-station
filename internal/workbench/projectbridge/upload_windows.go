package projectbridge

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

// Staging identity and replacement ranges are never selected by a continuation.
func (g Chat) uploadParams(ctx context.Context, caller, task, op string, raw json.RawMessage) (string, json.RawMessage, error) {
	invalid := tooltask.ErrInvalid
	if op != "server_upload_step" {
		var body map[string]json.RawMessage
		if tooltask.Decode(raw, &body) != nil || body == nil {
			return "", nil, invalid
		}
		for k := range body {
			switch k {
			case "path", "content", "encoding", "total_bytes", "payload_sha256":
			case "offset", "length", "expected_sha256":
				if op != "server_edit" {
					return "", nil, invalid
				}
			default:
				return "", nil, invalid
			}
		}
		if body["total_bytes"] == nil && body["payload_sha256"] == nil {
			return op, raw, nil
		}
		var total int64
		var digest string
		if json.Unmarshal(body["total_bytes"], &total) != nil || total < 1 || json.Unmarshal(body["payload_sha256"], &digest) != nil || len(digest) != 64 {
			return "", nil, invalid
		}
		delete(body, "total_bytes")
		delete(body, "payload_sha256")
		body["upload"], _ = json.Marshal(map[string]any{"id": task, "total_bytes": total, "sha256": digest, "offset": 0})
		data, err := json.Marshal(body)
		return op, data, err
	}
	var step struct {
		ID       string  `json:"task_id"`
		Action   string  `json:"action"`
		Content  *string `json:"content"`
		Encoding string  `json:"encoding"`
	}
	if tooltask.Decode(raw, &step) != nil || !strings.HasPrefix(step.ID, "chat-") {
		return "", nil, invalid
	}
	probe := tooltask.Request{Protocol: tooltask.Protocol, TaskID: step.ID, Caller: caller, Tool: projecttask.ID, Action: "status"}
	r, err := g.Access(caller).ChangeTask(ctx, probe, g.Authorization, strings.ToLower(g.Program.SHA256))
	var next map[string]json.RawMessage
	var u struct {
		ID     string `json:"id"`
		Total  int64  `json:"total_bytes"`
		SHA    string `json:"sha256"`
		Offset int64  `json:"offset"`
		Prefix string `json:"prefix_sha256"`
		Probe  bool   `json:"probe,omitempty"`
		Abort  bool   `json:"abort,omitempty"`
	}
	if err != nil || r.TaskID != step.ID || r.Caller != caller || r.Tool != projecttask.ID || r.State != "partial" || r.CancelRequested || (r.Operation != "server_write" && r.Operation != "server_edit") || !g.Allows(r.Operation) || tooltask.Decode(r.Continuation, &next) != nil || tooltask.Decode(next["upload"], &u) != nil || !strings.HasPrefix(u.ID, "chat-") || u.Offset <= 0 || u.Offset != r.Progress.Processed || u.Total != r.Progress.Total || u.Probe || u.Abort {
		return "", nil, errors.New("原分段任务不可用，请核对原授权、任务编号和操作记录")
	}
	switch step.Action {
	case "append":
		if step.Content == nil || *step.Content == "" {
			return "", nil, invalid
		}
		next["content"], _ = json.Marshal(*step.Content)
		next["encoding"], _ = json.Marshal(step.Encoding)
	case "probe", "abort":
		if step.Content != nil || step.Encoding != "" {
			return "", nil, invalid
		}
		u.Probe, u.Abort = step.Action == "probe", step.Action == "abort"
		next["upload"], _ = json.Marshal(u)
		next["content"] = json.RawMessage(`""`)
	default:
		return "", nil, invalid
	}
	data, err := json.Marshal(next)
	return r.Operation, data, err
}

// A staging ID is always the first task ID, even on later pages.
func StagingID(req tooltask.Request) string {
	type part struct{ ID string }
	var p struct{ Upload, Transfer, Batch *part }
	if json.Unmarshal(req.Parameters, &p) == nil {
		for _, v := range []*part{p.Upload, p.Transfer, p.Batch} {
			if v != nil && strings.HasPrefix(v.ID, "chat-") {
				return v.ID
			}
		}
	}
	return ""
}

// ReviewStaging is for the local owner UI only. The history entry supplies
// both identities. The first chat task ID doubles as the staging key.
func ReviewStaging(ctx context.Context, root, caller, current, grant, task, confirmation string) (projecttask.CleanupPreview, error) {
	var empty projecttask.CleanupPreview
	id, e := hex.DecodeString(grant)
	if e != nil || len(id) != 32 || grant == current || !strings.HasPrefix(task, "chat-") {
		return empty, tooltask.ErrDenied
	}
	a := projecttask.Access{State: filepath.Join(root, "Projects", grant), Caller: caller, Session: grant}
	result, err := a.CleanupUpload(ctx, task, confirmation)
	if err != nil {
		return empty, errors.New("没有可清理的暂存，或暂存已变化。请核对首次分段记录。")
	}
	return result, nil
}
