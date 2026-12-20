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

func comparison(q, prev Quote) string {
	if !Comparable(q, prev) {
		if q.Source == Bank {
			return "未查到前一日可核实的现汇买入价，暂无法对比。"
		}
		return "未能核实上一交易日的中间价，暂无法对比。"
	}
	label, stamp := "较上一交易日", "1月2日"
	if q.Published.In(china).Year() != prev.Published.In(china).Year() {
		stamp = "2006年" + stamp
	}
	if q.Source == Bank {
		label, stamp = "较前一日同一口径", stamp+" 15:04"
	}
	basis := fmt.Sprintf("%s（%s %s）", label, prev.Published.In(china).Format(stamp), price(prev.Points))
	diff := q.Points - prev.Points
	if diff == 0 {
		return basis + "持平，变动 0.00%，人民币汇率不变。"
	}
	move, sign, direction := "上涨", "+", "贬值"
	if diff < 0 {
		move, sign, direction = "下跌", "-", "升值"
		diff = -diff
	}
	amount, digits := fmt.Sprintf("%d个基点", diff), 3
	if q.Source == Bank {
		amount, digits = price(diff)+"元", 2
	}
	// Keep small moves visible even when rounding to two decimals gives zero.
	scale := int64(100)
	if digits == 2 && diff*100*scale*2 < prev.Points {
		digits++
	}
	if digits == 3 {
		scale = 1000
	}
	pct := (diff*100*scale + prev.Points/2) / prev.Points
	change := fmt.Sprintf("%s%d.%0*d%%", sign, pct/scale, digits, pct%scale)
	if pct == 0 {
		change = "变动幅度不足0.001%"
	}
	if diff*200 < prev.Points {
		direction = "小幅" + direction
	}
	return fmt.Sprintf("%s%s%s，%s，人民币%s。", basis, move, amount, change, direction)
}

func Report(day time.Time, now, previous map[Source]Quote) string {
	day = day.In(china)
	parts := []string{"今日汇率（" + date(day) + "）"}
	for _, src := range []Source{Mid, Bank} {
		q := now[src]
		title, provider, action := "【中间价】", "央行授权中国外汇交易中心 ", " 发布"
		if src == Bank {
			title, provider, action = "【中国银行现汇买入价】", "", " 更新"
		}
		if q.Source != src || q.Points <= 0 || q.Published.IsZero() || date(q.Published) > date(day) {
			parts = append(parts, title+"当日数据暂无法核对")
			continue
		}
		stamp := q.Published.In(china).Format("15:04")
		if date(q.Published) < date(day) {
			reason := "暂未查到今日新报价"
			if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
				reason = "今日为周末，" + reason
			} else if src == Mid {
				reason = "暂未查到今日新中间价，可能遇节假日或发布延迟"
			}
			title += reason + "。以下为最近一期。\n"
			stamp = date(q.Published) + " " + stamp
		}
		if q.DateOnly {
			stamp, action = date(q.Published), " 公布（历史记录）"
		}
		parts = append(parts, fmt.Sprintf("%s%s%s%s\n1美元兑换%s元人民币\n%s", title, provider, stamp, action, price(q.Points), comparison(q, previous[src])))
	}
	return strings.Join(parts, "\n\n") + "\n\n数字变大代表人民币贬值，变小代表升值。中间价是官方参考价，把美元卖给银行看的是现汇买入价，实际成交以经办银行当笔报价为准。"
}
