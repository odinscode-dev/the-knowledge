package backup

import (
	"sort"
	"time"
)

// Plan decides which backup sets to keep (grandfather-father-son): the newest
// set of each of the last keepDaily days that have one, of the last keepWeekly
// ISO weeks, and of the last keepMonthly months (UTC). The very newest set is
// always kept, whatever the numbers say. Everything else may be deleted.
//
// A "day" here is a day that has a set, not a calendar day: a server that was
// off for a week does not lose its last backups to a gap.
func Plan(times []time.Time, keepDaily, keepWeekly, keepMonthly int) map[time.Time]bool {
	keep := map[time.Time]bool{}
	if len(times) == 0 {
		return keep
	}
	sorted := append([]time.Time(nil), times...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].After(sorted[j]) })
	keep[sorted[0]] = true

	pick := func(limit int, bucket func(time.Time) string) {
		seen := map[string]bool{}
		for _, t := range sorted {
			if len(seen) >= limit {
				return
			}
			b := bucket(t.UTC())
			if !seen[b] {
				seen[b] = true
				keep[t] = true
			}
		}
	}
	pick(keepDaily, func(t time.Time) string { return t.Format("2006-01-02") })
	pick(keepWeekly, func(t time.Time) string {
		y, w := t.ISOWeek()
		return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006") + "-W" + twoDigits(w)
	})
	pick(keepMonthly, func(t time.Time) string { return t.Format("2006-01") })
	return keep
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// NextRun is the next moment at hour:minute after now, in now's location.
func NextRun(now time.Time, hour, minute int) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}
