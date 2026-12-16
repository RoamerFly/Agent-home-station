package admin

import (
	"context"
	"encoding/json"
	"strconv"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/pluginruntime"
)

type webReadRecoveryPolicy struct {
	servicePluginPolicy
	baseline pluginhost.Job
}

func (p webReadRecoveryPolicy) Check(ctx context.Context, job pluginhost.Job, capability pluginhost.Capability) error {
	// Keep recovery attached to the original persisted request and configuration.
	// A settings change should require the caller to make an informed new request.
	if job.PackageDigest != p.baseline.PackageDigest || job.ConfigRevision != p.baseline.ConfigRevision {
		return &mcptools.WebError{Code: "web_recovery_configuration_changed", Stage: "authorization"}
	}
	if err := p.servicePluginPolicy.Check(ctx, p.baseline, pluginhost.Capability{}); err != nil {
		return err
	}
	return p.servicePluginPolicy.Check(ctx, job, capability)
}

func (p webReadRecoveryPolicy) Service(ctx context.Context, job pluginhost.Job, capability pluginhost.Capability, method string, raw json.RawMessage) (json.RawMessage, error) {
	if err := p.Check(ctx, job, capability); err != nil {
		return nil, err
	}
	return p.servicePluginPolicy.Service(ctx, job, capability, method, raw)
}

func (p *permittedTools) invokeRecoverableWebRead(ctx context.Context, store *pluginhost.Store, h *pluginruntime.Controller, installed pluginhost.InstalledPackage, request pluginruntime.CallRequest, policy servicePluginPolicy) (pluginruntime.CallResult, error) {
	out, err := h.Invoke(ctx, request, policy)
	baseline := out.Job
	if p.privateSurfOrigin != nil || p.trace.Surf || ctx.Err() != nil ||
		baseline.State != "needs_review" || baseline.CancelRequested || baseline.Diagnostic == nil ||
		baseline.Diagnostic.Stage != pluginhost.JobFailureProcessExit {
		return out, err
	}
	current, readErr := store.Installed(ctx, request.Plugin)
	if readErr != nil || current.Revision != installed.Revision || current.Digest != baseline.PackageDigest {
		return out, &mcptools.WebError{Code: "web_recovery_configuration_changed", Stage: "authorization"}
	}
	config, readErr := store.Configuration(ctx, request.Plugin)
	if readErr != nil || strconv.Itoa(config.Revision) != baseline.ConfigRevision {
		return out, &mcptools.WebError{Code: "web_recovery_configuration_changed", Stage: "authorization"}
	}
	if checkErr := policy.Check(ctx, baseline, pluginhost.Capability{}); checkErr != nil {
		return out, checkErr
	}
	record := bot.Record{Category: "tool", ThreadID: p.trace.Thread, MessageID: p.trace.TraceID, Sender: p.trace.Sender, Tool: request.Capability, ToolStage: "plugin_start", Origin: "model", CallID: baseline.ID}
	if h.Status(request.Plugin).State == "failed" {
		record.Event, record.Status, record.ToolCode = "web_read_recovery_started", "running", "web_read_runtime_interrupted"
		p.manager.record(record)
		if startErr := h.EnsureStarted(ctx, request.Plugin, installed.Revision); startErr != nil {
			record.Event, record.Status, record.ToolCode = "web_read_recovery_failed", "failed", "web_read_runtime_not_ready"
			p.manager.record(record)
			return out, startErr
		}
	}
	// The host owns this recovery key. Repeated callers converge on the same
	// child job even after a workstation restart.
	request.Context.RequestKey = "recover-public-read-" + baseline.ID
	policy.observed = map[string]bool{}
	verified := webReadRecoveryPolicy{servicePluginPolicy: policy, baseline: baseline}
	recovered, recoverErr := h.Invoke(ctx, request, verified)
	if recoverErr == nil && recovered.Job.State == "completed" && !recovered.Reused {
		record.Event, record.Status, record.ToolCode = "web_read_recovery_completed", "succeeded", "web_read_runtime_recovered"
		record.RelatedMessageID = recovered.Job.ID
		p.manager.record(record)
	}
	if recovered.Job.ID == "" {
		return out, recoverErr
	}
	return recovered, recoverErr
}
