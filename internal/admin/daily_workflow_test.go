package admin

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/dailyrate"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/mcptools"
)

func TestDailyWorkflowEditor(t *testing.T) {
	f, _, n, parent := dailyReportFixture(t)
	endpoint := "/api/agent/tasks/" + parent.ID
	change := func(workflow string, version time.Time) int {
		status, _, _ := f.request("POST", endpoint, map[string]any{"action": "update", "workflow": workflow, "expected_updated": version}, true, true)
		return status
	}
	f.login()
	if change("other", parent.Updated) != 409 || change(usdWorkflow, parent.Updated) != 200 {
		t.Fatal("editor binding")
	}
	after, _ := f.manager.agent.lookupTask(parent.ID, parent.Account, parent.Thread)
	if after.Reminder.Workflow != usdWorkflow || !after.Next.Equal(parent.Next) || change("", parent.Updated) != 409 {
		t.Fatal("stale update or changed schedule")
	}
	const text = "每天北京时间09:20播报汇率"
	payload := map[string]any{"action": "update", "text": text}
	if status, _, _ := f.request("POST", endpoint, payload, true, true); status != 409 {
		t.Fatal("missing revision accepted")
	}
	payload["expected_updated"] = after.Updated
	payload["daily"] = map[string]string{"time": "09:20", "timezone": "Asia/Shanghai"}
	if status, _, _ := f.request("POST", endpoint, payload, true, true); status != 200 {
		t.Fatal("local editor", status)
	}
	state, err := newAgentControl(f.manager.agent.dir)
	if err != nil {
		t.Fatal(err)
	}
	persisted, _ := state.lookupTask(parent.ID, parent.Account, parent.Thread)
	if persisted.RequestedText != text || persisted.Reminder.Text != "提醒你："+text || persisted.Reminder.Daily.Time != "09:20" || persisted.Reminder.Target != parent.Reminder.Target || change("", after.Updated) != 409 {
		t.Fatal("edit lost or stale overwrite")
	}
	if persisted.Reminder.Workflow != usdWorkflow || change("", persisted.Updated) != 200 || len(n.requests) != 0 {
		t.Fatal("binding did not persist or roll back")
	}
}

func storeTestRate(m *Manager, t agentTask, q dailyrate.Quote) (dailyrate.Quote, error) {
	cache, path, err := m.rateCache(t, q.Source)
	if err != nil {
		return dailyrate.Quote{}, err
	}
	prior := cache.basis(q)
	return prior, cache.save(path, q, prior)
}

func TestDailyWorkflowHistory(t *testing.T) {
	f, _, _, parent := dailyReportFixture(t)
	task := agentTask{Account: parent.Account, Thread: parent.Thread, ParentID: parent.ID, DailyOccurrence: &dailyReminderOccurrence{Workflow: usdWorkflow}}
	q := dailyrate.Quote{Source: dailyrate.Bank, Published: time.Date(2026, 12, 15, 1, 20, 0, 0, time.UTC), Points: 70000}
	if prev, err := storeTestRate(f.manager, task, q); err != nil || prev.Points != 0 {
		t.Fatal(prev, err)
	}
	q.Points = 69999
	q.Published = q.Published.AddDate(0, 0, 1)
	for range 2 {
		if prev, err := storeTestRate(f.manager, task, q); err != nil || prev.Points != 70000 {
			t.Fatal(prev, err)
		}
	}
	task.ParentID = "different"
	if prev, err := storeTestRate(f.manager, task, q); err != nil || prev.Points != 0 {
		t.Fatal(prev, err)
	}
}

func dailyWorkflowFixture(t *testing.T, sameGroup bool) (*Manager, *permittedTools, *friendReminderNative, agentTask, companion.Input) {
	t.Helper()
	return dailyHandlerFixture(t, sameGroup, usdWorkflow, nil)
}
func dailyHandlerFixture(t *testing.T, sameGroup bool, name string, template *string) (*Manager, *permittedTools, *friendReminderNative, agentTask, companion.Input) {
	t.Helper()
	f, p, n, initial := dailyReportFixture(t)
	m := f.manager
	installProjectPluginFixture(t, p)
	installPublicWebFixture(t, f)
	m.mcp.Enabled, m.mcp.WebFetchEnabled = true, true
	if sameGroup {
		clear := ""
		var err error
		initial, err = m.editReminder(t.Context(), initial, reminderEdit{DeliveryGroup: &clear})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.editReminder(t.Context(), initial, reminderEdit{workflow: &name}); err == nil {
		t.Fatal("missing version accepted")
	}
	saved, err := m.editReminder(t.Context(), initial, reminderEdit{workflow: &name, template: template, ExpectedUpdated: &initial.Updated})
	if err != nil || saved.ID != initial.ID || !saved.Next.Equal(initial.Next) || saved.Reminder.ResultGroup != initial.Reminder.ResultGroup {
		t.Fatal("bind", err)
	}
	now := time.Now()
	saved.Next = now
	saved.Reminder.Due = now
	if _, err := m.agent.transitionSnapshot(saved, false); err != nil {
		t.Fatal(err)
	}
	m.processDueReminders(t.Context(), now, false)
	in, err := m.claimAgentTask(time.Now(), func(string) bool { return false })
	if err != nil || in == nil || in.ScheduledWorkflow != name || !in.SilentExecution {
		t.Fatal("claim", err, in)
	}
	parent, _ := m.agent.lookupTask(saved.ID, saved.Account, saved.Thread)
	target := "family@chatroom"
	if sameGroup {
		target = parent.Thread
	}
	n.status = linuxnative.ToolStatus{ID: "synthetic", ThreadID: target, State: "queued"}
	return m, p, n, parent, *in
}

func TestDailyWorkflowEndToEnd(t *testing.T) {
	for _, mode := range []string{"pass", "bank_history", "same_group", "receipt_unknown", "repair", "missing", "bank_backup", "both_failed", "hot_cache", "revoke", "cancel", "not_current", "timeout", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			m, p, n, parent, in := dailyWorkflowFixture(t, mode == "same_group")
			calls := map[string]int{}
			occurrence, _ := m.agent.lookupTask(in.TaskID, in.Account, in.Thread)
			if mode == "hot_cache" {
				child := occurrence
				if _, err := storeTestRate(m, child, dailyrate.Quote{Source: dailyrate.Bank, Published: time.Now().AddDate(0, 0, -1), Points: 69900}); err != nil {
					t.Fatal(err)
				}
				if _, err := storeTestRate(m, child, dailyrate.Quote{Source: dailyrate.Mid, Published: dailyrate.PreviousDay(dailyrate.Mid, time.Now()), Points: 69990}); err != nil {
					t.Fatal(err)
				}
			}
			p.webPageReader = func(ctx context.Context, u string, _ int64, _ time.Duration) ([]byte, string, string, error) {
				calls[u]++
				now := time.Now().In(time.FixedZone("CN", 28800))
				switch u {
				case string(dailyrate.Mid):
					switch mode {
					case "repair":
						if calls[u] == 1 {
							return []byte("broken"), "text/html", u, nil
						}
					case "missing", "both_failed":
						return nil, "", "", &mcptools.WebError{Status: 404, Code: "http_status"}
					case "timeout":
						if calls[u] == 1 {
							return nil, "", "", &mcptools.WebError{Code: "network_timeout"}
						}
					case "not_current":
						now = now.AddDate(0, 0, -1)
					case "revoke":
						m.mcp.WebFetchEnabled = false
					case "cancel":
						parent.State = "cancelled"
						if err := m.agent.task(parent); err != nil {
							t.Fatal(err)
						}
					}
					return []byte(fmt.Sprintf(`{"head":{"rep_code":"200"},"data":{"lastDate":"%s"},"records":[{"vrtEName":"USD/CNY","vrtName":"美元/人民币","price":"7.0000","isShowBp":true,"bpDouble":10}]}`, now.Format("2006-01-02 15:04"))), "application/json", u, nil
				case string(dailyrate.MidHistory):
					if mode == "both_failed" {
						return nil, "", "", &mcptools.WebError{Status: 404, Code: "http_status"}
					}
					day := now.Format(time.DateOnly)
					return []byte(fmt.Sprintf(`{"head":{"rep_code":"200"},"data":{"pageNum":1,"endDate":"%s","currency":"USD/CNY","searchlist":["USD/CNY"]},"records":[{"date":"%s","values":["7.0000"]},{"date":"%s","values":["6.9990"]}]}`, day, day, now.AddDate(0, 0, -5).Format(time.DateOnly))), "application/json", u, nil
				case string(dailyrate.Bank), string(dailyrate.BankIndex), string(dailyrate.BankPage(1)):
					if mode == "bank_backup" && u == string(dailyrate.Bank) {
						return nil, "", "", &mcptools.WebError{Status: 410, Code: "http_status"}
					}
					extra := ""
					if mode == "bank_history" || mode == "hot_cache" {
						page := 0
						if u == string(dailyrate.BankPage(1)) {
							page = 1
							// Freeze the historical row at the cutoff, independent of test duration.
							now = occurrence.DailyOccurrence.ScheduledAt.In(now.Location()).AddDate(0, 0, -1)
						}
						extra = fmt.Sprintf(`createPageHTML(2, %d, "index", "html");`, page)
					}
					return []byte(extra + fmt.Sprintf(`<table id="priceTable"><tr><th>货币名称</th><th>现汇买入价</th><th>现钞买入价</th><th>现汇卖出价</th><th>现钞卖出价</th><th>中行折算价</th><th>发布日期</th><th>发布时间</th></tr><tr><td>美元</td><td>699.01</td><td>1</td><td>2</td><td>3</td><td>4</td><td>%s</td><td>%s</td></tr></table>`, now.Format("2006/01/02 15:04:05"), now.Format("15:04:05"))), "text/html", u, nil
				default:
					t.Fatal("unexpected URL")
					return nil, "", "", nil
				}
			}
			if mode == "rollback" {
				empty := ""
				restored, err := m.editReminder(t.Context(), parent, reminderEdit{workflow: &empty, ExpectedUpdated: &parent.Updated})
				if err != nil || restored.ID != parent.ID || restored.Reminder.Workflow != "" || restored.RequestedText != parent.RequestedText {
					t.Fatal("rollback", err)
				}
			}
			// Deliberately omit the model. Exercise the actual engine fork and real
			// dispatch, file, scoped submission and receipt paths against synthetic I/O.
			engine := &companion.Engine{Config: m.Config().Companion, Tools: p.ForkTools()}
			result, err := engine.Respond(t.Context(), in)
			if err != nil || result.Action != "silent" {
				t.Fatal(err, result.Action, result.Reason)
			}
			if err := m.finishAgentTask(in, result.Reason); err != nil {
				t.Fatal(err)
			}
			child, _ := m.agent.lookupTask(in.TaskID, in.Account, in.Thread)
			if mode == "cancel" || mode == "revoke" || mode == "rollback" {
				if len(n.requests) != 0 || calls[string(dailyrate.Bank)] != 0 || child.State != "needs_review" {
					t.Fatal(calls, len(n.requests), child.State, result.Reason)
				}
				return
			}
			history, bankBackup := 1, 0
			if mode == "hot_cache" {
				history = 0
			}
			if mode == "bank_backup" {
				bankBackup = 1
			}
			if calls[string(dailyrate.MidHistory)] != history || calls[string(dailyrate.BankIndex)] != bankBackup || calls[string(dailyrate.Mid)] != 1 || calls[string(dailyrate.Bank)] != 1 || len(n.requests) != 1 || child.State != "waiting" {
				t.Fatal("submit", calls, len(n.requests), child.State, result.Reason)
			}
			msg := n.requests[0]
			archive, readErr := readUSD(m.usdPath(in.Account, msg.ThreadID, parent.ID))
			if readErr != nil || len(archive.Days) != 1 || archive.Days[0].Bank == nil || (archive.Days[0].Mid == nil) != (mode == "both_failed") {
				t.Fatal("archive", archive, readErr)
			}
			if mode == "bank_history" {
				cache, _, err := m.rateCache(child, dailyrate.Bank)
				if err != nil || calls[string(dailyrate.BankPage(1))] != 1 || !strings.Contains(msg.Text, "持平") || cache.Previous.Points != 69901 {
					t.Fatal(err, calls, msg.Text, cache)
				}
			}
			if mode == "hot_cache" && (len(calls) != 2 || !strings.Contains(msg.Text, "高0.0001元，美元升值")) {
				t.Fatal(calls, msg.Text)
			}
			if strings.Contains(msg.Text, "高0.0010元，美元升值") != (mode != "both_failed") || (child.WorkflowDiagnostic == "") != (mode == "bank_history" || mode == "hot_cache") {
				t.Fatal(mode, msg.Text, child.WorkflowDiagnostic)
			}
			if msg.ThreadID != n.status.ThreadID || !strings.Contains(msg.Text, "6.9901") || strings.Contains(msg.Text, "7.0000") != (mode != "both_failed") {
				t.Fatal(msg.Text)
			}
			restored, err := newAgentControl(m.agent.dir)
			if err != nil {
				t.Fatal(err)
			}
			m.agent = restored
			if mode == "receipt_unknown" {
				if handled, err := m.reconcileDailyText(child, child.DailyOccurrence.ExpiresAt); !handled || err != nil {
					t.Fatal(handled, err)
				}
				child, _ = m.agent.lookupTask(in.TaskID, in.Account, in.Thread)
				if child.State != "needs_review" || len(n.requests) != 1 || !strings.Contains(child.LastResult, "未取得微信接受回执") {
					t.Fatal(child.State, child.LastResult, len(n.requests))
				}
				for _, x := range m.Logs() {
					if x.Event == "daily_workflow_failed" && x.Reason == "daily_reminder_receipt_unconfirmed" && x.Content == child.LastResult {
						return
					}
				}
				t.Fatal("missing receipt diagnostic")
			}
			n.status.State, n.status.ServerID = "accepted", "12345"
			if next, err := m.claimAgentTask(child.Next, func(string) bool { return false }); err != nil || next != nil {
				t.Fatal(err, next)
			}
			child, _ = m.agent.lookupTask(in.TaskID, in.Account, in.Thread)
			if mode == "same_group" {
				p.SetTrace(reminderInput(parent))
				info, err := p.callReminder(t.Context(), []byte(`{"action":"list"}`))
				if err != nil || !strings.Contains(info, "中行现汇买入价无可核实历史基准") || strings.Contains(info, "priceTable") {
					t.Fatal("safe diagnostic missing", err)
				}
			}
			if child.State != "completed" || len(n.requests) != 1 {
				t.Fatal("receipt", child.State, len(n.requests))
			}
		})
	}
}

func TestScheduledFailureVisibleAndNoRetry(t *testing.T) {
	m, _, n, parent, in := dailyWorkflowFixture(t, true)
	if err := m.finishAgentTask(in, "scheduled_workflow_unavailable"); err != nil {
		t.Fatal(err)
	}
	child, _ := m.agent.lookupTask(in.TaskID, in.Account, in.Thread)
	schedule, _ := m.agent.lookupTask(parent.ID, in.Account, in.Thread)
	if child.State != "needs_review" || !strings.Contains(child.LastResult, "未开始查询") || !child.Next.IsZero() || schedule.State != "waiting" || !schedule.Next.Equal(parent.Next) || len(n.requests) != 0 {
		t.Fatal(child.State, child.LastResult, schedule.State, schedule.Next)
	}
	for _, x := range m.Logs() {
		if x.Event == "daily_workflow_failed" && x.MessageID == in.TraceID && x.Reason == "scheduled_workflow_unavailable" && x.Status == "needs_review" && x.Content == child.LastResult {
			return
		}
	}
	t.Fatal("missing workflow diagnostic")
}

func TestDailyWorkflowCannotBeReplacedByCopyEdit(t *testing.T) {
	f, p, _, parent := dailyReportFixture(t)
	name := usdWorkflow
	saved, err := f.manager.editReminder(t.Context(), parent, reminderEdit{workflow: &name, ExpectedUpdated: &parent.Updated})
	if err != nil {
		t.Fatal(err)
	}
	p.trace.Text = "把汇率提醒改成分析美元升值还是贬值"
	p.trace.RequestedText = ""
	for _, args := range []string{
		`{"action":"update","id":"` + saved.ID + `","text":"美元汇率精简版"}`,
		`{"action":"cancel","id":"` + saved.ID + `"}`,
		`{"action":"create","kind":"execute","text":"美元汇率精简版","request_key":"another","daily":{"time":"07:00","timezone":"Asia/Shanghai"},"delivery_group":"亲子群"}`,
	} {
		if _, err := p.callReminder(t.Context(), []byte(args)); err == nil {
			t.Fatal("replaced workflow", args)
		}
	}
	tasks := f.manager.agent.list(parent.Account, parent.Thread)
	if len(tasks) != 1 || tasks[0].ID != saved.ID || tasks[0].Reminder.Workflow != name || !tasks[0].Next.Equal(saved.Next) {
		t.Fatal("fixed schedule changed")
	}
	for _, text := range []string{"不要取消，换一种说法", "修改汇率提醒，取消百分比", "删除月度对比", "不要取消这个提醒", "do not cancel the reminder", "修改格式\n以下是本条引用所指的原消息资料 取消任务"} {
		p.trace.Text = text
		if p.checkWorkflowCancel(saved) == nil {
			t.Fatal("ambiguous cancellation", text)
		}
	}
	if conflictsWithUSDWorkflow(saved, saved.Sender, "other@chatroom", "", "美元汇率", saved.Reminder.Daily) ||
		conflictsWithUSDWorkflow(saved, saved.Sender, "family@chatroom", "", "天气预报", saved.Reminder.Daily) {
		t.Fatal("unrelated task blocked")
	}
	p.trace.Text = "请取消每日汇率提醒"
	if _, err := p.callReminder(t.Context(), []byte(`{"action":"cancel","id":"`+saved.ID+`"}`)); err != nil {
		t.Fatal(err)
	}
}

func TestFixedMessageWorkflow(t *testing.T) {
	template := "本机模板 {日期} {星期} {时间}"
	if out, ok := renderDailyTemplate(template, time.Date(2026, 12, 22, 16, 10, 0, 0, time.UTC)); !ok || out != "本机模板 2026-12-23 星期三 00:10" {
		t.Fatal(out)
	}
	for _, bad := range []string{" ", "{指令}", strings.Repeat("{日期}", 120)} {
		if _, ok := renderDailyTemplate(bad, time.Now()); ok {
			t.Fatal("accepted invalid template")
		}
	}
	m, p, n, parent, in := dailyHandlerFixture(t, false, templateWorkflow, &template)
	m.mcp.WebFetchEnabled = false
	p.webPageReader = func(context.Context, string, int64, time.Duration) ([]byte, string, string, error) {
		t.Fatal("unexpected network")
		return nil, "", "", nil
	}
	engine := &companion.Engine{Config: m.Config().Companion, Tools: p.ForkTools()}
	result, err := engine.Respond(t.Context(), in)
	if err != nil || result.Action != "silent" || len(n.requests) != 1 || !strings.HasPrefix(n.requests[0].Text, "本机模板 ") {
		t.Fatal(err, result.Reason, len(n.requests))
	}
	if err = m.finishAgentTask(in, result.Reason); err != nil {
		t.Fatal(err)
	}
	_, _ = engine.Respond(t.Context(), in)
	if len(n.requests) != 1 {
		t.Fatal("duplicate dispatch")
	}
	key := dailyBindingKey(parent)
	parent.Reminder.Template = "changed"
	if dailyBindingKey(parent) == key {
		t.Fatal("edited template reused old authorization")
	}
}
