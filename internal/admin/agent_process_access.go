package admin

import (
	"context"
	"encoding/json"
	"errors"

	"wechat-bot/internal/agenthost"
)

var errProcessUnavailable = errors.New("当前授权范围内找不到此后台进程")

// Keep the request-key namespace stable. Changing mounts must invalidate a
// receipt, never cause the same request to run a second time. GPU is a start
// argument (checked by Jobs), not a permission to read an existing receipt.
func (policy *projectPluginPolicy) processAdmission(cfg agenthost.Config, scope string, global bool) string {
	b, _ := json.Marshal([]any{
		"workspace-process-v1", scope, global, policy.tool.Name, cfg.Mode,
		cfg.Roots, cfg.Isolation.ReadOnly, cfg.Windows,
		policy.p.manager.agent.config().Revision,
		policy.installed.Digest, policy.installed.Revision, policy.installed.Permissions,
		policy.configRevision, policy.invocation.EvidenceEpoch,
	})
	return namedSpeechSHA(b)
}

// Reconstruct the current installation and effective mounts on completion
// and on retained page reads. A task id or past binding alone grants nothing.
func (p *permittedTools) matchesProcess(ctx context.Context, job agenthost.Process, global bool, fishID string) bool {
	if job.Admission == "" || ctx.Err() != nil {
		return false
	}
	scope := p.processScope()
	if fishID != "" {
		if _, current, err := p.boundFishHome(); err != nil || current != fishID {
			return false
		}
		scope = agentID(p.trace.Account, p.trace.Thread, p.trace.Sender, "fish_home", fishID)
	}
	if scope != job.Scope {
		return false
	}
	raw, _ := json.Marshal(map[string]any{"global": global, "fish_home": fishID != "", "action": "status", "id": job.ID})
	cfg, err := p.scopedHostConfig(raw)
	if err != nil || cfg.Isolation == nil || cfg.Mode != "full" {
		return false
	}
	tool := "server_process"
	if cfg.Windows != nil {
		tool = "server_windows_process"
	}
	policy, err := p.newProjectPluginPolicy(ctx, tool, raw)
	return err == nil && policy.processAdmission(cfg, scope, global) == job.Admission && ctx.Err() == nil
}

func processNotice(job agenthost.Process, global, fish bool) string {
	data, _ := json.Marshal(map[string]any{
		"id": job.ID, "state": job.State, "exit_code": job.ExitCode, "global": global, "fish_home": fish,
		"instruction": "按原授权范围使用进程 status 查询当前结果，不重放命令。",
	})
	return string(data)
}

// The general task endpoints can identify a watcher, but cannot return
// its underlying command, original request or output.
func (p *permittedTools) canAccessProcessTask(task agentTask) bool {
	if task.Account != p.trace.Account || task.Sender != p.trace.Sender || task.Thread != p.trace.Thread ||
		task.ID != agentID(task.Account, task.Thread, "process", task.ProcessID) || task.OwnerRequested && !p.privileged() ||
		!p.workspaceExecutionAllowed() || p.manager.agent.config().Host.Mode != "full" {
		return false
	}
	if task.ProcessGlobal && (!p.privileged() || !p.manager.agent.config().CrossConversation) {
		return false
	}
	if task.FishHomeID != "" {
		_, current, err := p.boundFishHome()
		return err == nil && current == task.FishHomeID
	}
	return true
}

// Called only after committing cancellation. Stopping a known watcher
// requires no output, including when its original grants are already gone.
func (m *Manager) stopProcessTask(task agentTask) {
	if task.ProcessID == "" || task.ID != agentID(task.Account, task.Thread, "process", task.ProcessID) ||
		task.Account != m.native.Account() || task.State != "cancelled" {
		return
	}
	scope := agentID(task.Account, task.Thread, task.Sender, "conversation")
	if task.FishHomeID != "" {
		scope = agentID(task.Account, task.Thread, task.Sender, "fish_home", task.FishHomeID)
	} else if task.OwnerRequested {
		scope = agentID(task.Account, task.Thread, task.Sender)
	}
	_, _ = m.processes.Status(scope, task.ProcessID, true)
}

// A retained page may contain a single status or a list. Validate every
// original ID against the same live grant, including after a host restart.
func (p *permittedTools) processPageAccess(ctx context.Context, stored retainedToolOutput) (string, error) {
	denied := toolInputError("进程结果授权已变化，请按当前范围查询")
	if !p.workspaceExecutionAllowed() || !p.enabled(stored.Tool) || !p.requestingTaskActive() ||
		(stored.Tool == "server_windows_process") != (p.manager.agent.config().Host.Windows != nil) {
		return "", denied
	}
	type ref struct{ ID, Scope string }
	var refs []ref
	if json.Unmarshal([]byte(stored.Result), &refs) != nil {
		var item ref
		if json.Unmarshal([]byte(stored.Result), &item) != nil {
			return "", denied
		}
		refs = []ref{item}
	}
	if len(refs) == 0 {
		return "", denied
	}
	var access string
	mode := "conversation:"
	for i, ref := range refs {
		if ref.ID == "" || ref.Scope == "" || ref.Scope != refs[0].Scope {
			return "", denied
		}
		job, err := p.manager.processes.Status(ref.Scope, ref.ID, false)
		if err != nil || job.Admission == "" {
			return "", denied
		}
		if i == 0 {
			fishID := ""
			if ref.Scope != p.processScope() {
				_, fishID, err = p.boundFishHome()
				if err != nil {
					return "", denied
				}
			}
			if fishID != "" {
				mode = "fish:"
			}
			if !p.matchesProcess(ctx, job, false, fishID) {
				if fishID != "" || !p.matchesProcess(ctx, job, true, "") {
					return "", denied
				}
				mode = "global:"
			}
			access = job.Admission
		}
		if job.Admission != access {
			return "", denied
		}
	}
	return mode + agentID("process-page-v1", access, stored.Tool, stored.Result), nil
}
