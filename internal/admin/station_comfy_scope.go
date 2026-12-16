package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/workspacefs"
)

// The workstation HTTP session belongs to the local owner. Its cookie is
// never proof that a WeChat sender owns a job or a generated artifact.
func (p *permittedTools) stationComfyScope() string {
	if p.trace.TraceID == "" || !p.workspaceExecutionAllowed() || !p.manager.agentTaskActive(p.trace) {
		return ""
	}
	if p.trace.TaskID != "" {
		task, ok := p.manager.agent.lookupTask(p.trace.TaskID, p.trace.Account, p.trace.Thread)
		if !ok || task.Sender != p.trace.Sender || taskSourceThread(task) != p.trace.Thread {
			return ""
		}
	}
	return agentID("station-comfy-v1", p.trace.Account, p.trace.Thread, p.trace.Sender)
}

// Before scoped submissions, a verified original run is the only automatic
// bridge. A poll (even a successful one) never creates ownership.
func (p *permittedTools) legacyComfyRun(jobID string) string {
	if p.trace.TaskID == "" || p.stationComfyScope() == "" {
		return ""
	}
	t, ok := p.manager.agent.lookupTask(p.trace.TaskID, p.trace.Account, p.trace.Thread)
	if !ok || t.Sender != p.trace.Sender || taskSourceThread(t) != p.trace.Thread {
		return ""
	}
	for i := len(t.Actions) - 1; i >= 0; i-- {
		a := t.Actions[i]
		if a.Tool != "station_comfy" || a.ErrorCode != "" || a.State == "" || a.State == "failed" || a.State == "cancelled" || (!t.CorrectionAt.IsZero() && (!a.At.After(t.CorrectionAt) || !t.CorrectionWorkStartedAt.After(t.CorrectionAt))) {
			continue
		}
		var in struct {
			Action string `json:"action"`
		}
		if !a.ComfyRun && (json.Unmarshal([]byte(a.Arguments), &in) != nil || in.Action != "run") {
			continue
		}
		var receipt comfyPollReceipt
		if json.Unmarshal([]byte(a.Result), &receipt) != nil || receipt.State != a.State || len(receipt.JobID) != 64 || !validID(receipt.JobID) {
			continue
		}
		if jobID == "" || receipt.JobID == jobID {
			return receipt.JobID
		}
	}
	return ""
}

func (p *permittedTools) verifyComfyAttachment(ctx context.Context, session stationToolSession, scope, id string) error {
	denied := toolInputError("station_comfy_artifact_not_authorized")
	if scope == "" || p.stationComfyScope() != scope || ctx.Err() != nil {
		return denied
	}
	request := map[string]any{"request_id": "wechat-comfy-" + agentID(scope, id, p.trace.TraceID), "action": "artifact", "artifact_id": id, "wechat_scope": scope}
	if old := p.legacyComfyRun(""); old != "" {
		request["legacy_job_id"] = old
	}
	data, err := p.stationToolRequest(ctx, session, http.MethodPost, "/api/local/project-tools/comfyui/action", request)
	if err != nil {
		return denied
	}
	var reply struct {
		Result struct {
			Scope    string `json:"wechat_scope"`
			Artifact string `json:"artifact_id"`
			Job      string `json:"job_id"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.Result.Scope != scope || reply.Result.Artifact != id || len(reply.Result.Job) != 64 || !validID(reply.Result.Job) || p.stationComfyScope() != scope || ctx.Err() != nil {
		return denied
	}
	return nil
}

func openComfySource(root, rel string) (*os.File, error) {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, ":\x00") {
		return nil, toolInputError("station_comfy_image_source_unavailable")
	}
	base, err := workspacefs.OpenPath(root)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	parent, err := workspacefs.OpenExistingDirectory(base, filepath.Dir(rel))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	name := filepath.Base(rel)
	info, err := parent.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, toolInputError("station_comfy_image_source_unavailable")
	}
	file, err := workspacefs.OpenRegular(parent, name)
	if err != nil {
		return nil, err
	}
	if actual, err := file.Stat(); err != nil || !os.SameFile(info, actual) {
		file.Close()
		return nil, toolInputError("station_comfy_image_source_unavailable")
	}
	return file, nil
}
