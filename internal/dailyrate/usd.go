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
	Pages              int `json:"-"`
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

// Parse accepts a dated last publication during breaks. Report must display
// its actual date and the workflow checks stale fixing data against History.
func Parse(source Source, body string, fetched time.Time) (Quote, error) {
	var q Quote
	var err error
	switch source {
	case Mid:
		q, err = parseMid(body)
	case Bank, BankIndex:
		q, err = parseBank(body)
		q.Pages, _ = bankPages(body, 0)
	default:
		return Quote{}, ErrFormat
	}
	if err != nil {
		return Quote{}, err
	}
	if q.Points < 10000 || q.Points >= 1000000 {
		return Quote{}, ErrFormat
	}
	if date(q.Published) > date(fetched) || q.Published.After(fetched.Add(5*time.Minute)) {
		return Quote{}, ErrDate
	}
	return q, nil
}

func SameDay(a, b time.Time) bool { return date(a) == date(b) }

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

func price(points int64) string {
	return fmt.Sprintf("%d.%04d", points/10000, points%10000)
}

func reportDate(day, published time.Time) string {
	layout := "1月2日"
	if published.In(china).Year() != day.In(china).Year() {
		layout = "2006年" + layout
	}
	return published.In(china).Format(layout)
}

func comparison(day time.Time, q, prev Quote) string {
	if !Comparable(q, prev) {
		if q.Source == Bank {
			return "前一天的牌价未核实，暂无法对比。"
		}
		return "上一交易日的中间价未核实，暂无法对比。"
	}
	basis := reportDate(day, prev.Published)
	if SameDay(day, q.Published) && SameDay(day.In(china).AddDate(0, 0, -1), prev.Published) {
		basis = "昨天"
	}
	diff := q.Points - prev.Points
	if diff == 0 {
		return "与" + basis + "持平。"
	}
	move, change := "高", "升值"
	if diff < 0 {
		move, change, diff = "低", "贬值", -diff
	}
	return "比" + basis + move + price(diff) + "元，美元" + change + "。"
}

func Report(day time.Time, now, previous map[Source]Quote) string {
	day = day.In(china)
	parts := []string{"今日汇率（" + date(day) + "）"}
	for _, src := range []Source{Mid, Bank} {
		q := now[src]
		title := "【中间价】"
		if src == Bank {
			title = "【中国银行现汇买入价】"
		}
		if q.Source != src || q.Points <= 0 || q.Published.IsZero() || date(q.Published) > date(day) {
			parts = append(parts, title+"当日数据暂无法核对。")
			continue
		}
		when := q.Published.In(china)
		stamp := reportDate(day, when)
		if src == Bank {
			stamp += when.Format("15:04:05") + "牌价"
		} else {
			if !q.DateOnly {
				stamp += strings.TrimPrefix(when.Format("15:04"), "0")
			}
			stamp = "中国货币网，" + stamp + "发布"
		}
		note := ""
		if !SameDay(day, when) {
			note = "今天暂未查到新报价，沿用最近一期。"
			if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
				note = "周末暂无新报价，沿用最近一期。"
			}
		}
		parts = append(parts, title+"（"+stamp+"）\n"+note+"1美元兑"+price(q.Points)+"元人民币。"+comparison(day, q, previous[src]))
	}
	return strings.Join(parts, "\n\n") + "\n\n判断口径：数字变大是美元升值，数字变小是美元贬值。中间价是官方参考，把美元换成人民币看银行的现汇买入价，实际成交以经办银行当笔报价为准。"
}
