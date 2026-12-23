package admin

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/mcptools"
)

type reminderEdit struct {
	template        *string
	workflow        *string        // Only the authenticated local editor may bind a workflow.
	Title           *string        `json:"title"`
	Text            *string        `json:"text"`
	DeliveryGroup   *string        `json:"delivery_group"`
	Daily           *dailyReminder `json:"daily"`
	Delay           *int64         `json:"delay_seconds"`
	RunAt           string         `json:"run_at"`
	ExpectedUpdated *time.Time     `json:"expected_updated"`
}

func reminderDue(runAt string, delay *int64) (time.Time, error) {
	if (delay == nil) == (runAt == "") {
		return time.Time{}, mcptools.ArgumentError("$.run_at", "请选择定时时间或延迟秒数其中一项")
	}
	now := time.Now()
	if delay != nil {
		if *delay < 1 || *delay > int64((1<<63-1)/time.Second) {
			return time.Time{}, mcptools.ArgumentError("$.delay_seconds", "延时需要是有效的正整数")
		}
		return now.Add(time.Duration(*delay) * time.Second), nil
	}
	due, err := time.Parse(time.RFC3339, runAt)
	if err != nil || !due.After(now) {
		return time.Time{}, mcptools.ArgumentError("$.run_at", "请选择包含时区的未来时间")
	}
	return due, nil
}

func reminderTitle(value string) (string, error) {
	title := strings.TrimSpace(value)
	if title == "" || utf8.RuneCountInString(title) > 120 {
		return "", mcptools.ArgumentError("$.title", "标题需为 1 至 120 字")
	}
	return title, nil
}

func (m *Manager) editReminder(ctx context.Context, t agentTask, edit reminderEdit) (agentTask, error) {
	if t.Reminder == nil || t.State != "waiting" && t.State != "pending" && t.State != "needs_review" && t.State != "expired" ||
		t.Reminder.Job != "" || t.Reminder.FollowUpTaskID != "" && t.Reminder.Daily == nil || t.Delivery != nil || t.MusicJob != "" || len(t.PendingOperations) > 0 {
		return agentTask{}, toolInputError("只有尚未开始执行或投递的提醒可以修改")
	}
	if edit.ExpectedUpdated != nil && !t.Updated.Equal(*edit.ExpectedUpdated) {
		return agentTask{}, toolInputError("提醒已更新，请刷新后再修改")
	}
	if edit.template == nil && edit.workflow == nil && edit.Title == nil && edit.Text == nil && edit.DeliveryGroup == nil && edit.RunAt == "" && edit.Delay == nil && edit.Daily == nil {
		return agentTask{}, toolInputError("请至少填写一项要修改的字段")
	}
	t = copyTask(t)
	if edit.template != nil && edit.workflow == nil {
		current := t.Reminder.Workflow
		edit.workflow = &current
	}
	if edit.workflow != nil {
		registered := dailyHandlerFor(*edit.workflow).run != nil
		if edit.ExpectedUpdated == nil || t.Reminder.Daily == nil || t.Reminder.Kind != "execute" || (*edit.workflow != "" && !registered) {
			return agentTask{}, mcptools.ArgumentError("$.workflow", "请刷新每日执行计划并选择有效的执行方式")
		}
		if *edit.workflow != "" {
			access := &permittedTools{manager: m, trace: reminderInput(t)}
			if !t.OwnerRequested || !access.privileged() {
				return agentTask{}, toolInputError("请核对原计划的主人授权")
			}
		}
		if *edit.workflow == templateWorkflow {
			if edit.template != nil {
				t.Reminder.Template = strings.TrimSpace(*edit.template)
			}
			if _, ok := renderDailyTemplate(t.Reminder.Template, time.Now()); !ok {
				return agentTask{}, mcptools.ArgumentError("$.template", "请填写 1 至 650 字的固定消息，仅支持 {日期}、{星期} 和 {时间}")
			}
		} else if edit.template != nil {
			return agentTask{}, toolInputError("请先选择固定消息")
		} else {
			t.Reminder.Template = ""
		}
		t.Reminder.Workflow = *edit.workflow
	}
	if t.Reminder.Workflow != "" {
		rule := t.Reminder.Daily
		if edit.Daily != nil {
			rule = edit.Daily
		}
		if rule == nil || rule.Timezone != dailyHandlerFor(t.Reminder.Workflow).zone || (edit.Text != nil && edit.workflow == nil) {
			return agentTask{}, mcptools.ArgumentError("$.workflow", "固定流程使用北京时间和固定模板，已保留原计划。可原地调整标题、时间和投递目标，请勿取消重建。更改执行方式需主人在本机操作")
		}
	}
	if edit.Title != nil {
		title, err := reminderTitle(*edit.Title)
		if err != nil {
			return agentTask{}, err
		}
		t.Title = title
	}
	if edit.Text != nil {
		text := strings.TrimSpace(*edit.Text)
		if text == "" || utf8.RuneCountInString(text) > 2000 {
			return agentTask{}, mcptools.ArgumentError("$.text", "正文需为 1 至 2000 字")
		}
		t.RequestedText = text
		t.Reminder.Text = "提醒你：" + text
		if t.Reminder.Kind != "execute" {
			if err := validateReminderSource(ctx, m, t); err != nil {
				return agentTask{}, mcptools.ArgumentError("$.text", "未通过原提醒会话的投递检查")
			}
		}
	}
	if edit.DeliveryGroup != nil {
		access := &permittedTools{manager: m, trace: reminderInput(t)}
		if t.Reminder.Kind != "execute" || !access.privileged() || !m.agent.config().CrossConversation {
			return agentTask{}, mcptools.ArgumentError("$.delivery_group", "只有获准的主人执行类提醒可修改目标群")
		}
		t.Reminder.ResultGroup = ""
		if group := strings.TrimSpace(*edit.DeliveryGroup); group != "" {
			id, err := access.resolveNamedGroup(ctx, group)
			if err != nil {
				return agentTask{}, mcptools.ArgumentError("$.delivery_group", err.Error())
			}
			t.Reminder.ResultGroup = id
		}
	}
	if t.Reminder.Daily != nil && (edit.RunAt != "" || edit.Delay != nil) {
		return agentTask{}, mcptools.ArgumentError("$.daily", "请修改每日时间和时区")
	}
	if edit.Daily != nil {
		if t.Reminder.Daily == nil {
			return agentTask{}, mcptools.ArgumentError("$.daily", "请新建每日计划，现有单次提醒保留原规则")
		}
		due, err := edit.Daily.nextAfterEdit(time.Now(), t.ID, t.Reminder.FollowUpTaskID)
		if err != nil {
			return agentTask{}, err
		}
		t.Reminder.Daily, t.Reminder.Due, t.Next = edit.Daily, due, due
		t.State = "waiting"
	}
	if edit.RunAt != "" || edit.Delay != nil {
		due, err := reminderDue(edit.RunAt, edit.Delay)
		if err != nil {
			return agentTask{}, err
		}
		t.Next, t.Reminder.Due = due, due
		t.Reminder.RunAt, t.Reminder.DelaySeconds = due.Format(time.RFC3339), 0
		t.State = "waiting"
	}
	t.LastResult = "已保存提醒修改"
	ok, err := m.agent.transitionSnapshot(t, false)
	if err != nil {
		return agentTask{}, err
	}
	if !ok {
		return agentTask{}, errors.New("提醒状态已改变，请刷新后修改")
	}
	m.wakeReminderSchedule()
	updated, _ := m.agent.lookupTask(t.ID, t.Account, t.Thread)
	return updated, nil
}
