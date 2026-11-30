package main

import (
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

// A schedule change while a catch-up run is pending keeps the catch-up; without
// one, the next run moves to the new daily time.
func TestAfterScheduleChange(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	sched := backup.Schedule{Hour: 3, Minute: 0, Zone: "UTC", Location: time.UTC, Source: "dashboard"}
	catchUpAt := now.Add(15 * time.Second)

	next, catchUp := afterScheduleChange(now, sched, catchUpAt, true)
	if !next.Equal(catchUpAt) || !catchUp {
		t.Errorf("pending catch-up: got %v %v, want %v true", next, catchUp, catchUpAt)
	}
	next, catchUp = afterScheduleChange(now, sched, catchUpAt, false)
	if want := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC); !next.Equal(want) || catchUp {
		t.Errorf("no catch-up: got %v %v, want %v false", next, catchUp, want)
	}
}
