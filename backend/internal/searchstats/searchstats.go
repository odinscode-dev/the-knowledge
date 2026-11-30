// Package searchstats keeps the anonymous per-day counter of search terms
// behind the admin dashboard's "most searched" tile.
// It is not derived from the per-user search history: that keeps only each
// person's last 8 distinct terms and has no frequency counter, so a top-terms
// list taken from it would be skewed (see migration 0027). Nothing here knows
// who searched — only what, and through which channel: the web interface or an
// agent over MCP, counted apart because an agent's sentences would otherwise
// drown what people search for (migration 0031). Next to the counter it
// keeps the quality of every search's best hit, as anonymous (quality.go).
package searchstats

import (
	"context"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// The channels a search can come through.
const (
	ChannelWeb = "web"
	ChannelMCP = "mcp"
)

// ValidChannel reports whether c is a channel the counter knows.
func ValidChannel(c string) bool { return c == ChannelWeb || c == ChannelMCP }

// MaxTermLength bounds a stored term (migration 0027's check). Longer queries —
// typically an agent's full sentence — are cut at a rune boundary.
const MaxTermLength = 120

// RetentionDays is how long a daily counter row is kept. The dashboard shows at
// most 365 days; the margin keeps a full window intact whatever time of day the
// clean-up runs.
const RetentionDays = 400

// NormalizeTerm masks secrets (MaskSecrets) and folds case and whitespace
// so "Soil  Mix" and "soil mix" count as one term. Masking comes first, so a key
// is never cut in half by the length limit. Returns "" when nothing is left to
// count.
func NormalizeTerm(query string) string {
	term := strings.ToLower(strings.Join(strings.Fields(MaskSecrets(query)), " "))
	if utf8.RuneCountInString(term) > MaxTermLength {
		term = strings.TrimSpace(string([]rune(term)[:MaxTermLength]))
	}
	return term
}

// Record counts one search through channel for today (UTC). A query that
// normalizes to nothing is not counted.
func Record(ctx context.Context, database *db.DB, channel, query string) error {
	term := NormalizeTerm(query)
	if term == "" {
		return nil
	}
	_, err := database.Pool().Exec(ctx, `
		insert into auth_admin.search_term_daily (day, term, channel, searches)
		values ((now() at time zone 'utc')::date, $1, $2, 1)
		on conflict (day, term, channel) do update set searches = auth_admin.search_term_daily.searches + 1
	`, term, channel)
	return err
}

// Prune deletes the counter rows and the search quality rows older than
// keepDays days (today included) and returns how many went.
func Prune(ctx context.Context, database *db.DB, keepDays int) (int64, error) {
	var deleted int64
	for _, table := range []string{"auth_admin.search_term_daily", "auth_admin.search_quality"} {
		tag, err := database.Pool().Exec(ctx, `
			delete from `+table+`
			where day <= (now() at time zone 'utc')::date - $1::int
		`, keepDays)
		if err != nil {
			return deleted, err
		}
		deleted += tag.RowsAffected()
	}
	return deleted, nil
}

// RunRetention prunes at start and then once a day until ctx ends. A failure is
// logged and tried again the next day; it never stops the server.
func RunRetention(ctx context.Context, database *db.DB, logger *slog.Logger) {
	prune := func() {
		n, err := Prune(ctx, database, RetentionDays)
		switch {
		case err != nil:
			logger.Error("search stats retention failed", "err", err)
		case n > 0:
			logger.Info("search stats retention", "deleted_rows", n, "keep_days", RetentionDays)
		}
	}
	prune()
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			prune()
		}
	}
}

// TermCount is one term and how often it was searched in the window.
type TermCount struct {
	Term     string `json:"term"`
	Searches int    `json:"searches"`
}

// DayCount is one calendar day (UTC, YYYY-MM-DD) and the searches on it, in
// total and per channel.
type DayCount struct {
	Day      string `json:"day"`
	Searches int    `json:"searches"`
	Web      int    `json:"web"`
	MCP      int    `json:"mcp"`
}

// ChannelCounts are the searches of the window per channel, whatever channel
// the term list is filtered to.
type ChannelCounts struct {
	Web int `json:"web"`
	MCP int `json:"mcp"`
}

// Stats summarizes a window of days.
type Stats struct {
	Days int `json:"days"`
	// Channel is what TotalSearches, DistinctTerms and Top are limited to: ""
	// (all channels), web or mcp.
	Channel       string        `json:"channel"`
	TotalSearches int           `json:"total_searches"`
	DistinctTerms int           `json:"distinct_terms"`
	ByChannel     ChannelCounts `json:"by_channel"`
	Top           []TermCount   `json:"top"`
	// Daily has one entry for every day of the window, oldest first, with 0 for
	// days nothing was searched — so a chart needs no gap handling.
	Daily []DayCount `json:"daily"`
}

// window selects the last n days including today (UTC).
const window = `day > (now() at time zone 'utc')::date - $1::int`

// channelFilter limits to the channel in $2, "" meaning all of them.
const channelFilter = `($2::text = '' or channel = $2::text)`

// Summary returns the totals and the limit most frequent terms of the last
// days days (today included), ties broken alphabetically. channel limits the
// totals and the term list to one channel ("" = all); ByChannel and Daily always
// carry both.
func Summary(ctx context.Context, database *db.DB, days, limit int, channel string) (Stats, error) {
	stats := Stats{Days: days, Channel: channel, Top: []TermCount{}, Daily: []DayCount{}}
	if err := database.Pool().QueryRow(ctx, `
		select coalesce(sum(searches), 0)::int, count(distinct term)::int
		from auth_admin.search_term_daily where `+window+` and `+channelFilter, days, channel,
	).Scan(&stats.TotalSearches, &stats.DistinctTerms); err != nil {
		return Stats{}, err
	}
	if err := database.Pool().QueryRow(ctx, `
		select coalesce(sum(searches) filter (where channel = 'web'), 0)::int,
		       coalesce(sum(searches) filter (where channel = 'mcp'), 0)::int
		from auth_admin.search_term_daily where `+window, days,
	).Scan(&stats.ByChannel.Web, &stats.ByChannel.MCP); err != nil {
		return Stats{}, err
	}
	rows, err := database.Pool().Query(ctx, `
		select term, sum(searches)::int as n
		from auth_admin.search_term_daily where `+window+` and `+channelFilter+`
		group by term
		order by n desc, term
		limit $3
	`, days, channel, limit)
	if err != nil {
		return Stats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var t TermCount
		if err := rows.Scan(&t.Term, &t.Searches); err != nil {
			return Stats{}, err
		}
		stats.Top = append(stats.Top, t)
	}
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}
	rows.Close()

	daily, err := database.Pool().Query(ctx, `
		select to_char(d, 'YYYY-MM-DD'),
		       coalesce(sum(s.searches) filter (where s.channel = 'web'), 0)::int,
		       coalesce(sum(s.searches) filter (where s.channel = 'mcp'), 0)::int
		from generate_series(
			(now() at time zone 'utc')::date - ($1::int - 1),
			(now() at time zone 'utc')::date,
			interval '1 day') as d
		left join auth_admin.search_term_daily s on s.day = d::date
		group by d order by d
	`, days)
	if err != nil {
		return Stats{}, err
	}
	defer daily.Close()
	for daily.Next() {
		var c DayCount
		if err := daily.Scan(&c.Day, &c.Web, &c.MCP); err != nil {
			return Stats{}, err
		}
		c.Searches = c.Web + c.MCP
		stats.Daily = append(stats.Daily, c)
	}
	return stats, daily.Err()
}
