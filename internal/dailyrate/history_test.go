package dailyrate

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestOfficialTradingHistory(t *testing.T) {
	const raw = `{"head":{"rep_code":"200"},"data":{"pageNum":1,"endDate":"2026-12-14","currency":"USD/CNY","searchlist":["USD/CNY"]},"records":[{"date":"2026-12-14","values":["7.0001"]},{"date":"2026-12-08","values":["7.0000"]}]}`
	when := time.Date(2026, 12, 14, 9, 20, 0, 0, china)
	q, prev, err := History(raw, when)
	if err != nil || !Comparable(q, prev) {
		t.Fatal(q, prev, err)
	}
	txt := Report(when, map[Source]Quote{Mid: q}, map[Source]Quote{Mid: prev})
	if strings.Contains(txt, "00:00") || !strings.Contains(txt, "比12月8日高0.0001元") {
		t.Fatal(txt)
	}
	first, err := Parse(Mid, midBody, when)
	if err != nil {
		t.Fatal(err)
	}
	actual, basis := Corroborate(first, q, prev)
	if !Comparable(actual, basis) || actual.DateOnly {
		t.Fatal(actual, basis)
	}
	first.Points++
	if _, incorrect := Corroborate(first, q, prev); incorrect.Points != 0 {
		t.Fatal("conflicting quote")
	}
	for _, bad := range []string{strings.ReplaceAll(raw, "USD/CNY", "EUR/CNY"), strings.Replace(raw, "2026-12-08", "2026-12-14", 1), strings.Replace(raw, "2026-12-14", "2026-12-12", 1), strings.Replace(raw, "7.0001", "700.01", 1), strings.Replace(raw, "pageNum\":1", "pageNum\":2", 1)} {
		if _, _, err := History(bad, when); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestBreakUsesPublishedPair(t *testing.T) {
	for _, tc := range []struct{ day, latest, previous, reason string }{
		{"2026-12-19", "2026-12-18", "2026-12-17", "周末暂无新报价"},
		{"2026-12-20", "2026-12-18", "2026-12-17", "周末暂无新报价"},
		{"2026-10-06", "2026-09-30", "2026-09-29", "今天暂未查到新报价"},
		{"2026-10-09", "2026-10-09", "2026-09-30", "9月30日"},
		{"2027-01-04", "2027-01-04", "2026-12-31", "2026年12月31日"},
	} {
		day, _ := time.ParseInLocation("2006-01-02 15:04", tc.day+" 09:20", china)
		body := fmt.Sprintf(`{"head":{"rep_code":"200"},"data":{"pageNum":1,"endDate":"%s","currency":"USD/CNY","searchlist":["USD/CNY"]},"records":[{"date":"%s","values":["7.0001"]},{"date":"%s","values":["7.0000"]}]}`, tc.day, tc.latest, tc.previous)
		q, prev, err := History(body, day.UTC())
		if err != nil {
			t.Fatal(err)
		}
		first, err := Parse(Mid, strings.Replace(midBody, "2026-12-14", tc.latest, 1), day)
		if err != nil {
			t.Fatal(err)
		}
		q, prev = Corroborate(first, q, prev)
		got := Report(day, map[Source]Quote{Mid: q}, map[Source]Quote{Mid: prev})
		if !strings.Contains(got, tc.reason) || !strings.Contains(got, "高0.0001元") ||
			(tc.latest != tc.day && !strings.Contains(got, reportDate(day, first.Published)+"9:15发布")) {
			t.Fatal(got)
		}
	}
}

func TestBankHistoryWindow(t *testing.T) {
	day := time.Date(2026, 12, 14, 9, 20, 0, 0, china)
	body := func(page int, stamp string) string {
		b := strings.ReplaceAll(bankBody, "09:17:03", stamp[11:])
		return strings.ReplaceAll(b, "2026/12/14", stamp[:10]) + fmt.Sprintf(`createPageHTML(6, %d, "index", "html");`, page)
	}
	current, err := Parse(Bank, body(0, "2026/12/14 05:00:00"), day)
	if err != nil || current.Pages != 6 {
		t.Fatal(current, err)
	}
	for _, mode := range []string{"ok", "too_new", "too_old", "wrong_page", "out_of_order", "no_access"} {
		calls := 0
		prev, err := BankHistory(current, day.UTC(), func(src Source) (string, time.Time, error) {
			calls++
			if mode == "no_access" {
				return "", day, ErrFormat
			}
			for i, stamp := range []string{"", "2026/12/14 00:00:00", "2026/12/13 10:30:00", "2026/12/13 06:25:44", "2026/12/13 06:25:44", "2026/12/13 02:49:45"} {
				if src != BankPage(i) {
					continue
				}
				switch mode {
				case "too_new":
					stamp = "2026/12/13 09:20:01"
				case "too_old":
					stamp = "2026/12/12 09:20:00"
				case "out_of_order":
					if i == 2 {
						stamp = "2026/12/13 01:55:00"
					}
				case "wrong_page":
					i = 0
				}
				return body(i, stamp), day, nil
			}
			t.Fatal(src)
			return "", day, nil
		})
		if (err == nil) != (mode == "ok") || (err == nil && prev.Published.Format("15:04:05") != "06:25:44") || (mode == "too_new" && calls != 1) {
			t.Fatal(mode, calls, prev, err)
		}
	}
}
