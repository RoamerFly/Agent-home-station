package admin

import (
	"strings"
	"testing"
	"time"
)

func TestProtectionStationDraftAndSchedule(t *testing.T) {
	f, _, _ := scheduleFixture(t)
	m := f.manager
	b := &scheduleModelStub{projectTestBridge: m.bridge.(projectTestBridge)}
	m.bridge = b
	m.protection.blocked.Store(true)
	queue := m.stationSchedule()
	q, err := queue.load()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	item := scheduledText{ID: "linked-synthetic", State: "waiting", Title: "合成提醒", Reminder: reminderSpec{Due: now.Add(-time.Hour), Text: "待核对测试内容"}}
	if err = queue.save(q, item); err != nil {
		t.Fatal(err)
	}
	v := m.protectionSnapshot()
	v.Reason = "owner"
	m.collectMissed(&v, now)
	if v.Missed[item.ID].Text != item.Reminder.Text {
		t.Fatal("linked reminder missing", v.Issue)
	}
	body := map[string]any{"account": m.native.Account(), "action": "draft", "confirm": true, "prompt": "合成测试"}
	code, raw, _ := f.request("POST", "/api/wechat/protection", body, true, true)
	if code != 200 || b.calls != 1 || !strings.Contains(string(raw), "本次生成的结果") {
		t.Fatal(code, string(raw))
	}
	q, err = queue.load()
	if err != nil || q.Items[item.ID].State != "waiting" || len(q.Items) != 1 {
		t.Fatal("draft changed schedule")
	}
}
