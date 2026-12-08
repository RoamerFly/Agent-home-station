package admin

import (
	"context"
	"encoding/json"
	"errors"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
)

type publicShareFailure struct {
	code, stage string
	status      int
	message     string
}

func (e *publicShareFailure) Error() string { return e.code }
func (e *publicShareFailure) SafeToolFailure() (string, string) {
	return e.code, e.message
}

var publicShareFailureActions = map[string]struct{ action, message string }{
	"share_public_network_temporary": {"retry_same_source", "网络或站点暂时不可用，保留原分享来源做有限重试。"},
	"share_public_cooldown":          {"respect_provider_cooldown", "站点要求减缓访问，等待平台恢复或按其授权流程处理。"},
	"share_public_access_denied":     {"review_source_access", "站点拒绝公开读取，检查原分享的可见范围或平台授权。"},
	"share_public_source_missing":    {"check_original_source", "公开来源已失效或被移除，请核对原分享。"},
	"share_public_transport_invalid": {"check_source_transport", "网址或连接验证失败，检查第一方来源及其证书。"},
	"share_public_limit_reached":     {"request_smaller_input", "响应超过读取范围，选择可公开访问的更小输入。"},
	"share_public_read_failed":       {"inspect_read_stage", "公开读取失败，请检查当前执行回合的网络或解析证据。"},
	"share_public_authority_changed": {"stop_and_recheck_authority", "原消息或执行权限发生变化，请复查授权范围。"},
	"share_public_request_cancelled": {"stop_cancelled_task", "读取已取消。"},
	"share_public_parser_invalid":    {"reproduce_in_workspace", "解析器返回不符合约定，请取得工具源码副本，复现后修补并测试。"},
	"share_runtime_interrupted":      {"check_managed_runtime", "解析进程退出，尝试恢复已启用的受管工具。"},
	"share_runtime_recovered":        {"continue_same_source", "受管工具已就绪，继续原分享读取。"},
}

func diagnosePublicShareRead(err error) *publicShareFailure {
	f := &publicShareFailure{code: "share_public_read_failed", stage: "read_public_page"}
	var web *mcptools.WebError
	switch {
	case errors.Is(err, context.Canceled):
		f.code = "share_public_request_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		f.code = "share_public_network_temporary"
	case errors.As(err, &web):
		switch web.Stage {
		case "request", "connection_or_headers", "http_status", "response_body", "retry_wait":
			f.stage = web.Stage
		}
		switch web.Code {
		case "http_status":
			if web.Status >= 100 && web.Status <= 599 {
				f.status = web.Status
			}
			switch {
			case web.Status == 412 || web.Status == 429 || web.RetryAfter > 0:
				f.code = "share_public_cooldown"
			case web.Status == 401 || web.Status == 403 || web.Status == 451:
				f.code = "share_public_access_denied"
			case web.Status == 404 || web.Status == 410:
				f.code = "share_public_source_missing"
			case web.Status == 408 || web.Status >= 500 && web.Status <= 599:
				f.code = "share_public_network_temporary"
			default:
				f.code = "share_public_transport_invalid"
			}
		case "network_timeout", "network_closed", "network_unavailable", "dns_failed":
			f.code = "share_public_network_temporary"
		case "request_cancelled":
			f.code = "share_public_request_cancelled"
		case "response_too_large":
			f.code = "share_public_limit_reached"
		case "private_destination", "tls_failed", "invalid_url", "redirect_limit":
			f.code = "share_public_transport_invalid"
		}
	}
	f.message = publicShareFailureActions[f.code].message
	return f
}

func shareDispatchInterrupted(job pluginhost.Job) bool {
	return job.ID == "" || job.Diagnostic != nil && (job.Diagnostic.Stage == pluginhost.JobFailureProcessExit || job.Diagnostic.Stage == pluginhost.JobFailureDispatch)
}

func retryablePublicShareJob(job pluginhost.Job) bool {
	if job.CancelRequested {
		return false
	}
	if job.State == "needs_review" {
		return shareDispatchInterrupted(job) || job.Diagnostic == nil
	}
	if job.State != "failed" {
		return false
	}
	var failure struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(job.Result, &failure) != nil {
		return false
	}
	return failure.Error == "public_read_failed" || failure.Error == "share_public_read_failed" || failure.Error == "share_public_network_temporary"
}

func (p *publicSharePolicy) resetResolutionAttempt(suffix string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Only the read-only resolver is retried. Proof from the old job cannot
	// authorize a media locator or a follow-up request in the new job.
	p.resolutionSnapshotSuffix += suffix
	p.reads, p.bytes = 0, 0
	clear(p.pages)
	clear(p.locators)
	clear(p.allowedReads)
	clear(p.streamPairs)
	clear(p.fetchedReads)
}
