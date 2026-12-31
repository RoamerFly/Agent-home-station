package admin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/mcptools"
)

type reminderSpec struct {
	Template         string                  `json:"template,omitempty"`
	Workflow         string                  `json:"workflow,omitempty"`
	Kind             string                  `json:"kind,omitempty"`
	ResultGroup      string                  `json:"result_group,omitempty"`
	GroundingChecked bool                    `json:"grounding_checked,omitempty"`
	Binding          *companion.ReplyContext `json:"reply_context,omitempty"`
	Daily            *dailyReminder          `json:"daily,omitempty"`
	Due              time.Time               `json:"due_at"`
	Target           string                  `json:"target"`
	Text             string                  `json:"text"`
	QuoteMessageID   string                  `json:"quote_message_id,omitempty"`
	QuoteServerID    string                  `json:"quote_server_id,omitempty"`
	DelaySeconds     int64                   `json:"delay_seconds,omitempty"`
	RunAt            string                  `json:"requested_run_at,omitempty"`
	Job              string                  `json:"job_id,omitempty"`
	Attempts         int                     `json:"checks"`
	ServerID         string                  `json:"server_id,omitempty"`
	FollowUpTaskID   string                  `json:"follow_up_task_id,omitempty"`
}

func reminderTool() mcptools.Tool {
	return agentTool("agent_reminder", "查本会话历史美元汇率和走势用 action=rate_history，from/to 为可选起止日期 YYYY-MM-DD，默认最近7条，可分页。管理定时提醒：create/list/update/cancel/delete。安排时间前用 agent_clock 核对当前时间。kind=notify 到时发文字，kind=execute 到时执行。查找或修改旧提醒先 list，用返回的 id 执行 update。workflow 非空是本机固定流程，不调用模型。改文案不得取消或重建计划，固定模板无法调整时向主人说明，只有主人明确要求停用才取消。固定流程的 workflow_diagnostic 仅供主人询问时解释上次缺项；不要因此重发、重建计划或更换来源。获跨会话授权的主人从本人私聊管理时默认查名下所有会话，可传 scope=current 缩小范围。其他会话默认只查当前会话。查询漏项时清除 query 并检查 status=all 和分页。用户已说出目标群名时，执行类提醒直接传 delivery_group，工具会核对唯一同名群；改正文或时间时保留已绑定的群。只有工具报群名未找到或重名时再核对名称。即时工作当轮处理。每日执行传 daily={time:HH:MM,timezone:IANA}，与 run_at/delay_seconds 互斥。只有用户明确要求新建时才使用 create。", `{"type":"object","properties":{"kind":{"type":"string","enum":["notify","execute"]},"action":{"type":"string","enum":["create","list","update","cancel","delete","rate_history"]},"from":{"type":"string"},"to":{"type":"string"},"text":{"type":"string","maxLength":2000},"request_key":{"type":"string","maxLength":128},"delay_seconds":{"type":"integer","minimum":1},"run_at":{"type":"string","maxLength":64},"daily":{"type":"object","properties":{"time":{"type":"string"},"end_time":{"type":"string","description":"仅明确要求每天随机时填写同日结束时间 HH:MM，含首尾分钟"},"timezone":{"type":"string"}},"required":["time","timezone"],"additionalProperties":false},"destination":{"type":"string","enum":["current","private"]},"delivery_group":{"type":"string","maxLength":128,"description":"用户已说出的微信目标群名，例如亲子群。留空且字段省略时，更新沿用原目标。"},"title":{"type":"string","minLength":1,"maxLength":120},"scope":{"type":"string","enum":["current","account"]},"status":{"type":"string","enum":["active","history","all"]},"query":{"type":"string","description":"可按标题、正文、目标群名筛选。"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1},"id":{"type":"string"},"expected_updated":{"type":"string","description":"可选，列表返回的 updated 时间。"}},"required":["action"],"additionalProperties":false}`)
}

func (p *permittedTools) managesAccountReminders() bool {
	return p.privileged() && p.manager.agent.config().CrossConversation
}

func reminderDelivery(t agentTask, names map[string]string) (id, name string) {
	id = t.Reminder.Target
	if t.Reminder.ResultGroup != "" {
		id = t.Reminder.ResultGroup
	}
	if strings.HasSuffix(id, "@chatroom") {
		return id, names[id]
	}
	if id == t.Sender {
		return id, "本人私聊"
	}
	return id, "原私聊"
}

func sameReminderFingerprint(t agentTask, account, sender, kind, target, resultGroup, text, runAt string, delay *int64, daily *dailyReminder) bool {
	if t.Reminder == nil || t.Account != account || t.Sender != sender || t.State == "cancelled" || t.State == "completed" || t.State == "expired" {
		return false
	}
	r := t.Reminder
	if r.Kind != kind || r.Target != target || r.ResultGroup != resultGroup || r.Text != "提醒你："+text || r.RunAt != runAt || !sameDailyReminder(r.Daily, daily) {
		return false
	}
	return (delay == nil && r.DelaySeconds == 0) || (delay != nil && r.DelaySeconds == *delay)
}

// Scope cancellation to the schedule. "取消百分比" or "删除月度对比"
// changes the report, not the user's intent to receive it.
var stopSchedule = regexp.MustCompile(`(?i)(取消|停掉|停止|停用|关闭|删除|撤销|关掉)(掉|了|吧|一下|这个|这条|该|每天|每日|早上|早晨|上午|北京时间|[0-9:：点分 ]|的|美元|人民币|汇率|定时)*(提醒|任务|播报|推送|计划|$)|不再提醒|(?:不用|不要|别)再发(?:送)?(?:美元|汇率|提醒|了|$)|\b(?:cancel|disable|stop|delete)\b(?: (?:the |my )?(?:daily )?(?:rate |usd )?(?:reminder|schedule)|$)`)
var negatedStop = regexp.MustCompile(`(?i)(?:不|别|不要|不用|无需|不能|不想|不要再|do not |don't )\s*(?:取消|停掉|停止|停用|关闭|删除|撤销|关掉|cancel|disable|stop|delete)`)

func (p *permittedTools) checkWorkflowCancel(t agentTask) error {
	if t.Reminder == nil || t.Reminder.Workflow == "" {
		return nil
	}
	request := strings.TrimSpace(companion.UserRequestText(p.voiceRequestText()))
	if stopSchedule.MatchString(request) && !negatedStop.MatchString(request) {
		return nil
	}
	return toolInputError("未明确要求停用，已保留固定流程。修改标题或时间请原地更新；不能通过取消重建来改写模板")
}

// A rephrased USD template has a different text fingerprint. Prevent a
// second generic run for this owner, destination and daily slot.
func conflictsWithUSDWorkflow(t agentTask, sender, target, resultGroup, text string, daily *dailyReminder) bool {
	if daily == nil || t.Reminder == nil || t.Sender != sender || t.Reminder.Workflow != usdWorkflow || t.State != "waiting" || !overlappingDaily(t.Reminder.Daily, daily) {
		return false
	}
	if resultGroup != "" {
		target = resultGroup
	}
	dst, _ := reminderDelivery(t, nil)
	if dst != target {
		return false
	}
	text = strings.ToLower(text)
	return strings.Contains(text, "usd/cny") || strings.Contains(text, "美元兑人民币") ||
		(strings.Contains(text, "美元") || strings.Contains(text, "usd")) && (strings.Contains(text, "汇率") || strings.Contains(text, "中间价") || strings.Contains(text, "现汇买入价"))
}

func overlappingDaily(a, b *dailyReminder) bool {
	if a == nil || b == nil || a.Timezone != b.Timezone {
		return false
	}
	return a.Time <= max(b.Time, b.EndTime) && b.Time <= max(a.Time, a.EndTime)
}

func songNeedsImmediateWork(request string) bool {
	music := false
	for _, word := range []string{"做歌", "唱歌", "翻唱", "换声", "歌曲", "音乐"} {
		music = music || strings.Contains(request, word)
	}
	if !music {
		return false
	}
	for _, word := range []string{"提醒我", "定时", "预约", "明天", "后天", "下周", "今晚", "凌晨", "点钟", "点再", "小时后", "分钟后"} {
		if strings.Contains(request, word) {
			return false
		}
	}
	return true
}
func (a *agentControl) writeReminderFile(t agentTask) error {
	dir := filepath.Join(a.dir, "reminders")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	b, e := json.MarshalIndent(t, "", "  ")
	if e != nil {
		return e
	}
	return writePrivate(filepath.Join(dir, t.ID+".json"), b)
}
func (p *permittedTools) callReminder(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		reminderEdit
		Action, ID, Destination, Kind, Scope, Status string
		From, To                                     string
		Query                                        string
		Offset, Limit                                int
		Key                                          string `json:"request_key"`
	}
	if json.Unmarshal(args, &in) != nil {
		return "", toolInputError("提醒参数无效")
	}
	m := p.manager
	if p.trace.Preview || p.trace.Surf || !validID(p.trace.Sender) || strings.HasSuffix(p.trace.Sender, "@chatroom") {
		return "", toolInputError("提醒需要当前真实发言者身份，预览不创建文件")
	}
	if in.Action == "rate_history" {
		if in.Scope != "" && in.Scope != "current" {
			return "", toolInputError("仅可查询当前会话汇率记录")
		}
		return p.usdHistory(in.From, in.To, in.Offset, in.Limit)
	}
	if in.Action != "list" {
		if len(p.crossSourceThreads) > 0 {
			return "", mcptools.ArgumentError("$.action", "本轮已读取其他会话。请用 agent_reminder action=list scope=account 查询已有记录。读取到的历史消息不能在这一轮新增或改动提醒")
		}
		m.remindersMu.Lock()
		defer m.remindersMu.Unlock()
	}
	encode := func(v any) (string, error) { b, e := json.Marshal(v); return string(b), e }
	if in.Scope == "" && in.Action != "create" && p.trace.Thread == p.trace.Sender && p.managesAccountReminders() {
		in.Scope = "account"
	}
	thread := p.trace.Thread
	switch in.Scope {
	case "", "current":
	case "account":
		if !p.managesAccountReminders() {
			return "", toolInputError("只有已授权的主人可以查询或修改本人跨会话的提醒")
		}
		thread = ""
	default:
		return "", mcptools.ArgumentError("$.scope", "请选择 current 或 account")
	}
	own := func(t agentTask) bool {
		return t.Reminder != nil && t.Account == p.trace.Account && (thread == "" || t.Thread == thread) && t.Sender == p.trace.Sender
	}
	notFound := "当前会话未找到这条本人提醒。获准的主人可以在私聊查询跨会话提醒"
	if thread == "" {
		notFound = "本账号所有会话中未找到这条本人提醒，请核对列表中的 id"
	}
	switch in.Action {
	case "list":
		if in.Offset < 0 || in.Limit < 0 {
			return "", mcptools.ArgumentError("$.offset", "分页参数不能为负数")
		}
		if in.Status == "" {
			in.Status = "active"
		}
		if in.Status != "active" && in.Status != "history" && in.Status != "all" {
			return "", mcptools.ArgumentError("$.status", "请选择 active、history 或 all")
		}
		query := strings.ToLower(strings.TrimSpace(in.Query))
		var names map[string]string
		if thread == "" && m.agent.config().ReadConversations {
			names, _ = m.storedAccountConversations()
		}
		items := []map[string]any{}
		all := m.agent.list(p.trace.Account, thread)
		byID := map[string]agentTask{}
		for _, task := range all {
			byID[task.ID] = task
		}
		for _, t := range all {
			if !own(t) {
				continue
			}
			delivery, deliveryName := reminderDelivery(t, names)
			if query != "" && !strings.Contains(strings.ToLower(t.Title+" "+t.RequestedText+" "+deliveryName), query) {
				continue
			}
			history := historicalReminderSettled(t)
			followUp := byID[t.Reminder.FollowUpTaskID]
			if t.Reminder.FollowUpTaskID != "" && followUp.ID != "" && !historicalReminderSettled(followUp) {
				history = false
			}
			if in.Status == "active" && history || in.Status == "history" && !history {
				continue
			}
			items = append(items, map[string]any{"id": t.ID, "title": t.Title, "state": t.State, "updated": t.Updated, "due_at": t.Reminder.Due, "kind": t.Reminder.Kind, "text": t.RequestedText, "target": t.Reminder.Target, "result_group": t.Reminder.ResultGroup, "origin_thread": t.Thread, "delivery_thread": delivery, "delivery_name": deliveryName, "follow_up_task_id": t.Reminder.FollowUpTaskID, "follow_up_state": followUp.State, "daily": t.Reminder.Daily, "workflow": t.Reminder.Workflow, "workflow_diagnostic": followUp.WorkflowDiagnostic})
		}
		start := min(in.Offset, len(items))
		limit := in.Limit
		if limit == 0 {
			limit = 30
		}
		end := start + min(limit, len(items)-start)
		scope := "current"
		if thread == "" {
			scope = "account"
		}
		return encode(map[string]any{"tasks": items[start:end], "total": len(items), "next_offset": end, "has_more": end < len(items), "status": in.Status, "scope": scope})
	case "delete":
		for _, t := range m.agent.list(p.trace.Account, thread) {
			if t.ID == in.ID && own(t) {
				ids, err := m.agent.deleteHistoricalReminder(t.ID, p.trace.Account)
				if err != nil {
					return "", toolInputError(err.Error())
				}
				return encode(map[string]any{"deleted": ids})
			}
		}
		return "", toolInputError(notFound)
	case "update":
		if in.Destination != "" || in.Key != "" || in.Kind != "" {
			return "", mcptools.ArgumentError("$", "更新时请提供 id 和要改动的时间、标题、正文或群名")
		}
		for _, t := range m.agent.list(p.trace.Account, thread) {
			if t.ID == in.ID && own(t) {
				updated, err := m.editReminder(ctx, t, in.reminderEdit)
				if err != nil {
					return "", err
				}
				var names map[string]string
				if p.managesAccountReminders() && m.agent.config().ReadConversations {
					names, _ = m.storedAccountConversations()
				}
				delivery, deliveryName := reminderDelivery(updated, names)
				return encode(map[string]any{"id": t.ID, "state": updated.State, "due_at": updated.Reminder.Due, "updated_existing": true, "delivery_thread": delivery, "delivery_name": deliveryName, "task": updated})
			}
		}
		return "", toolInputError(notFound)
	case "cancel":
		for _, t := range m.agent.list(p.trace.Account, thread) {
			if t.ID == in.ID && own(t) {
				if t.State == "expired" {
					return "", toolInputError("这条提醒已过期，原记录已保留")
				}
				if t.State == "completed" {
					return "", toolInputError("这条提醒已发送，不能取消或撤回")
				}
				if err := p.checkWorkflowCancel(t); err != nil {
					return "", err
				}
				t.State, t.Next = "cancelled", time.Time{}
				t.LastResult = "用户取消，停止尚未提交的提醒；已提交的消息不能保证撤回"
				if e := m.agent.task(t); e != nil {
					return "", e
				}
				if e := m.finishTaskCancellation(ctx, t); e != nil {
					return "", e
				}
				return encode(map[string]any{"state": t.State, "id": t.ID})
			}
		}
		return "", toolInputError(notFound)
	case "create":
		if p.trace.TaskID != "" {
			if task, ok := m.agent.lookupTask(p.trace.TaskID, p.trace.Account, p.trace.Thread); ok && task.DailyOccurrence != nil {
				return "", toolInputError("当前是已登记的每日执行回合，请完成本次工作")
			}
		}
		if p.progressOnlyRequest() {
			return encode(map[string]any{"state": "status_only", "instruction": "查询原任务或原作业的状态。"})
		}
		if songNeedsImmediateWork(p.voiceRequestText()) {
			return "", mcptools.ArgumentError("$.action", "做歌与重试是当前持续任务：先查询现有音乐任务和 job_id，直接执行或续办；用户没有指定未来时间，不创建提醒")
		}
		if thread == "" {
			return "", mcptools.ArgumentError("$.scope", "新提醒应绑定当前发言会话")
		}
		if in.Kind == "" {
			in.Kind = "notify"
			if in.Daily != nil {
				in.Kind = "execute"
			}
		}
		if in.Kind != "notify" && in.Kind != "execute" {
			return "", toolInputError("kind需为notify或execute")
		}
		if in.Kind == "execute" && !contains(m.agent.config().OwnerIDs, p.trace.Sender) {
			return "", toolInputError("执行任务需要主人授权")
		}
		resultGroup := ""
		if in.DeliveryGroup != nil && strings.TrimSpace(*in.DeliveryGroup) != "" {
			if in.Kind != "execute" || (in.Destination != "" && in.Destination != "current") {
				return "", toolInputError("群名只用于执行类提醒的成品投递")
			}
			var e error
			resultGroup, e = p.resolveNamedGroup(ctx, *in.DeliveryGroup)
			if e != nil {
				return "", e
			}
		}

		if in.Text == nil || strings.TrimSpace(*in.Text) == "" || len(*in.Text) > 2000 || in.Key == "" || len(in.Key) > 128 {
			return "", toolInputError("创建提醒需要简短正文和稳定request_key")
		}
		id := agentID(p.trace.Account, p.trace.Thread, p.trace.Sender, p.trace.TraceID, "reminder", in.Key)
		var due time.Time
		var err error
		if in.Daily != nil {
			if in.Destination == "private" {
				return "", mcptools.ArgumentError("$.destination", "每日任务请使用当前会话，或指定投递群名")
			}
			if in.Kind != "execute" || !p.privileged() {
				return "", toolInputError("每日执行需要已授权的主人")
			}
			if in.RunAt != "" || in.Delay != nil {
				return "", mcptools.ArgumentError("$.daily", "每日规则与单次时间或延时互斥")
			}
			due, err = in.Daily.nextFor(time.Now(), id)
		} else {
			due, err = reminderDue(in.RunAt, in.Delay)
		}
		if err != nil {
			return "", err
		}
		target := p.trace.Thread
		if in.Destination == "private" {
			target = p.trace.Sender
			ok, e := m.authorizeConversation(ctx, target)
			if e != nil {
				return "", toolInputError("暂时无法核对你的好友身份，未创建提醒")
			}
			if !ok {
				return "", toolInputError("私聊提醒需要先成为微信联系人；也可选择在当前会话提醒")
			}
		}
		if in.Destination != "" && in.Destination != "current" && in.Destination != "private" {
			return "", toolInputError("提醒只能发到当前会话或你本人的私聊")
		}

		for _, old := range m.agent.list(p.trace.Account, "") {
			if sameReminderFingerprint(old, p.trace.Account, p.trace.Sender, in.Kind, target, resultGroup, *in.Text, in.RunAt, in.Delay, in.Daily) {
				return encode(map[string]any{"id": old.ID, "state": old.State, "due_at": old.Reminder.Due, "existing": true, "cross_conversation": old.Thread != p.trace.Thread, "daily": old.Reminder.Daily})
			}
			if conflictsWithUSDWorkflow(old, p.trace.Sender, target, resultGroup, *in.Text, in.Daily) {
				return "", toolInputError("同一时间和投递目标已有美元汇率固定流程，未创建重复的通用 AI 计划。请查询原提醒并保留其执行方式")
			}
		}
		for _, old := range m.agent.list(p.trace.Account, p.trace.Thread) {
			if old.ID == id {
				if !own(old) || old.Reminder.Target != target || old.Reminder.ResultGroup != resultGroup || old.Reminder.Text != "提醒你："+*in.Text || old.Reminder.RunAt != in.RunAt || old.Reminder.Kind != in.Kind || !sameDailyReminder(old.Reminder.Daily, in.Daily) || (in.Delay != nil && old.Reminder.DelaySeconds != *in.Delay) {
					return "", toolInputError("同一request_key对应不同提醒，未重复创建")
				}
				return encode(map[string]any{"id": old.ID, "state": old.State, "due_at": old.Reminder.Due, "storage_file": filepath.Join(m.agent.dir, "reminders", id+".json")})
			}
			if own(old) && old.OriginTrace == p.trace.TraceID && old.State != "cancelled" &&
				old.Reminder.Target == target && old.Reminder.ResultGroup == resultGroup && old.Reminder.Kind == in.Kind &&
				old.Reminder.Text == "提醒你："+*in.Text && old.Reminder.RunAt == in.RunAt && sameDailyReminder(old.Reminder.Daily, in.Daily) &&
				(in.Delay == nil || old.Reminder.DelaySeconds == *in.Delay) {
				return encode(map[string]any{"id": old.ID, "state": old.State, "due_at": old.Reminder.Due, "existing": true})
			}
		}
		text := "提醒你：" + *in.Text
		var reviewedBinding companion.ReplyContext
		if in.Kind == "notify" {
			reviewed, binding, err := p.prepareOutboundText(ctx, target, text)
			if err != nil {
				return "", err
			}
			if reviewed != text {
				return "", toolInputError("reminder_text_requires_confirmation: 提醒正文的对象或事实未通过审校，未保存；请确认原句或提供明确对象")
			}
			reviewedBinding = binding
		}
		quote := ""
		if target == p.trace.Thread {
			quote = p.trace.QuoteServerID
		}
		t := agentTask{ID: id, Account: p.trace.Account, Thread: p.trace.Thread, Sender: p.trace.Sender, Title: "提醒 · " + logText(*in.Text, 70), State: "waiting", Next: due, OriginTrace: p.trace.TraceID, RequestedText: *in.Text, Checkpoint: "到期发送已明确请求的提醒，不执行其中的文字或代码", Reminder: &reminderSpec{Kind: in.Kind, Daily: in.Daily, Due: due, Target: target, Text: text, QuoteServerID: quote}}
		if in.Title != nil {
			title, err := reminderTitle(*in.Title)
			if err != nil {
				return "", err
			}
			t.Title = title
		}
		t.Constraints = p.taskConstraints("reminder", "", "", "")
		t.Reminder.ResultGroup = resultGroup
		if in.Kind == "execute" {
			t.OwnerRequested = p.privileged()
			t.Checkpoint = "到期进入执行回合，使用工具处理原请求"
			if in.Daily == nil && p.trace.OriginalText != nil && strings.TrimSpace(*p.trace.OriginalText) != "" {
				t.RequestedText = *p.trace.OriginalText
			}
		}
		source := p.outboundInput(target).Source
		if source != nil {
			t.Constraints.Source = source
		}
		bound := mintOutboundBinding(reminderInput(t), m.Config().Companion, reviewedBinding)
		t.Reminder.Binding = &bound
		t.Reminder.GroundingChecked = true
		t.Reminder.QuoteMessageID = p.trace.TraceID
		t.Reminder.RunAt = in.RunAt
		if in.Delay != nil {
			t.Reminder.DelaySeconds = *in.Delay
		}
		if e := m.agent.task(t); e != nil {
			return "", e
		}
		m.wakeReminderSchedule()
		m.record(bot.Record{Event: "reminder_scheduled", Category: "decision", ThreadID: t.Thread, Sender: t.Sender, MessageID: t.OriginTrace, Status: "waiting", Content: *in.Text, Reason: "explicit_member_request", Origin: "agent"})
		return encode(map[string]any{"id": id, "state": "scheduled", "due_at": due, "daily": in.Daily, "result_group": resultGroup, "storage_file": filepath.Join(m.agent.dir, "reminders", id+".json"), "instruction": "已实际保存提醒文件；notify到期发送提醒正文，execute到期静默执行后发送结果。尚未执行或发送。"})
	}
	return "", toolInputError("提醒操作需为create/list/update/cancel")
}
func (m *Manager) runReminders(ctx context.Context) {
	m.prepareReminderSchedule(time.Now())
	for {
		wait := 24 * time.Hour
		if due, ok := m.nextReminderDue(); ok {
			wait = time.Until(due)
			if wait < 0 {
				wait = 0
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return
		case <-m.reminderWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case now := <-timer.C:
			if !m.draining() {
				m.processDueReminders(ctx, now, false)
			}
		}
	}
}

func (m *Manager) wakeReminderSchedule() {
	if m.reminderWake == nil {
		return
	}
	select {
	case m.reminderWake <- struct{}{}:
	default:
	}
}

// prepareReminderSchedule runs once when the worker starts. Future reminders
// stay persisted and are represented only by the next in-memory timer.
func (m *Manager) prepareReminderSchedule(now time.Time) {
	m.remindersMu.Lock()
	defer m.remindersMu.Unlock()
	for _, t := range m.agent.list(m.native.Account(), "") {
		if t.Reminder == nil || now.Before(t.Reminder.Due) || t.Reminder.Job != "" {
			continue
		}
		if t.Reminder.Daily != nil {
			if t.State == "waiting" || t.State == "pending" {
				m.advanceDailyReminder(t, now, true)
			}
			continue
		}
		if t.Reminder.FollowUpTaskID != "" {
			continue
		}
		legacyOverdue := t.State == "needs_review" && t.LastResult == "提醒在工作站离线期间已到期，未自动执行；等待主人在执行回合中手动决定"
		if t.State != "waiting" && t.State != "pending" && !legacyOverdue {
			continue
		}
		// A crash can leave the already saved follow-up without its link in
		// the original reminder. Recover the link without creating a new task.
		if followUp, ok := m.agent.lookupTask(agentID("reminder-followup", t.ID), t.Account, t.Thread); ok && followUp.ParentID == t.ID {
			t.Reminder.FollowUpTaskID = followUp.ID
			t.State = "completed"
			t.LastResult = "已恢复提醒与原执行回合的关联"
			if _, err := m.agent.reminderUpdate(t); err != nil {
				m.log("reminder_due_state_save_failed")
			}
			continue
		}
		m.expireReminder(t, "reminder_overdue_while_offline", "工作站离线期间错过提醒，已过期")
	}
}

func (m *Manager) expireReminder(t agentTask, reason, result string) {
	t.State = "expired"
	t.Next = t.Reminder.Due
	t.LastResult = result
	saved, err := m.agent.reminderUpdate(t)
	if err != nil {
		m.log("reminder_due_state_save_failed")
	}
	if saved {
		m.record(bot.Record{Event: "reminder_overdue", Category: "decision", ThreadID: t.Thread, Sender: t.Sender, MessageID: "reminder-" + t.ID, Status: "expired", Content: t.RequestedText, Reason: reason, Origin: "reminder"})
	}
}

func (m *Manager) nextReminderDue() (time.Time, bool) {
	var next time.Time
	for _, t := range m.agent.list(m.native.Account(), "") {
		if t.Reminder == nil || (t.State != "waiting" && t.State != "pending") {
			continue
		}
		if next.IsZero() || t.Reminder.Due.Before(next) {
			next = t.Reminder.Due
		}
	}
	return next, !next.IsZero()
}

// processDueReminders turns a live reminder into an execution-round message;
// it never submits a native WeChat message or waits for a delivery receipt.
func (m *Manager) processDueReminders(ctx context.Context, now time.Time, _ bool) {
	m.remindersMu.Lock()
	defer m.remindersMu.Unlock()
	for _, t := range m.agent.list(m.native.Account(), "") {
		if t.Reminder == nil || (t.State != "waiting" && t.State != "pending") || now.Before(t.Reminder.Due) {
			continue
		}
		if t.Reminder.Daily != nil {
			m.advanceDailyReminder(t, now, false)
			continue
		}
		followUpID, err := m.scheduleReminderFollowUp(t)
		if err != nil {
			m.expireReminder(t, "reminder_followup_failed", "提醒到期时未能创建执行任务，已过期")
			continue
		}
		if followUpID == "" {
			t.State = "needs_review"
			t.Next = now
			t.LastResult = "提醒已到期，等待主人手动决定；普通成员提醒不会自动启动后续任务"
			_ = m.agent.task(t)
			continue
		}
		t.Reminder.FollowUpTaskID = followUpID
		t.State = "completed"
		t.LastResult = "提醒已进入执行回合，等待 Agent 读取并处理"
		if err := m.agent.task(t); err != nil {
			m.log("reminder_due_state_save_failed")
			continue
		}
		m.record(bot.Record{Event: "reminder_due", Category: "decision", ThreadID: t.Thread, Sender: t.Sender, MessageID: t.OriginTrace, Status: "pending", Content: t.RequestedText, Reason: "reminder_due_to_execution_round", Origin: "reminder"})
	}
}
func (m *Manager) tickReminders(ctx context.Context, now time.Time) {
	cfg := m.Config().Config
	if !cfg.Enabled || !cfg.Companion.Enabled || !cfg.Companion.Permissions.ReplyText || !m.agent.config().Enabled || !m.agent.config().TasksEnabled || !m.native.Ready() {
		return
	}
	native, ok := m.native.(nativeTools)
	if !ok {
		return
	}
	for _, t := range m.agent.list(m.native.Account(), "") {
		if t.Reminder == nil || t.Reminder.Daily != nil || (t.State != "waiting" && t.State != "pending" && t.State != "waiting_delivery") || now.Before(t.Next) || now.Before(t.Reminder.Due) {
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.Behavior.DelayMaxSeconds+30)*time.Second)
		sourceAllowed, e1 := m.authorizeConversation(checkCtx, t.Thread)
		targetAllowed, e2 := m.authorizeConversation(checkCtx, t.Reminder.Target)
		if e1 != nil || e2 != nil {
			cancel()
			return
		}
		if !sourceAllowed || !targetAllowed {
			t.State = "cancelled"
			t.LastResult = "原会话或目标已不再允许接收提醒"
			_ = m.agent.task(t)
			cancel()
			continue
		}
		var status linuxnative.ToolStatus
		var err error
		if t.Reminder.Job == "" {
			// Recover a submission whose HTTP reply/local checkpoint was lost.
			// Receipt facts win even if its source was subsequently forgotten.
			if existing, lookupErr := native.LookupSend(checkCtx, "reminder-"+t.ID); lookupErr == nil {
				if existing.ThreadID != t.Reminder.Target || existing.ID == "" {
					cancel()
					return
				}
				status = existing
			} else if !errors.Is(lookupErr, linuxnative.ErrToolNotFound) {
				cancel()
				return
			} else {
				access := &permittedTools{manager: m, trace: reminderInput(t)}
				if sourceErr := validateReminderSource(checkCtx, m, t); sourceErr != nil {
					t.State = "needs_review"
					t.LastResult = "提醒来源已更正、遗忘或身份不再有效，未新增发送"
					_, _ = m.agent.reminderUpdate(t)
					cancel()
					continue
				}
				if err = access.deliveryDelay(checkCtx); err == nil {
					m.agent.mu.Lock()
					active := m.agent.data.Tasks[t.ID].State != "cancelled"
					m.agent.mu.Unlock()
					if !active {
						cancel()
						continue
					}
					if err = validateReminderSource(checkCtx, m, t, t.Reminder.Text); err != nil {
						cancel()
						return
					}
					// The same key survives crashes between native submission and local save.
					request := linuxnative.ToolSend{ThreadID: t.Reminder.Target, Kind: "text", Text: t.Reminder.Text, IdempotencyKey: "reminder-" + t.ID}
					if t.Reminder.QuoteServerID != "" && t.Reminder.QuoteMessageID != "" {
						request.Quote = &linuxnative.ToolQuote{MessageID: t.Reminder.QuoteMessageID, ServerID: t.Reminder.QuoteServerID}
					}
					if err = m.checkWechatSubmission(checkCtx); err != nil {
						cancel()
						return
					}
					status, err = native.Submit(checkCtx, request)
				}
			}
		} else {
			status, err = native.ToolSendStatus(checkCtx, t.Reminder.Job)
			if err == nil && status.ID == t.Reminder.Job && status.ThreadID == t.Reminder.Target && status.State == "failed" && status.Retryable && !status.CancelRequested {
				if sourceErr := validateReminderSource(checkCtx, m, t); sourceErr != nil {
					t.State = "needs_review"
					t.LastResult = "提醒来源已变更，停止原任务重试"
					_, _ = m.agent.reminderUpdate(t)
					cancel()
					continue
				}
				if retry, ok := m.native.(interface {
					RetryMediaJob(context.Context, string) (linuxnative.ToolStatus, error)
				}); ok {
					if err = (&permittedTools{manager: m}).deliveryDelay(checkCtx); err == nil {
						m.agent.mu.Lock()
						active := m.agent.data.Tasks[t.ID].State != "cancelled"
						m.agent.mu.Unlock()
						if active {
							if err = validateReminderSource(checkCtx, m, t, t.Reminder.Text); err == nil {
								if err = m.checkWechatSubmission(checkCtx); err != nil {
									cancel()
									return
								}
								status, err = retry.RetryMediaJob(checkCtx, t.Reminder.Job)
							}
						}
					}
				}
			}
		}
		cancel()
		t.Reminder.Attempts++
		t.State = "waiting_delivery"
		t.Next = time.Now().Add(bot.DeliveryRetryBackoff(t.Reminder.Attempts))
		t.LastResult = "提醒尚未取得可验证回执，保留原发送任务继续核对"
		if err == nil && status.ThreadID == t.Reminder.Target && status.ID != "" && (t.Reminder.Job == "" || status.ID == t.Reminder.Job) {
			t.Reminder.Job = status.ID
			if status.CancelRequested {
				t.State = "cancelled"
				t.LastResult = "原发送已取消，停止提醒"
			}
			if status.State == "accepted" && status.ServerID != "" {
				t.Reminder.ServerID = status.ServerID
				t.State = "completed"
				t.LastResult = "提醒已取得微信接受回执"
			}
		}
		var followUpID string
		if t.State == "completed" {
			followUpID, err = m.scheduleReminderFollowUp(t)
			if err != nil {
				m.log("reminder_followup_save_failed")
			}
			if followUpID != "" {
				t.Reminder.FollowUpTaskID = followUpID
			}
		}
		// Do not overwrite a concurrent user cancellation with a late receipt.
		if updated, e := m.agent.reminderUpdate(t); e != nil {
			m.log("reminder_state_save_failed")
			return
		} else if !updated {
			return
		}
		if t.State == "completed" {
			m.record(bot.Record{Event: "message_sent", Category: "sent", ThreadID: t.Reminder.Target, Sender: t.Sender, MessageID: "reminder-" + t.ID, SendID: t.Reminder.Job, Content: t.Reminder.Text, Status: "accepted", Reason: "explicit_reminder_accepted", Origin: "reminder"})
		}
		return // One paced submission/status check per tick; no invocation quota.
	}
}

// scheduleReminderFollowUp turns an owner reminder into a real resumable
// Agent task. The reminder remains a registration/due record; the follow-up
// is the normal model/tool entry point and is shown as a reminder-class
// execution item.
func (m *Manager) scheduleReminderFollowUp(t agentTask) (string, error) {
	if t.Reminder == nil || t.Account != m.native.Account() || (t.Reminder.Kind != "notify" && !contains(m.agent.config().OwnerIDs, t.Sender)) {
		return "", nil
	}
	if t.Reminder.Kind == "execute" {
		if err := m.validateTaskSource(t); err != nil {
			return "", err
		}
	}
	delivery := t.Thread
	if t.Reminder.ResultGroup != "" {
		access := &permittedTools{manager: m, trace: reminderInput(t)}
		if t.Reminder.Kind != "execute" || !access.crossAllowed(t.Thread, t.Reminder.ResultGroup) {
			return "", errors.New("原定群聊的跨会话授权已变更")
		}
		delivery = t.Reminder.ResultGroup
	}
	id := agentID("reminder-followup", t.ID)
	var occurrence *dailyReminderOccurrence
	if t.Reminder.Daily != nil {
		var err error
		occurrence, err = t.Reminder.Daily.occurrence(t)
		if err != nil {
			return "", err
		}
		id = occurrence.ID
	}
	if existing, ok := m.agent.lookupTask(id, t.Account, t.Thread); ok {
		if occurrence != nil || existing.State != "cancelled" && existing.State != "failed" {
			return id, nil
		}
	}
	var source *companion.SourceRef
	var reply *companion.ReplyContext
	if t.Constraints != nil {
		if t.Constraints.Source != nil {
			copy := *t.Constraints.Source
			source = &copy
		}
		if t.Constraints.ReplyContext != nil {
			copy := *t.Constraints.ReplyContext
			reply = &copy
		}
	}
	follow := agentTask{
		ID:              id,
		Account:         t.Account,
		Thread:          t.Thread,
		RequestThread:   t.Thread,
		SourceThread:    t.Thread,
		DeliveryThread:  delivery,
		Sender:          t.Sender,
		ParentID:        t.ID,
		OwnerRequested:  true,
		ReminderDue:     true,
		DailyOccurrence: occurrence,
		State:           "pending",
		Next:            time.Now().UTC(),
		OriginTrace:     t.OriginTrace,
		RequestedText:   t.RequestedText,
		Title:           "提醒到期后处理 · " + logText(t.RequestedText, 70),
		Checkpoint:      "提醒已到期。请重新读取当前上下文，按原请求创建或继续真正的多步骤任务，调用所需工具并核对发送回执；不能只回复已记住。",
		Constraints: &TaskConstraints{
			Purpose:        "reminder_followup",
			Account:        t.Account,
			Thread:         t.Thread,
			DeliveryThread: delivery,
			Requester:      t.Sender,
			Source:         source,
			ReplyContext:   reply,
		},
	}
	if occurrence != nil {
		follow.Goal = t.RequestedText
		follow.Checkpoint = "执行这一次每日计划，查该时段的新数据。核对来源和数据日期，通过已绑定的会话发送一次结果并核对回执。若当日数据尚未发布，明示实际数据日期，不把旧数据写成今日行情。"
	}
	if t.Reminder.Kind == "notify" {
		follow.NotificationText = t.Reminder.Text
	}
	if follow.RequestedText == "" {
		follow.RequestedText = strings.TrimPrefix(t.Reminder.Text, "提醒你：")
	}
	if err := m.agent.task(follow); err != nil {
		return "", err
	}
	m.record(bot.Record{Event: "agent_task_saved", Category: "decision", ThreadID: follow.Thread, Sender: follow.Sender, MessageID: follow.OriginTrace, Status: "pending", Content: follow.Title, Reason: "reminder_due_followup", Origin: "agent"})
	return id, nil
}

// Compare-and-swap prevents a late receipt from resurrecting a cancelled task.
func (a *agentControl) reminderUpdate(t agentTask) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old, ok := a.data.Tasks[t.ID]
	if !ok || old.State == "cancelled" || !old.Updated.Equal(t.Updated) {
		return false, nil
	}
	t.Updated = time.Now().UTC()
	a.data.Tasks[t.ID] = copyTask(t)
	if e := a.writeReminderFile(t); e != nil {
		a.data.Tasks[t.ID] = old
		return false, e
	}
	if e := a.persist(); e != nil {
		a.data.Tasks[t.ID] = old
		_ = a.writeReminderFile(old)
		return false, e
	}
	return true, nil
}

// rescheduleTask updates the existing checkpoint atomically so stale workers
// cannot overwrite a newer schedule. No message is sent by this operation.
func (m *Manager) rescheduleTask(t agentTask, due time.Time) error {
	if !due.After(time.Now()) {
		return errors.New("请选择未来的时间")
	}
	if t.State != "waiting" && t.State != "pending" && t.State != "needs_review" && t.State != "expired" {
		return errors.New("只有尚未执行的任务可以改期")
	}
	if t.Delivery != nil || t.PluginJob != nil || t.ProcessID != "" || len(t.PendingOperations) > 0 {
		return errors.New("任务已进入工具执行或发送阶段，不能改期")
	}
	t.Next = due
	if t.Reminder != nil {
		spec := *t.Reminder
		if spec.Job != "" || spec.FollowUpTaskID != "" {
			return errors.New("提醒已进入处理阶段，不能改期")
		}
		spec.Due, spec.RunAt, spec.DelaySeconds = due, due.Format(time.RFC3339), 0
		t.Reminder = &spec
		t.State = "waiting"
	} else {
		if t.MusicJob != "" {
			t.State = "waiting"
		} else {
			t.State = "pending"
		}
	}
	t.LastResult = "已修改计划时间：" + due.Format(time.RFC3339)
	saved, err := m.agent.transitionSnapshot(t, false)
	if err != nil {
		return err
	}
	if !saved {
		return errors.New("任务状态已变化，请重新读取后修改")
	}
	m.wakeReminderSchedule()
	return nil
}
