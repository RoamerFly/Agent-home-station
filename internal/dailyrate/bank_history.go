package dailyrate

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

// The bank publishes numbered snapshots newest first. Only accept numeric
// page metadata, never a link (or executable script) supplied by a page.
var pagination = regexp.MustCompile(`\bcreatePageHTML\(\s*([0-9]+)\s*,\s*([0-9]+)\s*,\s*"index"\s*,\s*"html"\s*\)`)

func bankPages(body string, page int) (int, bool) {
	m := pagination.FindAllStringSubmatch(body, 2)
	if len(m) != 1 {
		return 0, false
	}
	count, err := strconv.Atoi(m[0][1])
	if err != nil || count <= page || m[0][2] != strconv.Itoa(page) {
		return 0, false
	}
	return count, true
}

func BankPage(page int) Source {
	return Source(fmt.Sprintf("%sindex_%d.html", Bank, page))
}

// BankHistory finds the newest quote available by the previous day's scheduled
// time. Check the oldest page first so a short rolling window costs one GET.
// Adjacent pages can repeat the same quote. Reject inconsistent pagination.
func BankHistory(latest Quote, scheduled time.Time, read func(Source) (string, time.Time, error)) (Quote, error) {
	if latest.Source != Bank || latest.Pages < 2 {
		return Quote{}, ErrFormat
	}
	scheduled = scheduled.In(china)
	prev := PreviousDay(Bank, latest.Published)
	cutoff := time.Date(prev.Year(), prev.Month(), prev.Day(), scheduled.Hour(), scheduled.Minute(), scheduled.Second(), 0, china)
	lo, hi := 0, latest.Pages-1
	newer, older := latest, Quote{}
	for page := hi; ; page = lo + (hi-lo)/2 {
		body, at, err := read(BankPage(page))
		if err != nil {
			return Quote{}, err
		}
		if count, ok := bankPages(body, page); !ok || count != latest.Pages {
			return Quote{}, ErrFormat
		}
		q, err := Parse(Bank, body, at)
		if err != nil {
			return Quote{}, err
		}
		if q.Published.After(newer.Published) || q.Published.Before(older.Published) ||
			(q.Published.Equal(newer.Published) && q.Points != newer.Points) ||
			(q.Published.Equal(older.Published) && q.Points != older.Points) {
			return Quote{}, ErrFormat
		}
		if q.Published.After(cutoff) {
			if page == hi {
				return Quote{}, ErrDate
			}
			newer, lo = q, page
		} else {
			older, hi = q, page
		}
		if hi-lo <= 1 {
			if !Comparable(latest, older) {
				return Quote{}, ErrDate
			}
			return older, nil
		}
	}
}
