package dailyrate

import (
	"encoding/json"
	"time"
)

const (
	MidHistory Source = "https://www.chinamoney.com.cn/ags/ms/cm-u-bk-ccpr/CcprHisNew?currency=USD/CNY&pageNum=1&pageSize=10"
	BankIndex  Source = "https://www.boc.cn/sourcedb/whpj/index.html"
)

// History is restricted to page one, one currency and descending dates.
// An adjacent published row, not a weekday guess, supplies the trading day.
func History(body string, fetched time.Time) (Quote, Quote, error) {
	var d struct {
		Head struct {
			Code string `json:"rep_code"`
		}
		Data struct {
			Currency, EndDate string
			PageNum           int
			SearchList        []string
		}
		Records []struct {
			Date   string
			Values []string
		}
	}
	if json.Unmarshal([]byte(body), &d) != nil || d.Head.Code != "200" || d.Data.Currency != "USD/CNY" ||
		d.Data.PageNum != 1 || len(d.Data.SearchList) != 1 || d.Data.SearchList[0] != "USD/CNY" || len(d.Records) < 2 {
		return Quote{}, Quote{}, ErrFormat
	}
	if d.Data.EndDate != date(fetched) || d.Records[0].Date != date(fetched) {
		return Quote{}, Quote{}, ErrDate
	}
	var quotes [2]Quote
	for i, row := range d.Records[:2] {
		when, err := time.ParseInLocation(time.DateOnly, row.Date, china)
		if err != nil || len(row.Values) != 1 || (i > 0 && !when.Before(quotes[i-1].Published)) {
			return Quote{}, Quote{}, ErrFormat
		}
		points, err := units(row.Values[0], 4)
		if err != nil || points < 10000 || points >= 1000000 {
			return Quote{}, Quote{}, ErrFormat
		}
		quotes[i] = Quote{Source: Mid, Published: when, Points: points, DateOnly: true}
	}
	diff := quotes[0].Points - quotes[1].Points
	quotes[0].Change = &diff
	quotes[0].PreviousTradingDay = d.Records[1].Date
	return quotes[0], quotes[1], nil
}

// Keep the timestamp from the intraday feed when the series corroborates it.
// Conflicts invalidate the comparison, never overwrite a current quote.
func Corroborate(q, series, prev Quote) (Quote, Quote) {
	if series.Source != Mid || prev.Source != Mid || q.Source != Mid || q.Points != series.Points ||
		date(q.Published) != date(series.Published) || series.PreviousTradingDay != date(prev.Published) ||
		series.Change == nil || (q.Change != nil && *q.Change != *series.Change) {
		return q, Quote{}
	}
	q.Change = series.Change
	q.PreviousTradingDay = series.PreviousTradingDay
	return q, prev
}
