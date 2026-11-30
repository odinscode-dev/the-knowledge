package rlstest

import (
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/auditstats"
	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
)

func insertAuditAt(t *testing.T, daysAgo int, channel, targetType, action string) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into audit.event (occurred_at, actor_name, target_type, action, channel)
		values (((now() at time zone 'utc')::date - $1::int)::timestamp at time zone 'utc' + interval '10 hours',
		        'tester', $2, $3, nullif($4, ''))`,
		daysAgo, targetType, action, channel); err != nil {
		t.Fatalf("insert audit event: %v", err)
	}
}

// TestAuditStats: counts per origin, per kind and per day, with quiet days
// zero-filled and events outside the window ignored.
func TestAuditStats(t *testing.T) {
	requireDB(t)
	if _, err := adminDB.Pool().Exec(ctx(), `delete from audit.event`); err != nil {
		t.Fatalf("reset: %v", err)
	}
	insertAuditAt(t, 0, "web", "document", "update")
	insertAuditAt(t, 0, "web", "document", "update")
	insertAuditAt(t, 0, "api", "document", "create")
	insertAuditAt(t, 2, "api", "department", "create")
	insertAuditAt(t, 2, "system", "document", "create")
	insertAuditAt(t, 2, "", "document", "delete") // pre-origin row
	insertAuditAt(t, 40, "web", "document", "update")

	s, err := auditstats.Summary(ctx(), testDB, 7)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if s.Total != 5 {
		t.Errorf("total = %d, want 5 (the 40-day-old event is outside, the pre-origin row is not attributable)", s.Total)
	}
	got := map[string]int{}
	for _, c := range s.ByChannel {
		got[c.Channel] = c.Count
	}
	if got["web"] != 2 || got["api"] != 2 || got["system"] != 1 || len(got) != 3 {
		t.Errorf("by channel = %v, want web 2, api 2, system 1 and nothing else", got)
	}
	wantActions := []auditstats.ActionCount{
		{TargetType: "document", Action: "create", Count: 2},
		{TargetType: "document", Action: "update", Count: 2},
		{TargetType: "department", Action: "create", Count: 1},
	}
	if !slices.Equal(s.ByAction, wantActions) {
		t.Errorf("by action (count desc, ties by type then action) = %+v, want %+v", s.ByAction, wantActions)
	}
	if len(s.Daily) != 7 {
		t.Fatalf("daily has %d entries, want one per day of the window (7)", len(s.Daily))
	}
	today, quiet, twoAgo := s.Daily[6], s.Daily[5], s.Daily[4]
	if today.Web != 2 || today.API != 1 || today.Sys != 0 {
		t.Errorf("today = %+v", today)
	}
	if quiet.Web+quiet.API+quiet.Sys != 0 {
		t.Errorf("a quiet day must be zero-filled, got %+v", quiet)
	}
	if twoAgo.API != 1 || twoAgo.Sys != 1 || twoAgo.Web != 0 {
		t.Errorf("two days ago = %+v (api 1, sys 1; the pre-origin row is left out)", twoAgo)
	}
	if s.Daily[0].Day >= s.Daily[6].Day {
		t.Errorf("days must run oldest first: %s .. %s", s.Daily[0].Day, s.Daily[6].Day)
	}
}

// TestSearchStats_DailySeries: the daily search series covers every day of the
// window, oldest first, zero-filled.
func TestSearchStats_DailySeries(t *testing.T) {
	requireDB(t)
	if _, err := adminDB.Pool().Exec(ctx(), `delete from auth_admin.search_term_daily`); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into auth_admin.search_term_daily (day, term, searches) values
		((now() at time zone 'utc')::date, 'a', 3), ((now() at time zone 'utc')::date, 'b', 2),
		((now() at time zone 'utc')::date - 2, 'a', 4)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s, err := searchstats.Summary(ctx(), testDB, 5, 10, "")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if len(s.Daily) != 5 {
		t.Fatalf("daily has %d entries, want 5", len(s.Daily))
	}
	want := []int{0, 0, 4, 0, 5}
	for i, d := range s.Daily {
		if d.Searches != want[i] {
			t.Errorf("day %d (%s) = %d, want %d", i, d.Day, d.Searches, want[i])
		}
	}
}
