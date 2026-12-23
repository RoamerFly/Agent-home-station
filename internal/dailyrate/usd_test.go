package dailyrate

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const midBody = `{"head":{"rep_code":"200"},"data":{"lastDate":"2026-12-14 9:15"},"records":[{"vrtName":"美元/人民币","vrtEName":"USD/CNY","price":"7.0001","bpDouble":1,"isShowBp":true}]}`
const bankBody = `<table id="priceTable"><tr><th>货币名称</th><th>现汇买入价</th><th>现钞买入价</th><th>现汇卖出价</th><th>现钞卖出价</th><th>中行折算价</th><th>发布日期</th><th>发布时间</th></tr>
<tr data-currency="美元"><td>美元</td><td>699.3</td><td>600</td><td>703</td><td>704</td><td>700</td><td>2026/12/14 09:17:03</td><td>09:17:03</td></tr></table>`

func TestReportCalendarAndUnits(t *testing.T) {
	monday := time.Date(2026, 12, 14, 9, 20, 0, 0, china)
	mid, err := Parse(Mid, midBody, monday.UTC())
	if err != nil || mid.Points != 70001 {
		t.Fatal(mid, err)
	}
	bank, err := Parse(Bank, bankBody, monday.UTC())
	if err != nil || bank.Points != 69930 {
		t.Fatal(bank, err)
	}
	current := map[Source]Quote{Mid: mid, Bank: bank}
	previous := map[Source]Quote{
		Mid:  {Source: Mid, Points: 70000, Published: monday.AddDate(0, 0, -3)},
		Bank: {Source: Bank, Points: 70000, Published: monday.AddDate(0, 0, -1)},
	}
	text := Report(monday, current, previous)
	for _, part := range []string{"1美元兑7.0001元人民币。比12月11日高0.0001元，美元升值。", "1美元兑6.9930元人民币。比昨天低0.0070元，美元贬值。", "中国银行现汇，12月14日09:17:03发布", "中国货币网，12月14日9:15发布"} {
		if !strings.Contains(text, part) {
			t.Fatal(text)
		}
	}
	for _, prev := range []Quote{{}, {Source: Bank, Points: 70000, Published: monday.AddDate(0, 0, -3)}, {Source: Mid, Points: 70002, Published: monday.AddDate(0, 0, -3)}, {Source: Mid, Points: 70000, Published: monday.AddDate(0, 0, -1)}} {
		if !strings.Contains(comparison(monday, mid, prev), "暂无法对比") {
			t.Fatal(prev)
		}
	}
	if got := Report(monday, map[Source]Quote{Bank: bank}, nil); !strings.Contains(got, "中间价】当日数据暂无法核对") || !strings.Contains(got, "6.9930") {
		t.Fatal(got)
	}
}

func TestRejectInvalidQuotes(t *testing.T) {
	day := time.Date(2026, 12, 14, 9, 20, 0, 0, china)
	for _, tc := range []struct {
		src  Source
		body string
		want error
	}{
		{Mid, strings.Replace(midBody, "USD/CNY", "CNY/USD", 1), ErrFormat},
		{Mid, strings.Replace(midBody, "7.0001", "7.00015", 1), ErrFormat},
		{Mid, strings.Replace(midBody, "7.0001", "NaN", 1), ErrFormat},
		{Mid, strings.Replace(midBody, "9:15", "9:35", 1), ErrDate},
		{Bank, strings.Replace(bankBody, "2026/12/14", "2026/12/15", 1), ErrDate},
		{Bank, strings.Replace(bankBody, "现汇买入价", "现钞买入价", 1), ErrFormat},
		{Bank, strings.Replace(bankBody, "699.3", "6.99", 1), ErrFormat},
		{Bank, strings.Replace(bankBody, "699.3", "<a>699.3</a>", 1), ErrFormat},
		{Bank, strings.Replace(bankBody, "09:17:03", "09:20:41", 1), ErrFormat},
		{Bank, bankBody + bankBody, ErrFormat},
	} {
		if _, err := Parse(tc.src, tc.body, day); !errors.Is(err, tc.want) {
			t.Errorf("got %v want %v", err, tc.want)
		}
	}
}

func TestCompactUSDReport(t *testing.T) {
	day := time.Date(2026, 12, 16, 12, 10, 0, 0, china)
	when := time.Date(2026, 12, 16, 9, 15, 0, 0, china)
	diff := int64(-5)
	current := map[Source]Quote{
		Mid:  {Source: Mid, Published: when, Points: 70005, Change: &diff},
		Bank: {Source: Bank, Published: time.Date(2026, 12, 16, 12, 7, 31, 0, china), Points: 70056},
	}
	prev := map[Source]Quote{
		Mid:  {Source: Mid, Published: when.AddDate(0, 0, -1), Points: 70010},
		Bank: {Source: Bank, Published: when.AddDate(0, 0, -1), Points: 70000},
	}
	got := Report(day, current, prev)
	want := `今日汇率（2026-12-16）

【中间价】（中国货币网，12月16日9:15发布）
1美元兑7.0005元人民币。比昨天低0.0005元，美元贬值。

【买入价】（中国银行现汇，12月16日12:07:31发布）
1美元兑7.0056元人民币。比昨天高0.0056元，美元升值。

注：中间价是官方参考；用美元换人民币重点看买入价，实际成交以经办银行当笔报价为准。`
	if got != want {
		t.Fatal(got)
	}
	if got = Report(day.AddDate(0, 0, 1), current, prev); !strings.Contains(got, "12月16日12:07:31发布") || strings.Contains(got, "昨天") || !strings.Contains(got, "比12月15日高0.0056元") {
		t.Fatal(got)
	}
}
