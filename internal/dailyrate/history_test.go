package dailyrate

import (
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
	if strings.Contains(txt, "00:00") || !strings.Contains(txt, "较上一交易日+1 点") {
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
