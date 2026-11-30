package curator

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Knowledge gaps (concept „Kurator: Wissenslücken-Analyse“). The searches of
// auth_admin.search_quality are grouped by their words in any order; a group searched often
// whose best hits are weak is a gap candidate. Grouping is for display only: what a group
// means, an admin decides, and only that decision is stored.

// The outcomes of a decision on a candidate.
const (
	GapMissing     = "gap"
	GapFindability = "findability"
	GapIgnore      = "ignore"
)

// Limits of a gap report and of a decision.
const (
	GapDaysDefault  = 30
	GapDaysMax      = 365
	MaxGapReason    = 500
	MaxGapReference = 300
	GapPageDefault  = 100
	GapPageMax      = 100
	maxGapKey       = 120
)

// The refusals of the gap calls, for the callers to word.
var (
	ErrGapDays      = errors.New("days must be between 1 and 365")
	ErrGapKey       = errors.New("not a group key")
	ErrGapOutcome   = errors.New("unknown outcome")
	ErrGapReason    = errors.New("a reason of 1 to 500 characters is required")
	ErrGapReference = errors.New("a gap needs a reference of 1 to 300 characters, the others at most 300")
	ErrNoGapDecided = errors.New("no such decision")
)

// GapKey is the group a normalized search term belongs to: its distinct words, sorted
// bytewise and joined by single spaces, so "vpd zielwerte" and "zielwerte vpd" are one
// group. Migration 0053 builds the same key in SQL (collate "C").
func GapKey(term string) string {
	words := strings.Fields(term)
	slices.Sort(words)
	return strings.Join(slices.Compact(words), " ")
}

// GapDecision is what an admin decided about a group.
type GapDecision struct {
	Key           string    `json:"key"`
	Outcome       string    `json:"outcome"`
	Reason        string    `json:"reason"`
	Reference     string    `json:"reference"`
	DecidedByName string    `json:"decided_by_name"`
	DecidedAt     time.Time `json:"decided_at"`
}

// Gap is one group of searches in the window.
type Gap struct {
	Key string `json:"key"`
	// Term is the spelling searched most often; Variants how many spellings the group holds.
	Term     string `json:"term"`
	Variants int    `json:"variants"`
	Searches int    `json:"searches"`
	Web      int    `json:"web"`
	MCP      int    `json:"mcp"`
	FirstDay string `json:"first_day"`
	LastDay  string `json:"last_day"`
	// MedianDistance is the median best vector distance, a search without a vector hit
	// counting as farther than any; nil when that median is such a search.
	MedianDistance *float64 `json:"median_distance"`
	// NoVectorShare is the share of searches without any vector hit, FullTextShare the share
	// the full-text arm answered.
	NoVectorShare float64 `json:"no_vector_share"`
	FullTextShare float64 `json:"full_text_share"`
	// TopDocumentID is the document most often ranked first; "" for none.
	TopDocumentID string       `json:"top_document_id"`
	Decision      *GapDecision `json:"decision"`
}

// GapReport is the gap analysis of a window of days. Switched off (the curator setting), only
// Enabled false is set.
type GapReport struct {
	Enabled      bool    `json:"enabled"`
	Days         int     `json:"days"`
	WeakDistance float64 `json:"weak_distance"`
	MinSearches  int     `json:"min_searches"`
	// Searches counts every recorded search of the window, Groups the groups they form.
	Searches int `json:"searches"`
	Groups   int `json:"groups"`
	// Candidates are the undecided groups with weak hits, most searched first.
	Candidates []Gap `json:"candidates"`
	// Decided are the groups an admin decided on, newest decision first, with the numbers of
	// the window (zero when nobody searched them in it).
	Decided             []Gap  `json:"decided"`
	CandidateTotal      int    `json:"candidate_total"`
	CandidateNextCursor string `json:"candidate_next_cursor,omitempty"`
}

// gapGroupsSQL groups the window's searches. $1 = days. The key is GapKey's; the median
// treats a search without a vector hit as infinitely far (percentile_disc keeps it a real
// value, so an infinite median means "mostly no vector hit").
const gapGroupsSQL = `
	with q as (
	  select s.*, array_to_string(array(
	    select distinct w collate "C" from unnest(string_to_array(s.term, ' ')) w where w <> '' order by 1
	  ), ' ') as key
	  from auth_admin.search_quality s
	  where s.day > (now() at time zone 'utc')::date - $1::int
	)
	select key,
	       mode() within group (order by term) as term,
	       count(distinct term)::int as variants,
	       count(*)::int as searches,
	       (count(*) filter (where channel = 'web'))::int,
	       (count(*) filter (where channel = 'mcp'))::int,
	       to_char(min(day), 'YYYY-MM-DD'), to_char(max(day), 'YYYY-MM-DD'),
	       percentile_disc(0.5) within group (order by coalesce(best_distance, 'Infinity'::float8)),
	       avg((best_distance is null)::int)::float8,
	       avg(full_text::int)::float8,
	       coalesce((mode() within group (order by top_document_id))::text, '')
	from q
	group by key`

// Gaps computes the gap report of the last days days (today included).
func (s *Service) Gaps(ctx context.Context, days int) (GapReport, error) {
	return s.GapsPage(ctx, days, "", GapPageDefault)
}

// GapsPage returns a deterministic page of undecided candidates. cursor is the key of the
// last candidate from the previous page; the total always describes the complete result set.
func (s *Service) GapsPage(ctx context.Context, days int, cursor string, limit int) (GapReport, error) {
	if days < 1 || days > GapDaysMax {
		return GapReport{}, ErrGapDays
	}
	if limit < 1 || limit > GapPageMax {
		return GapReport{}, fmt.Errorf("gap page size must be between 1 and %d", GapPageMax)
	}
	report := GapReport{
		Days: days, WeakDistance: s.thresholds.GapWeakDistance, MinSearches: s.thresholds.GapMinSearches,
		Candidates: []Gap{}, Decided: []Gap{},
	}
	err := pgx.BeginFunc(ctx, s.database.Pool(), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select curator_enabled from public.app_settings where id`).Scan(&report.Enabled); err != nil {
			return fmt.Errorf("read curator setting: %w", err)
		}
		if !report.Enabled {
			return nil
		}
		rows, err := tx.Query(ctx, gapGroupsSQL, days)
		if err != nil {
			return err
		}
		groups, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Gap, error) {
			var g Gap
			var median float64
			err := row.Scan(&g.Key, &g.Term, &g.Variants, &g.Searches, &g.Web, &g.MCP, &g.FirstDay, &g.LastDay,
				&median, &g.NoVectorShare, &g.FullTextShare, &g.TopDocumentID)
			if !math.IsInf(median, 1) {
				g.MedianDistance = &median
			}
			return g, err
		})
		if err != nil {
			return fmt.Errorf("group searches: %w", err)
		}
		decisions, err := gapDecisions(ctx, tx)
		if err != nil {
			return err
		}
		byKey := make(map[string]Gap, len(groups))
		for _, g := range groups {
			report.Searches += g.Searches
			byKey[g.Key] = g
		}
		report.Groups = len(groups)
		for _, d := range decisions {
			g, ok := byKey[d.Key]
			if !ok {
				g = Gap{Key: d.Key, Term: d.Key}
			}
			g.Decision = &d
			report.Decided = append(report.Decided, g)
		}
		decided := make(map[string]bool, len(decisions))
		for _, d := range decisions {
			decided[d.Key] = true
		}
		for _, g := range groups {
			if !decided[g.Key] && s.weak(g) {
				report.Candidates = append(report.Candidates, g)
			}
		}
		return nil
	})
	if err != nil {
		return GapReport{}, err
	}
	slices.SortFunc(report.Candidates, func(a, b Gap) int {
		if a.Searches != b.Searches {
			return b.Searches - a.Searches
		}
		if c := compareDistance(b.MedianDistance, a.MedianDistance); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	report.CandidateTotal = len(report.Candidates)
	if cursor != "" {
		for i, g := range report.Candidates {
			if g.Key == cursor {
				report.Candidates = report.Candidates[i+1:]
				break
			}
		}
	}
	if len(report.Candidates) > limit {
		report.CandidateNextCursor = report.Candidates[limit-1].Key
		report.Candidates = report.Candidates[:limit]
	}
	return report, nil
}

// weak tells whether a group is a candidate: searched often enough, and its median best hit
// is missing or farther than the weak distance.
func (s *Service) weak(g Gap) bool {
	if g.Searches < s.thresholds.GapMinSearches {
		return false
	}
	return g.MedianDistance == nil || *g.MedianDistance > s.thresholds.GapWeakDistance
}

// compareDistance orders distances with nil (no vector hit) as the farthest.
func compareDistance(a, b *float64) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	case *a < *b:
		return -1
	case *a > *b:
		return 1
	}
	return 0
}

func gapDecisions(ctx context.Context, tx pgx.Tx) ([]GapDecision, error) {
	rows, err := tx.Query(ctx, `
		select key, outcome, reason, coalesce(reference, ''), coalesce(decided_by_name, ''), decided_at
		from curator.gap_decision
		order by decided_at desc, key
	`)
	if err != nil {
		return nil, fmt.Errorf("read gap decisions: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[GapDecision])
	if err != nil {
		return nil, fmt.Errorf("read gap decisions: %w", err)
	}
	return out, nil
}

// GapDecisionRequest is what an admin decides about a group.
type GapDecisionRequest struct {
	Key       string
	Outcome   string
	Reason    string
	Reference string
}

// Validate checks the request as a person enters it and returns it trimmed.
func (d GapDecisionRequest) Validate() (GapDecisionRequest, error) {
	if d.Key == "" || len([]rune(d.Key)) > maxGapKey || GapKey(d.Key) != d.Key {
		return d, ErrGapKey
	}
	switch d.Outcome {
	case GapMissing, GapFindability, GapIgnore:
	default:
		return d, ErrGapOutcome
	}
	d.Reason = strings.TrimSpace(d.Reason)
	if n := len([]rune(d.Reason)); n == 0 || n > MaxGapReason {
		return d, ErrGapReason
	}
	d.Reference = strings.TrimSpace(d.Reference)
	if n := len([]rune(d.Reference)); n > MaxGapReference || (d.Outcome == GapMissing && n == 0) {
		return d, ErrGapReference
	}
	return d, nil
}

// DecideGapIn stores a decision in tx, replacing an earlier one for the same group, and names
// the admin. The caller validates the request, checks that the caller is an admin and writes
// the audit event in the same transaction.
func DecideGapIn(ctx context.Context, tx pgx.Tx, d GapDecisionRequest, byUserID string) error {
	_, err := tx.Exec(ctx, `
		insert into curator.gap_decision (key, outcome, reason, reference, decided_by, decided_by_name)
		values ($1, $2, $3, nullif($4, ''), $5::uuid,
		        (select coalesce(nullif(p.display_name, ''), p.email) from public.profiles p where p.user_id = $5::uuid))
		on conflict (key) do update set
		  outcome = excluded.outcome, reason = excluded.reason, reference = excluded.reference,
		  decided_by = excluded.decided_by, decided_by_name = excluded.decided_by_name, decided_at = now()
	`, d.Key, d.Outcome, d.Reason, d.Reference, byUserID)
	if err != nil {
		return fmt.Errorf("store gap decision: %w", err)
	}
	return nil
}

// UndecideGapIn takes a decision back in tx and returns what it held, for the audit event.
// The group is a candidate again if its hits are still weak.
func UndecideGapIn(ctx context.Context, tx pgx.Tx, key string) (GapDecision, error) {
	rows, err := tx.Query(ctx, `
		delete from curator.gap_decision where key = $1
		returning key, outcome, reason, coalesce(reference, ''), coalesce(decided_by_name, ''), decided_at
	`, key)
	if err != nil {
		return GapDecision{}, fmt.Errorf("remove gap decision: %w", err)
	}
	d, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[GapDecision])
	if errors.Is(err, pgx.ErrNoRows) {
		return GapDecision{}, ErrNoGapDecided
	}
	if err != nil {
		return GapDecision{}, fmt.Errorf("remove gap decision: %w", err)
	}
	return d, nil
}
