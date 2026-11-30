package rlstest

import (
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
)

func resetSearchStats(t *testing.T) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(), `delete from auth_admin.search_term_daily`); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

// TestSearchStats: searches are counted per normalized term, merged across
// spelling variants, and the window and ordering behave (migration 0027).
func TestSearchStats(t *testing.T) {
	requireDB(t)
	resetSearchStats(t)

	for _, q := range []string{"Soil Mix", "soil  mix", "SOIL MIX", "vpd", "vpd", "alganize", "   ", ""} {
		if err := searchstats.Record(ctx(), testDB, searchstats.ChannelWeb, q); err != nil {
			t.Fatalf("record %q: %v", q, err)
		}
	}
	// An old bucket that must fall outside a short window.
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into auth_admin.search_term_daily (day, term, searches)
		values ((now() at time zone 'utc')::date - 10, 'old term', 50)`); err != nil {
		t.Fatalf("seed old: %v", err)
	}

	recent, err := searchstats.Summary(ctx(), testDB, 7, 10, "")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	want := []searchstats.TermCount{{Term: "soil mix", Searches: 3}, {Term: "vpd", Searches: 2}, {Term: "alganize", Searches: 1}}
	if !slices.Equal(recent.Top, want) {
		t.Errorf("top terms = %+v, want %+v", recent.Top, want)
	}
	if recent.TotalSearches != 6 || recent.DistinctTerms != 3 {
		t.Errorf("totals = %d searches / %d distinct, want 6 / 3", recent.TotalSearches, recent.DistinctTerms)
	}

	wide, err := searchstats.Summary(ctx(), testDB, 30, 1, "")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if len(wide.Top) != 1 || wide.Top[0].Term != "old term" || wide.TotalSearches != 56 {
		t.Errorf("30-day window with limit 1 = %+v", wide)
	}

	today, err := searchstats.Summary(ctx(), testDB, 1, 10, "")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if today.TotalSearches != 6 {
		t.Errorf("days=1 must mean today only, got %d searches", today.TotalSearches)
	}
}

// TestSearchStats_channels: web and MCP searches are counted apart (migration
// 0031): the same term in both channels is two counters, the term list and the
// totals follow the channel filter, the per-day and per-channel counts always
// carry both, and rows from before the channel existed are web.
func TestSearchStats_channels(t *testing.T) {
	requireDB(t)
	resetSearchStats(t)

	rec := func(channel, q string, times int) {
		t.Helper()
		for range times {
			if err := searchstats.Record(ctx(), testDB, channel, q); err != nil {
				t.Fatalf("record %s %q: %v", channel, q, err)
			}
		}
	}
	rec(searchstats.ChannelWeb, "vpd", 2)
	rec(searchstats.ChannelMCP, "vpd", 5)
	rec(searchstats.ChannelMCP, "how do I mix soil for seedlings", 1)
	// A row as it was before the column existed: no channel given, the default.
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into auth_admin.search_term_daily (day, term, searches)
		values ((now() at time zone 'utc')::date, 'legacy', 4)`); err != nil {
		t.Fatalf("seed legacy: %v", err)
	}

	all, err := searchstats.Summary(ctx(), testDB, 7, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if all.TotalSearches != 12 || all.ByChannel != (searchstats.ChannelCounts{Web: 6, MCP: 6}) {
		t.Errorf("all = %d total, by channel %+v; want 12 and 6/6", all.TotalSearches, all.ByChannel)
	}
	if all.Top[0] != (searchstats.TermCount{Term: "vpd", Searches: 7}) {
		t.Errorf("all-channel top = %+v", all.Top)
	}

	web, err := searchstats.Summary(ctx(), testDB, 7, 10, searchstats.ChannelWeb)
	if err != nil {
		t.Fatal(err)
	}
	wantWeb := []searchstats.TermCount{{Term: "legacy", Searches: 4}, {Term: "vpd", Searches: 2}}
	if !slices.Equal(web.Top, wantWeb) || web.TotalSearches != 6 || web.DistinctTerms != 2 {
		t.Errorf("web = %+v", web)
	}
	if web.ByChannel != all.ByChannel {
		t.Errorf("the channel totals must not follow the filter: %+v", web.ByChannel)
	}

	mcp, err := searchstats.Summary(ctx(), testDB, 7, 10, searchstats.ChannelMCP)
	if err != nil {
		t.Fatal(err)
	}
	wantMCP := []searchstats.TermCount{{Term: "vpd", Searches: 5}, {Term: "how do i mix soil for seedlings", Searches: 1}}
	if !slices.Equal(mcp.Top, wantMCP) || mcp.TotalSearches != 6 {
		t.Errorf("mcp = %+v", mcp)
	}

	last := all.Daily[len(all.Daily)-1]
	if last.Web != 6 || last.MCP != 6 || last.Searches != 12 {
		t.Errorf("today = %+v, want 6 web + 6 mcp", last)
	}
	if first := all.Daily[0]; first.Searches != 0 || first.Web != 0 || first.MCP != 0 {
		t.Errorf("an empty day must be zero in every column: %+v", first)
	}
}

func TestSearchStats_rejectsAnUnknownChannel(t *testing.T) {
	requireDB(t)
	if err := searchstats.Record(ctx(), testDB, "carrier pigeon", "x"); err == nil {
		t.Error("a channel outside web/mcp must be refused by the table")
	}
}

// TestSearchStats_prune: rows older than the retention are deleted, the rest
// (including a whole 365-day window) stay.
func TestSearchStats_prune(t *testing.T) {
	requireDB(t)
	resetSearchStats(t)
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into auth_admin.search_term_daily (day, term, channel, searches) values
		  ((now() at time zone 'utc')::date,        'today',     'web', 1),
		  ((now() at time zone 'utc')::date - 364,  'oldest shown', 'mcp', 1),
		  ((now() at time zone 'utc')::date - 399,  'last kept', 'web', 1),
		  ((now() at time zone 'utc')::date - 400,  'first gone', 'web', 1),
		  ((now() at time zone 'utc')::date - 900,  'long gone', 'mcp', 1)`); err != nil {
		t.Fatal(err)
	}
	n, err := searchstats.Prune(ctx(), testDB, searchstats.RetentionDays)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("pruned %d rows, want 2", n)
	}
	var kept []string
	rows, err := adminDB.Pool().Query(ctx(), `select term from auth_admin.search_term_daily order by term`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var term string
		if err := rows.Scan(&term); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, term)
	}
	if want := []string{"last kept", "oldest shown", "today"}; !slices.Equal(kept, want) {
		t.Errorf("kept %v, want %v", kept, want)
	}
}
