package curator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Report limits: what one answer lists at most, and by default.
const (
	DefaultReportLimit = 200
	MaxReportLimit     = 1000
)

// ErrUnknownFilter is a filter naming a kind or severity this package does not know.
var ErrUnknownFilter = errors.New("unknown kind or severity")

// Filter narrows the findings of a report; zero values mean all.
type Filter struct {
	Kind     Kind
	Severity Severity
	// Limit is how many findings to list; 0 means DefaultReportLimit, more than
	// MaxReportLimit is cut to it.
	Limit int
}

// RunInfo is one run as the report shows it.
type RunInfo struct {
	StartedAt  time.Time     `json:"started_at"`
	FinishedAt *time.Time    `json:"finished_at"`
	OpenCount  *int          `json:"open_count"`
	Duration   time.Duration `json:"duration_ns"`
	// Error is why the run failed, "" when it did not.
	Error  string            `json:"error"`
	Checks map[string]string `json:"checks,omitempty"`
}

// KindCount is how many open findings of one kind there are.
type KindCount struct {
	Kind     Kind     `json:"kind"`
	Severity Severity `json:"severity"`
	Open     int      `json:"open"`
}

// Finding is one open finding. It names the document by id only; the caller adds what the
// person may see of it.
type Finding struct {
	Kind        Kind            `json:"kind"`
	Severity    Severity        `json:"severity"`
	DocumentID  string          `json:"document_id"`
	Detail      json.RawMessage `json:"detail"`
	FirstSeenAt time.Time       `json:"first_seen_at"`
	LastSeenAt  time.Time       `json:"last_seen_at"`
	// New: first seen in the last successful run.
	New bool `json:"new"`
}

// Report is the state of the corpus as the last runs left it. Switched off, only Enabled and
// IntervalHours are set: nothing of the findings shows.
type Report struct {
	Enabled       bool `json:"enabled"`
	IntervalHours int  `json:"interval_hours"`
	// LastRun is the newest run, failed or not; LastSuccess the newest that finished without
	// an error. Either is nil before the first.
	LastRun     *RunInfo `json:"last_run,omitempty"`
	LastSuccess *RunInfo `json:"last_success,omitempty"`
	// Counts are the open findings per kind, all of them, whatever the filter. Muted ones are
	// left out and counted in Muted.
	Counts []KindCount `json:"counts"`
	Muted  int         `json:"muted"`
	// Total is how many open findings match the filter; Findings lists at most the limit of
	// them, the most severe first.
	Total    int       `json:"total"`
	Findings []Finding `json:"findings"`
	// Resolved are the findings, matching the filter, that the last successful run no longer
	// found: what was fixed since the run before. Findings that are not New are unchanged.
	Resolved []Finding `json:"resolved"`
	// Mutes are the mutes in force, newest first.
	Mutes []MuteInfo `json:"mutes"`
	// History is the number of open findings after each of the last successful runs, oldest
	// first: the trend.
	History []RunPoint `json:"history"`
}

// RunPoint is one successful run in the trend.
type RunPoint struct {
	StartedAt time.Time `json:"started_at"`
	Open      int       `json:"open"`
}

// historyRuns is how many runs the trend shows.
const historyRuns = 60

// Report reads the curator's state on the backend's own connection. The caller gates it to
// admins and supervisors.
func (s *Service) Report(ctx context.Context, f Filter) (Report, error) {
	if f.Kind != "" {
		if _, ok := SeverityOf(f.Kind); !ok {
			return Report{}, fmt.Errorf("%w: kind %q", ErrUnknownFilter, f.Kind)
		}
	}
	if f.Severity != "" && f.Severity != SeverityHigh && f.Severity != SeverityMedium && f.Severity != SeverityLow {
		return Report{}, fmt.Errorf("%w: severity %q", ErrUnknownFilter, f.Severity)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultReportLimit
	}
	limit = min(limit, MaxReportLimit)

	// [] not nil: a nil slice marshals to null.
	r := Report{Counts: []KindCount{}, Findings: []Finding{}, Resolved: []Finding{}, Mutes: []MuteInfo{}, History: []RunPoint{}}
	err := pgx.BeginTxFunc(ctx, s.database.Pool(), pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			select curator_enabled, curator_interval_hours from public.app_settings where id
		`).Scan(&r.Enabled, &r.IntervalHours); err != nil {
			return fmt.Errorf("read settings: %w", err)
		}
		if !r.Enabled {
			return nil
		}
		var err error
		if r.LastRun, err = lastRun(ctx, tx, false); err != nil {
			return err
		}
		if r.LastSuccess, err = lastRun(ctx, tx, true); err != nil {
			return err
		}
		if r.Counts, r.Muted, err = counts(ctx, tx); err != nil {
			return err
		}
		var since *time.Time
		if r.LastSuccess != nil {
			since = &r.LastSuccess.StartedAt
		}
		if r.Total, r.Findings, err = findings(ctx, tx, f, limit, since); err != nil {
			return err
		}
		if since != nil {
			if r.Resolved, err = resolvedIn(ctx, tx, f, limit, *since); err != nil {
				return err
			}
		}
		if r.Mutes, err = activeMutes(ctx, tx); err != nil {
			return err
		}
		r.History, err = history(ctx, tx)
		return err
	})
	return r, err
}

func lastRun(ctx context.Context, tx pgx.Tx, successful bool) (*RunInfo, error) {
	var run RunInfo
	var errText *string
	var checksJSON []byte
	err := tx.QueryRow(ctx, `
		select started_at, finished_at, open_count, error, checks,
		       coalesce((extract(epoch from (finished_at - started_at)) * 1000000000)::bigint, 0)
		from curator.run
		where not $1 or (finished_at is not null and error is null)
		order by started_at desc
		limit 1
	`, successful).Scan(&run.StartedAt, &run.FinishedAt, &run.OpenCount, &errText, &checksJSON, &run.Duration)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read last run: %w", err)
	}
	if errText != nil {
		run.Error = *errText
	}
	if len(checksJSON) > 0 {
		_ = json.Unmarshal(checksJSON, &run.Checks)
	}
	return &run, nil
}

// openFindings are the unresolved findings no mute currently hides.
const openFindings = `
	from curator.finding f
	where f.resolved_at is null
	  and not exists (
	    select 1 from curator.mute m
	    where m.kind = f.kind and m.document_id = f.document_id and m.until > now()
	  )`

func counts(ctx context.Context, tx pgx.Tx) ([]KindCount, int, error) {
	rows, err := tx.Query(ctx, `select f.kind, f.severity, count(*)::int `+openFindings+`
		group by f.kind, f.severity
		order by case f.severity when 'high' then 0 when 'medium' then 1 else 2 end, f.kind`)
	if err != nil {
		return nil, 0, fmt.Errorf("count findings: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (KindCount, error) {
		var c KindCount
		var kind, severity string
		err := row.Scan(&kind, &severity, &c.Open)
		c.Kind, c.Severity = Kind(kind), Severity(severity)
		return c, err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("count findings: %w", err)
	}
	var muted int
	if err := tx.QueryRow(ctx, `
		select count(*)::int
		from curator.finding f
		join curator.mute m on m.kind = f.kind and m.document_id = f.document_id
		where f.resolved_at is null and m.until > now()
	`).Scan(&muted); err != nil {
		return nil, 0, fmt.Errorf("count muted findings: %w", err)
	}
	return out, muted, nil
}

func findings(ctx context.Context, tx pgx.Tx, f Filter, limit int, since *time.Time) (int, []Finding, error) {
	filter := ` and ($1 = '' or f.kind = $1) and ($2 = '' or f.severity = $2)`
	var total int
	if err := tx.QueryRow(ctx, `select count(*)::int `+openFindings+filter, string(f.Kind), string(f.Severity)).Scan(&total); err != nil {
		return 0, nil, fmt.Errorf("count findings: %w", err)
	}
	rows, err := tx.Query(ctx, `
		select f.kind, f.severity, f.document_id::text, f.detail, f.first_seen_at, f.last_seen_at,
		       coalesce(f.first_seen_at >= $3, false) `+openFindings+filter+`
		order by case f.severity when 'high' then 0 when 'medium' then 1 else 2 end,
		         f.kind, f.first_seen_at desc, f.document_id
		limit $4
	`, string(f.Kind), string(f.Severity), since, limit)
	if err != nil {
		return 0, nil, fmt.Errorf("list findings: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanFinding)
	if err != nil {
		return 0, nil, fmt.Errorf("list findings: %w", err)
	}
	return total, out, nil
}

func scanFinding(row pgx.CollectableRow) (Finding, error) {
	var x Finding
	var kind, severity string
	err := row.Scan(&kind, &severity, &x.DocumentID, &x.Detail, &x.FirstSeenAt, &x.LastSeenAt, &x.New)
	x.Kind, x.Severity = Kind(kind), Severity(severity)
	return x, err
}

// resolvedIn lists the findings the run that started at runStart resolved: a run resolves in
// its own transaction, so their resolved_at is exactly that instant.
func resolvedIn(ctx context.Context, tx pgx.Tx, f Filter, limit int, runStart time.Time) ([]Finding, error) {
	rows, err := tx.Query(ctx, `
		select f.kind, f.severity, f.document_id::text, f.detail, f.first_seen_at, f.last_seen_at, false
		from curator.finding f
		where f.resolved_at = $3
		  and ($1 = '' or f.kind = $1) and ($2 = '' or f.severity = $2)
		order by case f.severity when 'high' then 0 when 'medium' then 1 else 2 end, f.kind, f.document_id
		limit $4
	`, string(f.Kind), string(f.Severity), runStart, limit)
	if err != nil {
		return nil, fmt.Errorf("list resolved findings: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanFinding)
	if err != nil {
		return nil, fmt.Errorf("list resolved findings: %w", err)
	}
	return out, nil
}

func history(ctx context.Context, tx pgx.Tx) ([]RunPoint, error) {
	rows, err := tx.Query(ctx, `
		select started_at, open_count
		from (
		  select started_at, open_count from curator.run
		  where finished_at is not null and error is null and open_count is not null
		  order by started_at desc
		  limit $1
		) last
		order by started_at
	`, historyRuns)
	if err != nil {
		return nil, fmt.Errorf("read run history: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RunPoint])
	if err != nil {
		return nil, fmt.Errorf("read run history: %w", err)
	}
	return out, nil
}
