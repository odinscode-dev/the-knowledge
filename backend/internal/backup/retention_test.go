package backup

import (
	"testing"
	"time"
)

func day(y int, m time.Month, d, h int) time.Time {
	return time.Date(y, m, d, h, 0, 0, 0, time.UTC)
}

func TestPlan_IsBoundedAndKeepsTheRecentDays(t *testing.T) {
	var sets []time.Time
	// One set per day for 60 days ending 2026-09-29.
	for i := 0; i < 60; i++ {
		sets = append(sets, day(2026, 9, 29, 3).AddDate(0, 0, -i))
	}
	keep := Plan(sets, 7, 4, 6)

	for i := 0; i < 7; i++ {
		if !keep[day(2026, 9, 29, 3).AddDate(0, 0, -i)] {
			t.Errorf("one of the last 7 days (%d back) was dropped", i)
		}
	}
	// 7 daily + at most 4 weekly + at most 6 monthly; overlaps collapse.
	if len(keep) < 7 || len(keep) > 17 {
		t.Errorf("kept %d of 60, want between 7 and 17", len(keep))
	}
}

func TestPlan_ExactSelection(t *testing.T) {
	// Mon 2026-09-14 .. Tue 2026-09-29, one set each day at 03:00.
	// ISO weeks: W38 = 14..20, W39 = 21..27, W40 = 28..(Oct 4).
	var sets []time.Time
	for d := 14; d <= 29; d++ {
		sets = append(sets, day(2026, 9, d, 3))
	}
	keep := Plan(sets, 3, 3, 1)

	want := map[int]bool{
		29: true, 28: true, 27: true, // the last 3 days with a set
		// weekly, newest of each of the last 3 weeks: W40 -> 29th, W39 -> 27th,
		// W38 -> 20th
		20: true,
		// monthly, newest of 2026-09: the 29th, already kept
	}
	for d := 14; d <= 29; d++ {
		if got := keep[day(2026, 9, d, 3)]; got != want[d] {
			t.Errorf("2026-09-%02d kept=%v, want %v", d, got, want[d])
		}
	}
}
func TestPlan_NewestSetIsAlwaysKept(t *testing.T) {
	keep := Plan([]time.Time{day(2026, 1, 1, 3)}, 1, 0, 0)
	if !keep[day(2026, 1, 1, 3)] {
		t.Error("the only set must be kept")
	}
	if got := Plan(nil, 7, 4, 6); len(got) != 0 {
		t.Errorf("no sets, nothing to keep, got %v", got)
	}
}

func TestPlan_GapsDoNotCostBackups(t *testing.T) {
	// The server was off for three weeks: the two sets before the gap are still
	// among the last 2 days that HAVE a set.
	sets := []time.Time{day(2026, 9, 29, 3), day(2026, 9, 5, 3), day(2026, 9, 4, 3), day(2026, 9, 3, 3)}
	keep := Plan(sets, 3, 0, 0)
	for _, s := range sets[:3] {
		if !keep[s] {
			t.Errorf("%v must be kept", s)
		}
	}
	if keep[sets[3]] {
		t.Errorf("the 4th distinct day must go with keepDaily=3")
	}
}

func TestNextRun(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 9, 29, 2, 0, 0, 0, loc)
	if got := NextRun(now, 3, 0); !got.Equal(time.Date(2026, 9, 29, 3, 0, 0, 0, loc)) {
		t.Errorf("before the time today: %v", got)
	}
	now = time.Date(2026, 9, 29, 3, 0, 0, 0, loc)
	if got := NextRun(now, 3, 0); !got.Equal(time.Date(2026, 9, 30, 3, 0, 0, 0, loc)) {
		t.Errorf("exactly at the time must schedule tomorrow, got %v", got)
	}
	now = time.Date(2026, 9, 29, 23, 30, 0, 0, loc)
	if got := NextRun(now, 3, 15); !got.Equal(time.Date(2026, 9, 30, 3, 15, 0, 0, loc)) {
		t.Errorf("after the time today: %v", got)
	}
}
