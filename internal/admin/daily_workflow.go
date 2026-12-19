package admin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/dailyrate"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/workspacefs"
)

const usdWorkflow = "usd-cny-v1"

// Each version has a fixed implementation. The common runner owns identity,
// delivery and receipt reconciliation. Handlers only produce a report.
type dailyHandler struct {
	zone string
	run  func(*permittedTools, context.Context, agentTask) (string, error)
}

func dailyHandlerFor(name string) dailyHandler {
	switch name {
	case usdWorkflow:
		return dailyHandler{zone: "Asia/Shanghai", run: (*permittedTools).dailyUSD}
	default:
		return dailyHandler{}
	}
}

func dailyBindingKey(t agentTask) string {
	r := t.Reminder
	if r.Workflow == "" {
		return ""
	}
	return agentID(t.Account, t.Thread, t.Sender, t.ID, r.Workflow, r.Kind, r.Daily.Time, r.Daily.Timezone, r.Target, r.ResultGroup, t.RequestedText)
}

// Bindings live on the schedule, never in model-supplied parameters. The
// immutable occurrence, current schedule and current grants must still agree.
func (p *permittedTools) boundWorkflow(ctx context.Context) (agentTask, bool) {
	in, m := p.trace, p.manager
	t, ok := m.agent.lookupTask(in.TaskID, in.Account, in.Thread)
	if ctx.Err() != nil || !ok || !t.OwnerRequested || !t.ReminderDue || t.State != "running" || t.Sender != in.Sender ||
		t.DailyOccurrence == nil || t.DailyOccurrence.ID != t.ID || t.ParentID != t.DailyOccurrence.ScheduleID ||
		t.DailyOccurrence.Workflow != in.ScheduledWorkflow || t.DailyOccurrence.BindingKey == "" ||
		time.Now().Before(t.DailyOccurrence.ScheduledAt) || !m.agent.config().TasksEnabled || !m.Config().Companion.Enabled ||
		!p.privileged() || !m.dailyOccurrenceAllowed(t, time.Now()) || m.validateTaskSource(t) != nil {
		return agentTask{}, false
	}
	parent, ok := m.agent.lookupTask(t.ParentID, t.Account, t.Thread)
	if !ok || parent.Reminder == nil || parent.Reminder.Kind != "execute" || parent.Reminder.Daily == nil ||
		parent.Reminder.Daily.Timezone != dailyHandlerFor(in.ScheduledWorkflow).zone || dailyBindingKey(parent) != t.DailyOccurrence.BindingKey ||
		parent.RequestedText != t.RequestedText || m.validateTaskSource(parent) != nil {
		return agentTask{}, false
	}
	target := t.Thread
	if group := parent.Reminder.ResultGroup; group != "" {
		if !p.crossAllowed(t.Thread, group) {
			return agentTask{}, false
		}
		target = group
	}
	if taskDeliveryThread(t) != target || !(wechatTextHost{p: p}).Allowed(target) || !p.agentToolEnabled(projectPublicInputName) {
		return agentTask{}, false
	}
	return t, true
}

func (p *permittedTools) workflowRecord(status, reason string) {
	p.manager.record(bot.Record{Event: "daily_workflow", Category: "decision", ThreadID: p.trace.Thread, Sender: p.trace.Sender, MessageID: p.trace.TraceID, Status: status, Reason: reason, Origin: "reminder"})
}

// RunScheduledWorkflow is called by the existing per-turn engine fork. It
// never asks a model to choose tools, targets, retries or replacement URLs.
func (p *permittedTools) RunScheduledWorkflow(ctx context.Context, in companion.Input) string {
	p.SetTrace(in)
	handler := dailyHandlerFor(in.ScheduledWorkflow)
	t, ok := p.boundWorkflow(ctx)
	if handler.run == nil || !ok {
		return "daily_workflow_unavailable"
	}
	p.manager.agent.mu.Lock()
	_, submitted := p.manager.agent.data.Operations[t.dailyTextKey()]
	p.manager.agent.mu.Unlock()
	if submitted {
		return "daily_workflow_reconcile"
	}
	text, err := handler.run(p, ctx, t)
	if err != nil {
		if ctx.Err() != nil {
			return "scheduled_workflow_cancelled"
		}
		return "daily_workflow_authorization_or_storage_failed"
	}
	if _, ok := p.boundWorkflow(ctx); !ok {
		return "daily_workflow_binding_changed"
	}
	args, _ := json.Marshal(map[string]string{"thread_id": taskDeliveryThread(t), "text": text, "request_key": t.dailyTextKey()})
	if _, err := p.Call(ctx, "wechat_send_text", args); err != nil {
		return "daily_workflow_check_original_submission"
	}
	// finishAgentTask reconciles the original operation. A queued operation is
	// never treated as a receipt here, even if the tool returned success.
	p.workflowRecord("submitted", "daily_workflow_check_receipt")
	return "daily_workflow_check_receipt"
}

// Only stable, local explanations may reach the task card and activity log.
// A ledger entry always takes precedence over this fallback.
func workflowFailure(reason string) (string, string) {
	switch reason {
	case "scheduled_workflow_unavailable":
		return reason, "后台执行器未接入固定流程，未开始查询，请检查微信工作台版本"
	case "scheduled_workflow_scope_denied", "text_reply_permission_denied", "character_disabled", "unsupported_mode":
		return "scheduled_workflow_scope_denied", "任务运行条件或文字回复权限不满足，未启动固定流程"
	case "scheduled_workflow_thread_denied":
		return reason, "未能验证任务会话的访问权限，未启动固定流程"
	case "scheduled_workflow_cancelled", "yielded_to_message":
		return "scheduled_workflow_cancelled", "本次执行被中断，未取得发送记录"
	case "scheduled_workflow_start_failed":
		return reason, "无法保存后台执行状态，未启动固定流程"
	case "daily_workflow_unavailable":
		return reason, "固定流程、任务绑定或工具授权校验未通过，未开始查询"
	case "daily_workflow_binding_changed":
		return reason, "投递前计划、来源或授权已改变，已停止投递"
	case "daily_workflow_authorization_or_storage_failed":
		return reason, "查询期间未能验证来源、权限或保存汇率记录，已停止投递"
	case "daily_workflow_check_original_submission":
		return reason, "发送提交未得到确认，请核对原发送记录，避免重复发送"
	default:
		return "daily_workflow_no_submission", "固定流程未取得投递记录，请核查执行日志和微信回执"
	}
}

var errSnapshot = errors.New("invalid daily public snapshot")

// Only read the single file just created by the permission-checked public input
// tool. Do not follow user-supplied paths or scan the conversation directory.
func (p *permittedTools) readRateBody(ctx context.Context, src dailyrate.Source) (string, time.Time, error) {
	args, _ := json.Marshal(map[string]string{"url": string(src)})
	raw, err := p.Call(ctx, projectPublicInputName, args)
	if err != nil {
		return "", time.Time{}, err
	}
	var receipt publicInputReceipt
	dir := filepath.Join(p.executionContext().Conversation, "scratch", "public-input")
	if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.URL != string(src) || filepath.Dir(receipt.Path) != dir || receipt.FetchedAt.IsZero() {
		return "", time.Time{}, errSnapshot
	}
	root, err := workspacefs.OpenPath(dir)
	if err != nil {
		return "", time.Time{}, err
	}
	defer root.Close()
	f, err := workspacefs.OpenRegular(root, filepath.Base(receipt.Path))
	if err != nil {
		return "", time.Time{}, err
	}
	defer f.Close()
	var saved struct {
		publicInputReceipt
		Body string
	}
	data, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.URL != receipt.URL || !saved.FetchedAt.Equal(receipt.FetchedAt) ||
		len(saved.Body) != receipt.Bytes || saved.SHA256 != receipt.SHA256 || fmt.Sprintf("%x", sha256.Sum256([]byte(saved.Body))) != receipt.SHA256 {
		return "", time.Time{}, errSnapshot
	}
	return saved.Body, receipt.FetchedAt, nil
}

// Keep two dates per schedule and source. Missing days are never
// filled with a near match. History is not loaded from writable project files.
func (m *Manager) rateHistory(t agentTask, q dailyrate.Quote) (dailyrate.Quote, error) {
	name := agentID(t.Account, t.Thread, t.ParentID, t.DailyOccurrence.Workflow, string(q.Source))
	path := filepath.Join(m.agent.dir, "usd-"+name+".json")
	var prev dailyrate.Quote
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return prev, err
	}
	// Re-running a date before delivery must retain the previous day's baseline.
	var pair struct{ Current, Previous dailyrate.Quote }
	if json.Unmarshal(data, &pair) == nil {
		prev = pair.Current
		if prev.Published.In(q.Published.Location()).Format(time.DateOnly) == q.Published.Format(time.DateOnly) {
			prev = pair.Previous
		}
	}
	pair.Current, pair.Previous = q, prev
	encoded, err := json.Marshal(pair)
	if err != nil {
		return prev, err
	}
	return prev, writePrivate(path, encoded)
}

func (p *permittedTools) rateFeed(ctx context.Context, source dailyrate.Source) (dailyrate.Quote, dailyrate.Quote, error) {
	if _, ok := p.boundWorkflow(ctx); !ok {
		return dailyrate.Quote{}, dailyrate.Quote{}, errSnapshot
	}
	body, when, err := p.readRateBody(ctx, source)
	if err != nil {
		return dailyrate.Quote{}, dailyrate.Quote{}, err
	}
	if source == dailyrate.MidHistory {
		return dailyrate.History(body, when)
	}
	q, err := dailyrate.Parse(source, body, when)
	return q, dailyrate.Quote{}, err
}

// Transport retries count towards this source's budget. Never route around
// a policy rejection, rate limit or certificate error.
func rateFailure(err error) (recoverable, alternate bool) {
	if errors.Is(err, dailyrate.ErrDate) {
		return true, false
	}
	if errors.Is(err, dailyrate.ErrFormat) {
		return true, true
	}
	var web *mcptools.WebError
	if errors.As(err, &web) {
		if web.Status == 429 || web.RetryAfter > 0 {
			return true, false
		}
		if web.Status == 404 || web.Status == 410 {
			return true, true
		}
		transient := web.Code == "network_timeout" || web.Code == "network_closed" || web.Code == "network_unavailable" || web.Status >= 500
		if transient {
			return true, web.Attempts < 2
		}
		return web.Code == "dns_failed", false
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() || errors.Is(err, io.ErrUnexpectedEOF) {
		return true, true
	}
	return false, false
}

func (p *permittedTools) dailyUSD(ctx context.Context, t agentTask) (string, error) {
	p.workflowRecord("running", "daily_usd_started")
	current, previous := map[dailyrate.Source]dailyrate.Quote{}, map[dailyrate.Source]dailyrate.Quote{}
	var issues []string
	for _, src := range []dailyrate.Source{dailyrate.Mid, dailyrate.Bank} {
		key, label, backup := "daily_usd_mid", "中间价", dailyrate.MidHistory
		if src == dailyrate.Bank {
			key, label, backup = "daily_usd_bank", "中行现汇买入价", dailyrate.BankIndex
		}
		q, prior, err := p.rateFeed(ctx, src)
		fallback := false
		if err != nil {
			if _, retry := rateFailure(err); retry && ctx.Err() == nil {
				fallback = true
				p.workflowRecord("retrying", key+"_alternate")
				q, prior, err = p.rateFeed(ctx, backup)
			}
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			if partial, _ := rateFailure(err); !partial {
				return "", err
			}
			reason, detail := "_source_unavailable", "来源暂不可用"
			if errors.Is(err, dailyrate.ErrDate) {
				reason, detail = "_not_current", "发布日期不符"
			}
			if errors.Is(err, dailyrate.ErrFormat) {
				reason, detail = "_unavailable", "页面格式不符"
			}
			p.workflowRecord("unavailable", key+reason)
			issues = append(issues, label+detail)
			continue
		}
		if _, ok := p.boundWorkflow(ctx); !ok {
			return "", errSnapshot
		}
		cached, err := p.manager.rateHistory(t, q)
		if err != nil {
			return "", err
		}
		if !fallback || src == dailyrate.Bank {
			prior = cached
		}
		if src == dailyrate.Mid && !fallback && !dailyrate.Comparable(q, prior) {
			p.workflowRecord("running", "daily_usd_history")
			series, base, herr := p.rateFeed(ctx, dailyrate.MidHistory)
			if herr != nil {
				if partial, _ := rateFailure(herr); !partial {
					return "", herr
				}
			} else {
				q, prior = dailyrate.Corroborate(q, series, base)
			}
		}
		if !dailyrate.Comparable(q, prior) {
			issues = append(issues, label+"无可核实历史基准")
			p.workflowRecord("unavailable", key+"_no_basis")
		}
		current[src], previous[src] = q, prior
		p.workflowRecord("succeeded", key+"_verified")
	}
	if len(issues) > 0 {
		latest, ok := p.boundWorkflow(ctx)
		if !ok {
			return "", errSnapshot
		}
		latest.WorkflowDiagnostic = strings.Join(issues, "，")
		if saved, err := p.manager.agent.updateSnapshot(latest); err != nil || !saved {
			return "", errSnapshot
		}
	}
	return dailyrate.Report(t.DailyOccurrence.ScheduledAt, current, previous), nil
}
