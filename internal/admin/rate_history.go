package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"wechat-bot/internal/dailyrate"
)

// Only verified numbers and dates, never messages, receipts or group names.
// A quote is evidence of collection, not of successful WeChat delivery.
type usdPrice struct {
	Published         string      `json:"published"`
	Rate              json.Number `json:"rate"`
	PreviousPublished string      `json:"previous_published,omitempty"`
	PreviousRate      json.Number `json:"previous_rate,omitempty"`
}
type usdDay struct {
	Date string    `json:"date"`
	Mid  *usdPrice `json:"mid"`
	Bank *usdPrice `json:"boc_buy"`
}
type usdLedger struct {
	Version int      `json:"version"`
	Days    []usdDay `json:"days"`
}

var usdZone = time.FixedZone("CST", 8*3600)

func rateNumber(v int64) json.Number { return json.Number(fmt.Sprintf("%.4f", float64(v)/1e4)) }
func publication(q dailyrate.Quote) string {
	if q.DateOnly {
		return q.Published.In(usdZone).Format(time.DateOnly)
	}
	return q.Published.In(usdZone).Format(time.RFC3339)
}
func recordedPrice(q, prev dailyrate.Quote) *usdPrice {
	if q.Points == 0 || q.Published.IsZero() {
		return nil
	}
	v := &usdPrice{Published: publication(q), Rate: rateNumber(q.Points)}
	if dailyrate.Comparable(q, prev) {
		v.PreviousPublished = publication(prev)
		v.PreviousRate = rateNumber(prev.Points)
	}
	return v
}
func (m *Manager) usdPath(account, target, id string) string {
	return filepath.Join(m.agent.dir, "usd-history-"+agentID(account, target, id)+".json")
}
func readUSD(path string) (usdLedger, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return usdLedger{Version: 1, Days: []usdDay{}}, nil
	}
	var data usdLedger
	if err != nil || json.Unmarshal(raw, &data) != nil || data.Version != 1 || data.Days == nil {
		return data, errors.New("汇率历史不可读，已保留原件")
	}
	last := ""
	for _, day := range data.Days {
		if _, err := time.Parse(time.DateOnly, day.Date); err != nil || day.Date <= last {
			return data, errors.New("汇率历史日期异常")
		}
		for _, q := range []*usdPrice{day.Mid, day.Bank} {
			if q == nil {
				continue
			}
			if !validRecordedPrice(q.Published, q.Rate, day.Date) || (q.PreviousPublished != "" || q.PreviousRate != "") && (!validRecordedPrice(q.PreviousPublished, q.PreviousRate, day.Date) || q.PreviousPublished >= q.Published) {
				return data, errors.New("汇率历史报价异常")
			}
		}
		last = day.Date
	}
	return data, nil
}
func validRecordedPrice(stamp string, value json.Number, day string) bool {
	v, err := value.Float64()
	if err != nil || !(v >= 1 && v < 100) {
		return false
	}
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		at, err = time.Parse(time.DateOnly, stamp)
	}
	return err == nil && at.In(usdZone).Format(time.DateOnly) <= day
}
func (m *Manager) recordUSD(t agentTask, current, previous map[dailyrate.Source]dailyrate.Quote) error {
	m.rateHistoryMu.Lock()
	defer m.rateHistoryMu.Unlock()
	path := m.usdPath(t.Account, taskDeliveryThread(t), t.ParentID)
	data, err := readUSD(path)
	if err != nil {
		return err
	}
	item := usdDay{Date: t.DailyOccurrence.ScheduledAt.In(usdZone).Format(time.DateOnly),
		Mid:  recordedPrice(current[dailyrate.Mid], previous[dailyrate.Mid]),
		Bank: recordedPrice(current[dailyrate.Bank], previous[dailyrate.Bank])}
	i := sort.Search(len(data.Days), func(i int) bool { return data.Days[i].Date >= item.Date })
	if i < len(data.Days) && data.Days[i].Date == item.Date {
		old := data.Days[i]
		if item.Mid == nil {
			item.Mid = old.Mid
		}
		if item.Bank == nil {
			item.Bank = old.Bank
		}
		data.Days[i] = item
	} else {
		data.Days = append(data.Days, usdDay{})
		copy(data.Days[i+1:], data.Days[i:])
		data.Days[i] = item
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(path, raw)
}

// The range covers all matching days, not only the returned page. Count
// repeated weekend quotes once by publication timestamp.
func priceRange(rows []usdDay, mid bool) any {
	seen := map[string]bool{}
	var first, last, low, high int64
	var start, end string
	for _, r := range rows {
		q := r.Bank
		if mid {
			q = r.Mid
		}
		if q == nil || seen[q.Published] {
			continue
		}
		seen[q.Published] = true
		amount, _ := q.Rate.Float64()
		points := int64(math.Round(amount * 10000))
		if start == "" || q.Published < start {
			start, first = q.Published, points
		}
		if q.Published > end {
			end, last = q.Published, points
		}
		if low == 0 || points < low {
			low = points
		}
		high = max(high, points)
	}
	if len(seen) == 0 {
		return nil
	}
	return map[string]any{"publications": len(seen), "first_published": start, "last_published": end, "first": rateNumber(first), "last": rateNumber(last), "min": rateNumber(low), "max": rateNumber(high), "change": rateNumber(last - first)}
}

// Separate read action: only the current destination can query its public
// numbers. Even the owner cannot select another thread or a filesystem path.
func (p *permittedTools) usdHistory(from, to string, offset, limit int) (string, error) {
	for _, d := range []string{from, to} {
		if _, err := time.Parse(time.DateOnly, d); d != "" && err != nil {
			return "", toolInputError("请使用 YYYY-MM-DD 日期")
		}
	}
	if offset < 0 || limit < 0 || to != "" && from > to {
		return "", toolInputError("请核对日期或分页范围")
	}
	if limit == 0 {
		limit = 7
	}
	m := p.manager
	rows := []usdDay{}
	for _, t := range m.agent.active(p.trace.Account, "") {
		if t.Reminder == nil || t.Reminder.Workflow != usdWorkflow || t.State != "waiting" || !t.OwnerRequested {
			continue
		}
		target, _ := reminderDelivery(t, nil)
		if target == "" || target != p.trace.Thread {
			continue
		}
		data, err := readUSD(m.usdPath(t.Account, target, t.ID))
		if err != nil {
			return "", toolInputError("本会话汇率历史暂不可读")
		}
		for _, day := range data.Days {
			if day.Date >= from && (to == "" || day.Date <= to) {
				rows = append(rows, day)
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Date > rows[j].Date })
	start := min(offset, len(rows))
	end := start + min(limit, len(rows)-start)
	out := map[string]any{"unit": "人民币元/美元", "note": "本会话采集记录，非实时牌价。mid 中国货币网中间价，boc_buy 中国银行现汇买入价。按发布时间区分沿用报价，空值为缺失。", "total": len(rows), "days": rows[start:end], "has_more": end < len(rows)}
	out["summary"] = map[string]any{"mid": priceRange(rows, true), "boc_buy": priceRange(rows, false)}
	if end < len(rows) {
		out["next_offset"] = end
	}
	b, err := json.Marshal(out)
	return string(b), err
}
