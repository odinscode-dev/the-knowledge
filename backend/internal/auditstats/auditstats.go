// Package auditstats aggregates the write-audit trail for the admin dashboard
// charts: how much is being written, by whom (a
// person in the web interface or an agent on a token) and what kind of change.
// Counts only — the rows themselves stay behind the admin-or-supervisor audit view.
// Only events with a recorded origin are counted: rows written before the
// origin was tracked (channel NULL) stay in the audit log itself but cannot be
// attributed, so they are left out of these charts rather than shown as a
// category of their own.
package auditstats

import (
	"context"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// ChannelCount is the number of events from one origin. Channel is "web",
// "api" or "system" (server-side bootstrap work, e.g. seeding the guide
// documents on a fresh install).
type ChannelCount struct {
	Channel string `json:"channel"`
	Count   int    `json:"count"`
}

// ActionCount is the number of events of one kind, e.g. document / update.
type ActionCount struct {
	TargetType string `json:"target_type"`
	Action     string `json:"action"`
	Count      int    `json:"count"`
}

// DayActivity is one calendar day (UTC, YYYY-MM-DD). Sys is server-side work.
type DayActivity struct {
	Day string `json:"day"`
	Web int    `json:"web"`
	API int    `json:"api"`
	Sys int    `json:"sys"`
}

// Stats summarizes a window of days.
type Stats struct {
	Days      int            `json:"days"`
	Total     int            `json:"total"`
	ByChannel []ChannelCount `json:"by_channel"`
	ByAction  []ActionCount  `json:"by_action"`
	// Daily has one entry for every day of the window, oldest first, with
	// zeros for quiet days, so a chart needs no gap handling.
	Daily []DayActivity `json:"daily"`
}

// windowStart is midnight UTC of the first day of an n-day window that ends
// today (so days=1 is today only).
const windowStart = `(((now() at time zone 'utc')::date - ($1::int - 1))::timestamp at time zone 'utc')`

// Summary aggregates the audit events of the last days days (today included).
func Summary(ctx context.Context, database *db.DB, days int) (Stats, error) {
	stats := Stats{Days: days, ByChannel: []ChannelCount{}, ByAction: []ActionCount{}, Daily: []DayActivity{}}
	pool := database.Pool()

	rows, err := pool.Query(ctx, `
		select channel, count(*)::int
		from audit.event where occurred_at >= `+windowStart+` and channel is not null
		group by 1 order by 2 desc, 1`, days)
	if err != nil {
		return Stats{}, err
	}
	for rows.Next() {
		var c ChannelCount
		if err := rows.Scan(&c.Channel, &c.Count); err != nil {
			rows.Close()
			return Stats{}, err
		}
		stats.ByChannel = append(stats.ByChannel, c)
		stats.Total += c.Count
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}

	rows, err = pool.Query(ctx, `
		select target_type, action, count(*)::int
		from audit.event where occurred_at >= `+windowStart+` and channel is not null
		group by 1, 2 order by 3 desc, 1, 2`, days)
	if err != nil {
		return Stats{}, err
	}
	for rows.Next() {
		var a ActionCount
		if err := rows.Scan(&a.TargetType, &a.Action, &a.Count); err != nil {
			rows.Close()
			return Stats{}, err
		}
		stats.ByAction = append(stats.ByAction, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}

	rows, err = pool.Query(ctx, `
		with days as (
		  select d::date as day
		  from generate_series((now() at time zone 'utc')::date - ($1::int - 1),
		                       (now() at time zone 'utc')::date, interval '1 day') d
		), agg as (
		  select (occurred_at at time zone 'utc')::date as day,
		         count(*) filter (where channel = 'web')::int as web,
		         count(*) filter (where channel = 'api')::int as api,
		         count(*) filter (where channel = 'system')::int as sys
		  from audit.event where occurred_at >= `+windowStart+` and channel is not null
		  group by 1
		)
		select to_char(days.day, 'YYYY-MM-DD'), coalesce(agg.web, 0), coalesce(agg.api, 0), coalesce(agg.sys, 0)
		from days left join agg using (day) order by days.day`, days)
	if err != nil {
		return Stats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var d DayActivity
		if err := rows.Scan(&d.Day, &d.Web, &d.API, &d.Sys); err != nil {
			return Stats{}, err
		}
		stats.Daily = append(stats.Daily, d)
	}
	return stats, rows.Err()
}
