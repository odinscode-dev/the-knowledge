// Package curator reports on the state of the corpus: documents
// without relations, without a department, too large, with suspicious chunks, about to expire,
// drafts nobody decides on. It never changes a document. A run reads through
// knowledge.curator_structure() (migration 0047), a security definer function only ks_app may
// call, and keeps its findings in the curator schema on ks_app's own connection (db.Pool()).
// The graph lives in another database, so the run asks it which documents state a relation
// and passes the answer in.
package curator

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
)

// Kind names one check. Together with a document id it identifies a finding.
type Kind string

const (
	KindNoRelations        Kind = "no_relations"
	KindNoDepartment       Kind = "no_department"
	KindNoChunks           Kind = "no_chunks"
	KindTooLarge           Kind = "too_large"
	KindChunksAtLimit      Kind = "chunks_at_limit"
	KindHeadingOnly        Kind = "heading_only"
	KindTornIntro          Kind = "torn_intro"
	KindBrokenReference    Kind = "broken_reference"
	KindInvalidReference   Kind = "reference_to_invalid"
	KindMalformedReference Kind = "malformed_reference"
	KindLegacyReference    Kind = "legacy_reference"
	KindDuplicateCandidate Kind = "duplicate_candidate"
	KindExpired            Kind = "expired"
	KindExpiring           Kind = "expiring"
	KindStalePending       Kind = "stale_pending"
	KindStaleRejected      Kind = "stale_rejected"
	// KindSeedOutdated: a document the server ships (Agent Guide, welcome text) was
	// edited by hand, so a newer shipped version was not applied (migration 0068).
	KindSeedOutdated Kind = "seed_outdated"
)

// Severity orders findings in a report.
type Severity string

const (
	SeverityHigh   Severity = "high"
	SeverityMedium Severity = "medium"
	SeverityLow    Severity = "low"
)

// severities is the weight of every kind the SQL function can return. High: the document is
// lost to its readers (unfindable, unfiled, out of force). Medium: it needs a decision soon.
// Low: worth a look when there is time.
var severities = map[Kind]Severity{
	KindNoChunks:           SeverityHigh,
	KindNoDepartment:       SeverityHigh,
	KindExpired:            SeverityHigh,
	KindBrokenReference:    SeverityHigh,
	KindInvalidReference:   SeverityMedium,
	KindMalformedReference: SeverityMedium,
	KindLegacyReference:    SeverityLow,
	KindDuplicateCandidate: SeverityLow,
	KindNoRelations:        SeverityMedium,
	KindExpiring:           SeverityMedium,
	KindStalePending:       SeverityMedium,
	KindStaleRejected:      SeverityMedium,
	KindSeedOutdated:       SeverityMedium,
	KindTooLarge:           SeverityLow,
	KindChunksAtLimit:      SeverityLow,
	KindHeadingOnly:        SeverityLow,
	KindTornIntro:          SeverityLow,
}

// SeverityOf returns the severity of kind, false for a kind this package does not know.
func SeverityOf(kind Kind) (Severity, bool) {
	s, ok := severities[kind]
	return s, ok
}

// Thresholds are the limits of the structural checks. They are proposals from the concept
// (TK „Kurator: Korpus-Audit“) and get calibrated against samples of real findings.
type Thresholds struct {
	// MaxTextChars: a longer document probably mixes several topics.
	MaxTextChars int
	// NearLimitChars and NearLimitShare: a document whose chunks are almost all this long or
	// longer was probably cut by length, not by topic (the hard limit is 800).
	NearLimitChars int
	NearLimitShare float64
	// MinChunks: chunks_at_limit only judges documents with at least this many chunks.
	MinChunks int
	// ExpiryDays: valid_until within this many days is reported as expiring.
	ExpiryDays int
	// StaleDays: a draft or a rejected document older than this waits for nobody.
	StaleDays int
	// TwinDistance: two passages closer than this (cosine distance of their vectors) say the
	// same thing. TemplateDocs: a passage with twins in this many other documents or more is a
	// template, not evidence. A pair of documents is a duplicate candidate with MinTwins such
	// passages, or when they are MinTwinShare of one document's passages.
	TwinDistance float64
	TemplateDocs int
	MinTwins     int
	MinTwinShare float64
	// TwinScanBatch: how many new passages one run searches for twins at most.
	TwinScanBatch int
	// GapWeakDistance: a group of searches whose median best hit is farther than this (cosine
	// distance), or has no vector hit at all, is a gap candidate. The search was
	// calibrated with relevant hits up to 0.516 and irrelevant ones from 0.590, its cutoff is
	// 0.55; 0.50 marks hits near that edge. GapMinSearches: a group searched fewer times is
	// not listed, a single search is no pattern.
	GapWeakDistance float64
	GapMinSearches  int
}

// DefaultThresholds are the values of the concept.
func DefaultThresholds() Thresholds {
	return Thresholds{
		MaxTextChars:   20000,
		NearLimitChars: 760,
		NearLimitShare: 0.8,
		MinChunks:      3,
		ExpiryDays:     30,
		StaleDays:      14,
		// Calibrated on a real corpus: without the
		// template rule 2 of 19 candidates were duplicates, with it 2 of 7, and it dropped no
		// true one.
		TwinDistance:    0.10,
		TemplateDocs:    2,
		MinTwins:        2,
		MinTwinShare:    0.25,
		TwinScanBatch:   10000,
		GapWeakDistance: 0.50,
		GapMinSearches:  2,
	}
}

// Summary is what one run found.
type Summary struct {
	RunID string `json:"run_id"`
	// Open are the findings not resolved after the run, New those first seen (or seen again)
	// in it, Resolved those it no longer found.
	Open     int               `json:"open"`
	New      int               `json:"new"`
	Resolved int               `json:"resolved"`
	Duration time.Duration     `json:"duration_ns"`
	Checks   map[string]string `json:"checks,omitempty"`
}

const (
	checkGraph = "graph"
	checkDB    = "database"
)

// Service runs the checks.
type Service struct {
	database   *db.DB
	graph      *graph.Client
	thresholds Thresholds
}

// New returns a Service. graphClient may be nil (graph disabled); the run then skips the
// no_relations check instead of reporting every document.
func New(database *db.DB, graphClient *graph.Client, thresholds Thresholds) *Service {
	return &Service{database: database, graph: graphClient, thresholds: thresholds}
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type finding struct {
	documentID string
	kind       Kind
	severity   Severity
	detail     json.RawMessage
}

// Run checks every document not in the trash and stores the result. Everything after reading
// the graph happens in one transaction, so its now() is one instant: a finding is new exactly
// when its first_seen_at equals it, resolved exactly when its resolved_at does.
func (s *Service) Run(ctx context.Context) (Summary, error) {
	start := time.Now()
	checks := map[string]string{checkGraph: "skipped", checkDB: "pending"}
	var summary Summary
	var runStartedAt time.Time
	if err := s.database.Pool().QueryRow(ctx, `insert into curator.run default values returning id::text, started_at`).Scan(&summary.RunID, &runStartedAt); err != nil {
		return Summary{}, fmt.Errorf("start run: %w", err)
	}
	finishFailure := func(err error) (Summary, error) {
		checks[checkDB] = "failed"
		if uerr := s.finishRun(ctx, summary.RunID, nil, err.Error(), checks); uerr != nil {
			return Summary{}, fmt.Errorf("%w (recording the failed run: %v)", err, uerr)
		}
		return Summary{}, err
	}
	var withEdges []string
	var references []graph.DocumentReference
	if s.graph != nil {
		var err error
		withEdges, err = s.graph.DocumentsWithEdges(ctx)
		if err == nil {
			references, err = s.graph.DocumentReferences(ctx)
		}
		if err != nil {
			checks[checkGraph] = "failed: " + err.Error()
		} else {
			checks[checkGraph] = "ok"
		}
	}
	// The source names a document of this database only when it is a UUID; the target is
	// passed as stored, so a malformed one is reported.
	refFrom := make([]string, 0, len(references))
	refTo := make([]string, 0, len(references))
	for _, r := range references {
		if uuidPattern.MatchString(r.From) {
			refFrom = append(refFrom, r.From)
			refTo = append(refTo, r.To)
		}
	}
	// Graph document ids are strings; only well-formed ones can name a document.
	edgeIDs := make([]string, 0, len(withEdges))
	for _, id := range withEdges {
		if uuidPattern.MatchString(id) {
			edgeIDs = append(edgeIDs, id)
		}
	}

	// New passages are searched for twins first, in their own transaction: the search is the
	// slow part (about 26 ms a passage), and what it found is kept even if the run fails later.
	if _, err := s.database.Pool().Exec(ctx, `select knowledge.curator_scan_twins($1, $2)`,
		s.thresholds.TwinScanBatch, s.thresholds.TwinDistance); err != nil {
		return finishFailure(fmt.Errorf("search twins: %w", err))
	}
	checks[checkDB] = "ok"
	err := pgx.BeginFunc(ctx, s.database.Pool(), func(tx pgx.Tx) error {
		found, err := s.check(ctx, tx, edgeIDs, refFrom, refTo, checks[checkGraph] == "ok")
		if err != nil {
			return err
		}
		resolveKinds := []string(nil)
		if checks[checkGraph] != "ok" {
			resolveKinds = []string{"no_relations", "broken_reference", "reference_to_invalid", "malformed_reference", "legacy_reference"}
		}
		if err := store(ctx, tx, found, resolveKinds, runStartedAt); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			select count(*) filter (where resolved_at is null)::int,
			       count(*) filter (where resolved_at is null and first_seen_at = $1)::int,
			       count(*) filter (where resolved_at = $1)::int
			from curator.finding
		`, runStartedAt).Scan(&summary.Open, &summary.New, &summary.Resolved); err != nil {
			return fmt.Errorf("count findings: %w", err)
		}
		return nil
	})
	if err != nil {
		return finishFailure(err)
	}
	checks[checkDB] = "ok"
	if err := s.finishRun(ctx, summary.RunID, &summary.Open, "", checks); err != nil {
		return Summary{}, err
	}
	summary.Duration = time.Since(start)
	summary.Checks = checks
	return summary, nil
}

func (s *Service) finishRun(ctx context.Context, id string, open *int, runErr string, checks map[string]string) error {
	var value any
	if open != nil {
		value = *open
	}
	_, err := s.database.Pool().Exec(ctx, `update curator.run set finished_at=clock_timestamp(), open_count=$2, error=nullif($3,''), checks=$4::jsonb where id=$1::uuid`, id, value, runErr, checksJSON(checks))
	return err
}

func checksJSON(checks map[string]string) string { b, _ := json.Marshal(checks); return string(b) }

// check asks the database for every structural and reference finding.
func (s *Service) check(ctx context.Context, tx pgx.Tx, edgeIDs, refFrom, refTo []string, graphOK bool) ([]finding, error) {
	t := s.thresholds
	rows, err := tx.Query(ctx, `
		select document_id::text, kind, detail
		from knowledge.curator_structure($1::uuid[], $2, $3, $4, $5, $6, $7, $8)
		union all
		select document_id::text, kind, detail
		from knowledge.curator_references($9::uuid[], $10::text[])
		union all
		select document_id::text, kind, detail
		from knowledge.curator_duplicates($11, $12, $13, $14)
		union all
		select sd.document_id::text, 'seed_outdated', jsonb_build_object('slot', sd.slot, 'since', sd.diverged_since)
		from public.seeded_documents sd
		where sd.state = 'diverged' and sd.document_id is not null
	`, edgeIDs, graphOK, t.MaxTextChars, t.NearLimitChars, t.NearLimitShare, t.MinChunks,
		t.ExpiryDays, t.StaleDays, refFrom, refTo, t.TwinDistance, t.TemplateDocs, t.MinTwins, t.MinTwinShare)
	if err != nil {
		return nil, fmt.Errorf("structural checks: %w", err)
	}
	defer rows.Close()

	var found []finding
	for rows.Next() {
		var f finding
		var kind string
		if err := rows.Scan(&f.documentID, &kind, &f.detail); err != nil {
			return nil, fmt.Errorf("scan finding: %w", err)
		}
		f.kind = Kind(kind)
		severity, ok := SeverityOf(f.kind)
		if !ok {
			return nil, fmt.Errorf("structural checks returned unknown kind %q", kind)
		}
		f.severity = severity
		found = append(found, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("structural checks: %w", err)
	}
	return found, nil
}

// store writes the findings of this run and resolves the ones it no longer found. A finding
// that was resolved and comes back starts over as new.
func store(ctx context.Context, tx pgx.Tx, found []finding, preserveKinds []string, runAt time.Time) error {
	docIDs := make([]string, len(found))
	kinds := make([]string, len(found))
	severities := make([]string, len(found))
	details := make([]string, len(found))
	for i, f := range found {
		docIDs[i] = f.documentID
		kinds[i] = string(f.kind)
		severities[i] = string(f.severity)
		details[i] = string(f.detail)
	}
	if _, err := tx.Exec(ctx, `
		insert into curator.finding (kind, document_id, severity, detail, first_seen_at, last_seen_at)
		select k, d, s, x::jsonb, $5, $5
		from unnest($1::text[], $2::uuid[], $3::text[], $4::text[]) as f(k, d, s, x)
		on conflict (kind, document_id) do update set
		  severity      = excluded.severity,
		  detail        = excluded.detail,
		  last_seen_at  = now(),
		  first_seen_at = case when curator.finding.resolved_at is null
			                       then curator.finding.first_seen_at else $5 end,
		  resolved_at   = null
	`, kinds, docIDs, severities, details, runAt); err != nil {
		return fmt.Errorf("store findings: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		update curator.finding set resolved_at = $2
		where resolved_at is null and last_seen_at < $2 and ($1::text[] is null or kind <> all($1::text[]))
	`, preserveKinds, runAt); err != nil {
		return fmt.Errorf("resolve findings: %w", err)
	}
	return nil
}

// fail records a failed run, so the dashboard can say the last run broke and why. The
// failure itself is returned unchanged; a failure to record it is added to it.
func (s *Service) fail(ctx context.Context, cause error) error {
	if _, err := s.database.Pool().Exec(ctx, `
		insert into curator.run (finished_at, error) values (clock_timestamp(), $1)
	`, cause.Error()); err != nil {
		return fmt.Errorf("%w (recording the failed run: %v)", cause, err)
	}
	return cause
}

// TwinPair is one pair of twin passages of two documents, by position.
type TwinPair struct {
	ChunkA   string  `json:"-"`
	IndexA   int     `json:"index_a"`
	ChunkB   string  `json:"-"`
	IndexB   int     `json:"index_b"`
	Distance float64 `json:"distance"`
}

// TwinPairs lists the twin passages of documents a and b, closest first, for showing them side
// by side. It names the passages only; the caller reads their text under the person's rights.
func (s *Service) TwinPairs(ctx context.Context, a, b string) ([]TwinPair, error) {
	rows, err := s.database.Pool().Query(ctx, `
		select chunk_a::text, index_a, chunk_b::text, index_b, distance
		from knowledge.curator_twin_pairs($1::uuid, $2::uuid, $3)
	`, a, b, s.thresholds.TwinDistance)
	if err != nil {
		return nil, fmt.Errorf("twin pairs: %w", err)
	}
	pairs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[TwinPair])
	if err != nil {
		return nil, fmt.Errorf("twin pairs: %w", err)
	}
	return pairs, nil
}
