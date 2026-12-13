package admin

import (
	"context"
	"encoding/json"
	"strings"
	"wechat-bot/internal/localasr"
	"wechat-bot/internal/mcptools"
)

func diagnosticsTool() mcptools.Tool {
	return agentTool("agent_diagnostics", "Read structured operational diagnostics for this conversation, without credentials or raw prompts. Filter by message_id and paginate with next_offset. Does not send a WeChat message. Input {thread_id?:string,message_id?:string,offset?:integer,limit?:integer}.", `{"type":"object","properties":{"thread_id":{"type":"string"},"message_id":{"type":"string"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1}},"additionalProperties":false}`)
}

func diagnosticCode(value string) string {
	if len(value) > 128 || strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") != "" {
		return ""
	}
	for _, prefix := range []string{"sk-", "ghp_", "gho_", "github_pat_"} {
		if strings.HasPrefix(strings.ToLower(value), prefix) {
			return ""
		}
	}
	return value
}

func (p *permittedTools) diagnosticsAllowed() bool {
	return p.agentToolsAllowed() && p.requestingTaskActive() && (p.privileged() || p.workspaceExecutionAllowed())
}

func (p *permittedTools) callDiagnostics(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var in struct {
		Thread  string `json:"thread_id"`
		Message string `json:"message_id"`
		Offset  int
		Limit   int
	}
	if json.Unmarshal(raw, &in) != nil || in.Offset < 0 || in.Limit < 0 {
		return "", toolInputError("invalid diagnostic query")
	}
	if !p.diagnosticsAllowed() {
		return "", toolInputError("当前会话未启用运行诊断")
	}
	if in.Thread == "" {
		in.Thread = p.trace.Thread
	}
	if !p.inspectionThreadAllowed(in.Thread) {
		return "", toolInputError("诊断来源会话未授权")
	}
	owner := p.privileged()
	logs := p.manager.Logs()
	rows := []map[string]any{}
	for i := len(logs) - 1; i >= 0; i-- {
		item := logs[i]
		if item.ThreadID != in.Thread || !owner && (item.Sender == "" || item.Sender != p.trace.Sender) || in.Message != "" && item.MessageID != in.Message {
			continue
		}
		row := map[string]any{"at": item.Time, "event": diagnosticCode(item.Event), "status": diagnosticCode(item.Status), "message_id": diagnosticCode(item.MessageID), "tool": diagnosticCode(item.Tool), "provider_code": diagnosticCode(item.ToolCode), "http_status": item.ToolHTTPStatus, "stage": diagnosticCode(item.ToolStage)}
		if strings.HasPrefix(item.Event, "web_read_recovery_") {
			row["original_job_id"] = diagnosticCode(item.CallID)
			if item.RelatedMessageID != "" {
				row["recovered_job_id"] = diagnosticCode(item.RelatedMessageID)
			}
			switch item.ToolCode {
			case "web_read_runtime_interrupted":
				row["next_action"] = "check_managed_runtime"
			case "web_read_runtime_not_ready":
				row["next_action"] = "inspect_runtime_readiness"
			case "web_read_runtime_recovered":
				row["next_action"] = "continue_same_source"
			}
		}
		if diagnostic, ok := publicShareFailureActions[item.ToolCode]; ok {
			row["next_action"] = diagnostic.action
			row["detail"] = diagnostic.message
		}
		rows = append(rows, row)
	}
	if in.Offset > len(rows) {
		return "", toolInputError("offset out of range")
	}
	if in.Limit == 0 {
		in.Limit = 60
	}
	end := len(rows)
	if in.Limit < end-in.Offset {
		end = in.Offset + in.Limit
	}
	result := map[string]any{"account": p.trace.Account, "thread_id": in.Thread, "items": rows[in.Offset:end], "next_offset": end, "has_more": end < len(rows), "total": len(rows), "read_only": true, "asr_plugin": localasr.PluginID, "asr_enabled": p.manager.mediaTranscriptionConfigured(ctx)}
	if owner {
		backend, model, profile := "", "", ""
		if store, err := p.manager.packageStore(); err == nil {
			if config, err := store.Configuration(ctx, localasr.PluginID); err == nil {
				_ = json.Unmarshal(config.Values["asr_backend"], &backend)
				_ = json.Unmarshal(config.Values["asr_model"], &model)
				_ = json.Unmarshal(config.Values["local_asr_profile_id"], &profile)
				if backend == "" {
					backend = "remote"
				}
			}
		}
		result["asr_model"], result["asr_backend"], result["asr_local_model"] = diagnosticCode(model), diagnosticCode(backend), diagnosticCode(profile)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !p.diagnosticsAllowed() || !p.inspectionThreadAllowed(in.Thread) || owner && !p.privileged() {
		return "", toolInputError("诊断权限已改变")
	}
	b, e := json.Marshal(result)
	return string(b), e
}
