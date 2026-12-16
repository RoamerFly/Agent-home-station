// Package dailyrate interprets official USD/CNY snapshots. It has no network,
// model, storage or delivery access.
package dailyrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Source string

const (
	Mid  Source = "https://www.chinamoney.com.cn/r/cms/www/chinamoney/data/fx/ccpr.json"
	Bank Source = "https://www.boc.cn/sourcedb/whpj/"
)

var (
	china     = time.FixedZone("UTC+8", 8*3600)
	ErrFormat = errors.New("unrecognized rate data")
	ErrDate   = errors.New("rate outside publication window")
	decimal   = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]+)?$`)
	table     = regexp.MustCompile(`(?is)<table\b[^>]*\bid\s*=\s*["']priceTable["'][^>]*>(.*?)</table>`)
	rows      = regexp.MustCompile(`(?is)<tr\b[^>]*>(.*?)</tr>`)
	headers   = regexp.MustCompile(`(?is)<th\b[^>]*>\s*([^<>]*?)\s*</th>`)
	cells     = regexp.MustCompile(`(?is)<td\b[^>]*>\s*([^<>]*?)\s*</td>`)
)

// Points is yuan per USD in ten-thousandths. Convert the bank's per-100 quote once.
type Quote struct {
	Source             Source
	Published          time.Time
	Points             int64
	Change             *int64
	DateOnly           bool
	PreviousTradingDay string
}

func units(raw string, places int) (int64, error) {
	if !decimal.MatchString(raw) {
		return 0, ErrFormat
	}
	whole, fraction, _ := strings.Cut(raw, ".")
	fraction = strings.TrimRight(fraction, "0")
	if len(fraction) > places {
		return 0, ErrFormat
	}
	n, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", places-len(fraction)), 10, 64)
	if err != nil || n <= 0 {
		return 0, ErrFormat
	}
	return n, nil
}

func parseMid(body string) (Quote, error) {
	var d struct {
		Head struct {
			Code string `json:"rep_code"`
		}
		Data    struct{ LastDate string }
		Records []struct {
			VrtEName, VrtName, Price string
			BPDouble                 *float64
			IsShowBp                 bool
		}
	}
	if json.Unmarshal([]byte(body), &d) != nil || d.Head.Code != "200" {
		return Quote{}, ErrFormat
	}
	when, err := time.ParseInLocation("2006-01-02 15:04", d.Data.LastDate, china)
	if err != nil {
		return Quote{}, ErrFormat
	}
	q := Quote{Source: Mid, Published: when}
	for _, r := range d.Records {
		if r.VrtEName != "USD/CNY" {
			continue
		}
		if q.Points != 0 || r.VrtName != "美元/人民币" {
			return Quote{}, ErrFormat
		}
		q.Points, err = units(r.Price, 4)
		if err != nil {
			return Quote{}, err
		}
		if r.BPDouble != nil && r.IsShowBp {
			change := int64(*r.BPDouble)
			if float64(change) == *r.BPDouble {
				q.Change = &change
			}
		}
	}
	if q.Points == 0 {
		return Quote{}, ErrFormat
	}
	return q, nil
}

func parseBank(body string) (Quote, error) {
	matches := table.FindAllStringSubmatch(body, 2)
	if len(matches) != 1 {
		return Quote{}, ErrFormat
	}
	trs := rows.FindAllStringSubmatch(matches[0][1], -1)
	if len(trs) < 2 {
		return Quote{}, ErrFormat
	}
	h := headers.FindAllStringSubmatch(trs[0][1], -1)
	if len(h) != 8 || h[0][1] != "货币名称" || h[1][1] != "现汇买入价" || h[6][1] != "发布日期" || h[7][1] != "发布时间" {
		return Quote{}, ErrFormat
	}
	q := Quote{Source: Bank}
	for _, row := range trs[1:] {
		c := cells.FindAllStringSubmatch(row[1], -1)
		if len(c) == 0 || c[0][1] != "美元" {
			continue
		}
		if q.Points != 0 || len(c) != len(h) || len(c) != strings.Count(strings.ToLower(row[1]), "<td") {
			return Quote{}, ErrFormat
		}
		var err error
		q.Points, err = units(c[1][1], 2)
		if err != nil {
			return Quote{}, err
		}
		stamp := c[6][1]
		if len(stamp) == 10 {
			stamp += " " + c[7][1]
		}
		q.Published, err = time.ParseInLocation("2006/01/02 15:04:05", stamp, china)
		if err != nil || q.Published.Format("15:04:05") != c[7][1] {
			return Quote{}, ErrFormat
		}
	}
	if q.Points == 0 {
		return Quote{}, ErrFormat
	}
	return q, nil
}

func date(t time.Time) string { return t.In(china).Format(time.DateOnly) }

// Parse checks the snapshot against its capture time, including when replayed.
func Parse(source Source, body string, fetched time.Time) (Quote, error) {
	var q Quote
	var err error
	switch source {
	case Mid:
		q, err = parseMid(body)
	case Bank, BankIndex:
		q, err = parseBank(body)
	default:
		return Quote{}, ErrFormat
	}
	if err != nil {
		return Quote{}, err
	}
	if q.Points < 10000 || q.Points >= 1000000 {
		return Quote{}, ErrFormat
	}
	if date(q.Published) != date(fetched) || q.Published.After(fetched.Add(5*time.Minute)) {
		return Quote{}, ErrDate
	}
	return q, nil
}

func PreviousDay(source Source, day time.Time) time.Time {
	prev := day.In(china).AddDate(0, 0, -1)
	if source == Mid && day.In(china).Weekday() == time.Monday {
		prev = prev.AddDate(0, 0, -2)
	}
	return prev
}

func Comparable(q, prev Quote) bool {
	expected := date(PreviousDay(q.Source, q.Published))
	if q.Source == Mid && q.PreviousTradingDay != "" {
		expected = q.PreviousTradingDay
	}
	return prev.Points >= 10000 && prev.Points < 1000000 && prev.Source == q.Source && date(prev.Published) == expected && prev.Published.Before(q.Published) && (q.Source == Bank || q.Change != nil && *q.Change == q.Points-prev.Points)
}

func comparison(q, prev Quote) string {
	diff := q.Points - prev.Points
	if !Comparable(q, prev) {
		return "暂无法对比"
	}
	label := "较前一日"
	if q.Source == Mid {
		label = "较上一交易日"
	}
	if diff == 0 {
		return label + "持平（0 点，0.00%）"
	}
	sign, direction := "+", "贬值"
	if diff < 0 {
		sign, direction = "-", "升值"
		diff = -diff
	}
	pct := (diff*10000 + prev.Points/2) / prev.Points
	return fmt.Sprintf("%s%s%d 点（%s%d.%02d%%），人民币%s", label, sign, diff, sign, pct/100, pct%100, direction)
}

func Report(day time.Time, now, previous map[Source]Quote) string {
	parts := []string{"今日汇率（" + date(day) + "）"}
	for _, src := range []Source{Mid, Bank} {
		q := now[src]
		title, provider := "【中间价】", "央行授权中国外汇交易中心 "
		if src == Bank {
			title, provider = "【中国银行现汇买入价】", ""
		}
		if q.Source != src || q.Points <= 0 || date(q.Published) != date(day) {
			parts = append(parts, title+"当日数据暂无法核对")
			continue
		}
		stamp := q.Published.In(china).Format("15:04")
		action := " 发布"
		if q.DateOnly {
			stamp = "历史数据"
			action = "（当日）"
		}
		if src == Bank {
			action = " 更新"
		}
		parts = append(parts, fmt.Sprintf("%s%s%s%s\n1美元兑换%d.%04d元人民币，%s", title, provider, stamp, action, q.Points/10000, q.Points%10000, comparison(q, previous[src])))
	}
	return strings.Join(parts, "\n\n") + "\n\n数字变大表示人民币贬值，变小表示升值。中间价是官方参考，卖美元给银行看现汇买入价，实际成交以经办银行当笔报价为准。"
}
