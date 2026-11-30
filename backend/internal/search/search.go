// Package search is the read path: hybrid retrieval over document chunks. It
// embeds the query, then runs — inside the caller's transaction, through the
// database function knowledge.search_chunks — a vector nearest-neighbour search
// (pgvector/hnsw) AND a full-text search (tsvector/gin) and fuses the two
// rankings with Reciprocal Rank Fusion (RRF). The function decides which chunks
// are visible, by the same rule as the row-level security policies
// (knowledge.visible_document_ids); results carry source citation (document +
// chunk).
// A document past its valid_until is excluded for an ordinary caller (expired
// knowledge is never surfaced as current)
// but NOT for admin/supervisor: the total,
// unannounced disappearance the ticket describes made it impossible for
// anyone responsible to even notice an expiry happened, so canSeeAll callers
// still get expired hits back, marked via Result.Expired, instead of them
// vanishing from search entirely the instant valid_until passes.
package search

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/latency"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// ErrEmptyQuery means the query was blank.
var ErrEmptyQuery = errors.New("empty query")

// MaxQueryRunes bounds a search query. The query is embedded by the embedding
// service (about 2.5 s of CPU at 2000 characters, refused outright from some
// 10000 on) and matched as full text; a real question is a few hundred
// characters at most.
const MaxQueryRunes = 1000

// ErrQueryTooLong means the query is over MaxQueryRunes.
var ErrQueryTooLong = fmt.Errorf("the query is too long: at most %d characters", MaxQueryRunes)

// uuidRE matches a bare document id, the form every search result and every
// add_knowledge/update_knowledge response hands back as "the id of the
// document" — callers naturally paste it back in to look the document up
// again, but a UUID has no meaningful embedding or full-text match, so the
// hybrid pipeline returned it empty or drowned in noise. See idSQL.
var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// rrfK is the RRF constant; 60 is the value from the original RRF paper and a
// common default. It damps the influence of very high ranks.
const rrfK = 60

// shadowVectorMaxDistance bounds ONLY the security shadow query below (see
// detectHiddenHits) — never the search results a caller actually sees (that
// hard cutoff was removed, see Result.VectorDistance:
// a fixed distance threshold, calibrated against a small manual sample,
// silently dropped both false positives it should have kept out AND true
// positives it should have kept in, once measured against the real corpus).
// The shadow query has a different job — flagging a caller whose query
// landed suspiciously close to material they can't see — where "nearest
// chunk always exists somewhere" would otherwise fire on every single
// search. scripts/calibrate-search.sh derives a value for this from the
// corpus's own distance distribution; rerun it if security events start
// firing on ordinary, unremarkable queries (a sign this is too generous for
// the current corpus, same failure mode the old search cutoff had).
const shadowVectorMaxDistance = 0.6

// Result is one retrieved chunk with its document's citation metadata.
type Result struct {
	DocumentID string  `json:"document_id"`
	ChunkIndex int     `json:"chunk_index"`
	Content    string  `json:"content"`
	Score      float64 `json:"score"`
	// MatchedByID is true when the query was a bare document ID (see
	// uuidRE/searchByID) rather than a ranked search — Score is then a
	// meaningless constant (1), not a relevance signal, and VectorDistance is
	// always nil. A caller/UI must check this before showing Score as if it
	// meant anything, or a real "vector distance 1.0" would look identical to
	// "this document doesn't need a distance at all" and mislead the reader.
	MatchedByID bool `json:"matched_by_id,omitempty"`
	// RerankScore is the cross-encoder's score for this hit (0 to 1, higher is
	// more relevant) when the optional reranking stage reordered it;
	// nil when reranking is off, failed for this search, or the hit lay below
	// the reranked top. Score stays the RRF score either way.
	RerankScore *float64 `json:"rerank_score,omitempty"`
	// VectorDistance is the raw pgvector cosine distance to the query, when
	// this chunk was found by the vector arm (nil for an FTS-only match).
	// Lower is closer. Exposed instead of a hidden pass/fail threshold so a
	// caller can judge relevance itself — shadowVectorMaxDistance's doc
	// comment above has the full story on why that threshold was removed.
	VectorDistance *float64 `json:"vector_distance,omitempty"`
	// FullText is true when the full-text arm found this chunk (alone or with
	// the vector arm). Kept off the wire: the search quality log needs
	// it, a caller judges a hit by VectorDistance and Score.
	FullText bool `json:"-"`
	// ChunkCount is how many chunks the whole document has, so a hit
	// ("chunk 3") can be placed: it is one of that many, not the document.
	ChunkCount int    `json:"chunk_count"`
	Title      string `json:"title"`
	Valid      bool   `json:"valid"`
	// Approved is false for a draft awaiting approval (only its creator and
	// admin/supervisor see it at all). Lets the UI mark it "Pending approval".
	Approved bool `json:"approved"`
	// Status is approved, pending or rejected: the one word for where the document stands.
	Status string `json:"status"`
	// Rejected marks a draft an admin/supervisor rejected: it awaits its revision,
	// and RejectedReason says why.
	Rejected       bool    `json:"rejected"`
	RejectedReason *string `json:"rejected_reason,omitempty"`
	// ValidUntil is the document's own expiry (nil = never expires). Expired
	// is true once it has passed — only ever true
	// for admin/supervisor callers, since an ordinary caller never gets an
	// expired document back at all (see package doc comment).
	ValidUntil     *time.Time `json:"valid_until,omitempty"`
	Expired        bool       `json:"expired"`
	CreatedByName  *string    `json:"created_by_name,omitempty"`
	ApprovedByName *string    `json:"approved_by_name,omitempty"`
	StoragePath    *string    `json:"storage_path,omitempty"`
	// StorageContentType is the original file's MIME type, when one is stored.
	// The frontend uses it — not the file extension — to decide whether an
	// inline preview is safe (a format the browser cannot render faithfully
	// must never be dumped into an iframe as raw bytes).
	StorageContentType *string `json:"storage_content_type,omitempty"`
	// ContentType is the caller-declared logical content type, independent of
	// any stored file — set on documents ingested via the JSON-body path
	// (agents/MCP), which has no file and so leaves StorageContentType nil.
	ContentType *string `json:"content_type,omitempty"`
	// StoragePreviewPath being non-nil means a rendered PDF preview exists
	// (DOCX/XLSX/PPTX originals — internal/convert) at GET .../preview. The
	// frontend only checks presence, never the path itself.
	StoragePreviewPath *string `json:"storage_preview_path,omitempty"`
	// GraphStatus is the outcome of the last GraphRAG enrichment attempt for
	// this document — "disabled" (not configured / no ANTHROPIC_API_KEY and
	// no caller-supplied extraction), "ok", or "failed" (see
	// GraphStatusDetail for why). Exposed so a caller can tell "this
	// document's graph links are missing because of a real failure" apart
	// from "GraphRAG just isn't set up here" instead of only finding out via
	// a server log.
	GraphStatus       string  `json:"graph_status"`
	GraphStatusDetail *string `json:"graph_status_detail,omitempty"`
	// Source is the book and printed pages of this passage, nil when
	// neither is known.
	Source *source.Ref `json:"source,omitempty"`
}

// Service holds the search dependencies.
type Service struct {
	db             *db.DB
	embedder       *embed.Client
	logger         *slog.Logger
	poolMultiplier int
	poolMin        int
	// vectorMaxDistance is the vector arm's cutoff, DefaultVectorMaxDistance
	// unless SetVectorMaxDistance changed it.
	vectorMaxDistance float64
	// detectors tracks the security shadow queries running in the background
	// (see detectHiddenHits), so Wait can let them finish on shutdown.
	detectors sync.WaitGroup
	// detectorSlots bounds how many of them run at once; each holds a pool
	// connection for up to shadowTimeout.
	detectorSlots chan struct{}
	// rerank is the optional cross-encoder stage (rerank.go); nil = off.
	rerank *rerankState
	// queryVectors caches the embedding of recent queries (see cachedEmbed).
	queryVectors queryCache
}

// New builds the search Service. poolMultiplier/poolMin size the internal
// candidate pool (see config.SearchCandidatePoolMultiplier's doc comment);
// a non-positive value falls back to the
// historical 5/50 so a zero-value caller (e.g. a test building Service{}
// directly) still gets sane behaviour.
func New(database *db.DB, embedder *embed.Client, logger *slog.Logger, poolMultiplier, poolMin int) *Service {
	if poolMultiplier <= 0 {
		poolMultiplier = 5
	}
	if poolMin <= 0 {
		poolMin = 50
	}
	return &Service{
		db: database, embedder: embedder, logger: logger, poolMultiplier: poolMultiplier, poolMin: poolMin,
		vectorMaxDistance: DefaultVectorMaxDistance,
		detectorSlots:     make(chan struct{}, detectorSlots(database)),
	}
}

// SetVectorMaxDistance changes the vector arm's cutoff (cosine distance, above
// 0 and at most 2); it is meant for the start of the server, before any search.
func (s *Service) SetVectorMaxDistance(d float64) error {
	if d <= 0 || d > 2 || math.IsNaN(d) {
		return fmt.Errorf("vector cutoff %v: want a cosine distance above 0 and at most 2", d)
	}
	s.vectorMaxDistance = d
	return nil
}

// Wait blocks until every security shadow query started so far has finished
// (each is bounded by shadowTimeout). The server calls it on shutdown, after
// the HTTP server stopped taking requests, so no detection is cut off midway.
func (s *Service) Wait() {
	s.detectors.Wait()
}

// DefaultVectorMaxDistance re-introduces a hard cutoff on the vector arm — the first
// one was removed because a small externally-
// calibrated sample turned out not to generalize: it let ~36% of the corpus
// through for a nonsense query while still risking real matches just past
// the line. This value is calibrated differently: against live, repeated,
// manually-judged searches on a real corpus (one
// query run twice), where every hit judged relevant landed at
// distance <= 0.516 and every hit judged irrelevant landed at >= 0.590 — a
// clear, reproducible gap, not a single sample. 0.55 sits in that gap. This
// does NOT affect the FTS arm (a keyword match needs no vector cutoff) or
// shadowVectorMaxDistance below (different purpose, see its own comment).
// Recalibrate (re-run real queries, look for hits near the line) if this
// starts feeling too strict or too loose as the corpus grows: measure a change
// with the censor (cmd/censor, eval run and eval diff) before and after, by
// setting KS_SEARCH_VECTOR_MAX_DISTANCE (SetVectorMaxDistance).
const DefaultVectorMaxDistance = 0.55

// ApplyVectorScanSettings makes the HNSW index scan keep going until the LIMIT
// is met, instead of stopping after ef_search candidates that the visibility
// filter may then thin out to almost nothing: a caller who may see only a
// slice of the corpus would otherwise get few or none of their nearest visible
// chunks. SET LOCAL, so it dies with the transaction. strict_order keeps
// the distance order exact, which the row_number() rank in knowledge.search_chunks
// relies on
// (relaxed_order hands the index scan back only roughly sorted). Needs pgvector
// 0.8 or newer; on an older one the statement fails and so does the search,
// loudly, rather than quietly returning incomplete results.
func ApplyVectorScanSettings(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "set local hnsw.iterative_scan = 'strict_order'"); err != nil {
		return fmt.Errorf("set hnsw.iterative_scan: %w", err)
	}
	return nil
}

// hybridSQL runs the hybrid search: knowledge.search_chunks (migration
// 0039_search_function.sql) fuses a vector nearest-neighbour arm and a
// full-text arm with reciprocal rank fusion. The function works out the
// caller's visible documents once per call from auth.uid() and filters both
// arms by them itself; the table policies do not apply inside it (see the
// migration's header for why: the full-text arm could not use its index under
// row-level security, and the visible set was rebuilt for every table
// reference). Whether expired documents are included is decided there from
// can_see_all(), not passed in. The result columns, and their order, are
// fixed in the migration; the Scan in Search reads them by position.
//
// The vector arm drops candidates farther than vectorMaxDistance (see its
// doc comment); the full-text arm has no cutoff and takes its top
// candidatePool by rank. The raw distance is still carried through to the
// caller (Result.VectorDistance).
//
// fts_total_matches is the TRUE number of chunks
// that satisfy the full-text query before the candidate pool cap — a count
// beyond the pool means on-topic candidates never entered the fusion. It is
// the same value on every row that came through the full-text arm.
//
// $1 = query vector, $2 = raw query text, $3 = final limit, $4 = per-arm
// candidate pool, $5 = RRF constant k, $6 = vectorMaxDistance, $7 = department
// include filter (uuid[] or null for none), $8 = department exclude filter
// (uuid[], never null, '{}' for none) — both narrow WITHIN what the caller may
// see — and $9 to $11 = the docfilter values
// (status, validity, attachments). The function holds a copy of
// docfilter.SQL's condition.
const hybridSQL = `select * from knowledge.search_chunks($1::vector, $2, $3, $4, $5, $6, $7::uuid[], $8::uuid[], $9, $10, $11)`

// idSQL returns every chunk of one document by id. It stays under row-level
// security (one document by primary key, nothing to scale), with the same
// validity rules as the hybrid search (valid/valid_from/valid_until), so an id
// a caller isn't allowed to see comes back as zero rows, exactly like a hybrid
// search would. $1 = document id, $2 = includeExpired.
const idSQL = `
select c.document_id::text, c.chunk_index, c.content,
       d.title, d.valid, (d.approved_at is not null), (d.rejected_at is not null), d.rejected_reason,
       d.created_by_name, d.approved_by_name, d.storage_path, d.storage_content_type,
       d.storage_preview_path, d.content_type, d.graph_status, d.graph_status_detail,
       d.valid_until, (d.valid_until is not null and d.valid_until < now()) as expired,
       (select count(*) from public.document_chunks x where x.document_id = c.document_id)::int
from public.document_chunks c
join public.documents d on d.id = c.document_id
where d.id = $1::uuid
  and d.valid
  and (d.valid_from is null or d.valid_from <= now())
  and (d.valid_until is null or d.valid_until >= now() or $2)
order by c.chunk_index
`

// userDims is who the caller is, read inside their transaction (auth.uid()
// only resolves there): the shadow query is skipped for an anonymous caller
// and for one who sees everything.
type userDims struct {
	userID    string
	canSeeAll bool
}

// Search embeds the query and returns the fused top results, scoped to what
// the caller may see, plus a truncated flag:
// true means the full-text arm had more real matches than fit in the
// candidate pool before RRF fusion, so on-topic candidates may have been
// left out of the ranking — the caller should narrow the query rather than
// trust the list as exhaustive. Deliberately NOT based on "did the result
// count hit the visible limit": before vectorMaxDistance existed, the vector
// arm ranked every eligible chunk by distance and always returned `limit`
// rows even for a nonsense query with zero genuine matches (live-verified
// against the production corpus) — that would
// have made the flag fire on almost every search and mean nothing. The FTS
// arm still has that property (it has no distance cutoff), so the reasoning
// stands even though the vector arm itself is no longer exhaustive. limit
// is clamped to a sane range. After the search it starts the security
// early-detection (shadow query) in the background; the results are returned
// without waiting for it, and nothing it does can change or fail them.
// deptInclude/deptExclude are department references (id or name) that narrow
// the result set WITHIN the RLS-allowed set: a hit
// must be in at least one included department (empty = no include filter) and
// in none of the excluded ones. They are resolved to ids under the caller's
// own RLS, so a name the caller may not see simply resolves to nothing. They
// do NOT apply to a bare-document-id lookup (that is an explicit "get this one
// document" request, not a ranked search).
func (s *Service) Search(ctx context.Context, claimsJSON, tool, query string, limit int, deptInclude, deptExclude []string, filter docfilter.Filter) ([]Result, bool, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, false, ErrEmptyQuery
	}
	if uuidRE.MatchString(trimmed) {
		return s.searchByID(ctx, claimsJSON, trimmed)
	}
	if utf8.RuneCountInString(trimmed) > MaxQueryRunes {
		return nil, false, ErrQueryTooLong
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	candidatePool := limit * s.poolMultiplier
	if candidatePool < s.poolMin {
		candidatePool = s.poolMin
	}
	// With reranking the database returns more fused rows than the page
	// (fetchLimit); the arms must be able to fill them. Unchanged without it.
	fetch := s.fetchLimit(limit)
	candidatePool = max(candidatePool, fetch)

	qvec, err := s.cachedEmbed(ctx, query)
	if err != nil {
		return nil, false, err
	}
	dbStart := time.Now()

	var dims userDims
	// []Result{}, not `var results []Result` — a nil slice marshals to JSON
	// `null`, and zero results is an ordinary outcome, not a case to
	// special-case away (see admin_memberships.go for where this bit before).
	results := []Result{}
	var ftsTotalMatches int64
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// Who the caller is, for the shadow query. Read here (as the
		// authenticated user) because auth.uid() only resolves inside this tx.
		var userID *string
		if err := tx.QueryRow(ctx, `
			select auth.uid()::text, coalesce(knowledge.can_see_all(), false)
		`).Scan(&userID, &dims.canSeeAll); err != nil {
			return err
		}
		if userID != nil {
			dims.userID = *userID
		}

		// Resolve department references (id or name, the name ignoring case like
		// everywhere else; migration 0042) to ids under the caller's
		// own RLS — a department they may not see resolves to nothing. include
		// stays nil when unset (SQL treats null as "no include filter");
		// exclude is always a concrete array ('{}' when unset).
		var includeIDs []string
		excludeIDs := []string{}
		if len(deptInclude) > 0 {
			if err := tx.QueryRow(ctx, `
				select coalesce(array_agg(id::text), '{}')
				from public.departments
				where id::text = any($1) or lower(name) = any(select lower(x) from unnest($1::text[]) x)
			`, deptInclude).Scan(&includeIDs); err != nil {
				return err
			}
		}
		if len(deptExclude) > 0 {
			if err := tx.QueryRow(ctx, `
				select coalesce(array_agg(id::text), '{}')
				from public.departments
				where id::text = any($1) or lower(name) = any(select lower(x) from unnest($1::text[]) x)
			`, deptExclude).Scan(&excludeIDs); err != nil {
				return err
			}
		}

		if err := ApplyVectorScanSettings(ctx, tx); err != nil {
			return err
		}

		args := append([]any{qvec, query, fetch, candidatePool, rrfK, s.vectorMaxDistance, includeIDs, excludeIDs}, filter.Args()...)
		rows, err := tx.Query(ctx, hybridSQL, args...)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var r Result
			var rowFtsTotal *int64
			if err := rows.Scan(
				&r.DocumentID, &r.ChunkIndex, &r.Content, &r.Score, &r.VectorDistance,
				&r.Title, &r.Valid, &r.Approved, &r.Rejected, &r.RejectedReason,
				&r.CreatedByName, &r.ApprovedByName, &r.StoragePath, &r.StorageContentType,
				&r.StoragePreviewPath, &r.ContentType, &r.GraphStatus, &r.GraphStatusDetail,
				&rowFtsTotal, &r.ValidUntil, &r.Expired, &r.ChunkCount,
			); err != nil {
				return err
			}
			r.Status = string(docfilter.StatusOf(r.Approved, r.Rejected))
			// Same value on every row that came through the FTS arm; take
			// whichever row has it (rows from a vec-only match carry nil here).
			if rowFtsTotal != nil {
				ftsTotalMatches = *rowFtsTotal
				r.FullText = true
			}
			results = append(results, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		return addSources(ctx, tx, results)
	})
	if err != nil {
		return nil, false, err
	}

	latency.Default.Since("search.db", dbStart)
	truncated := ftsTotalMatches > int64(candidatePool)

	// Outside the transaction: the reranker call must not hold a connection.
	results = s.applyRerank(ctx, query, results, limit)

	// Security early-detection: in the background, must never block or fail
	// the search.
	s.startHiddenHitDetection(claimsJSON, dims, tool, query, qvec, candidatePool)

	return results, truncated, nil
}

// searchByID looks a document up directly by id (see uuidRE) instead of
// running it through embedding/full-text — RLS still applies via the same
// tx.WithUser scoping, so an id the caller may not see returns zero results,
// not an error. No shadow-hit detection here: an exact id isn't a probing
// query the way free text is, and there is no query vector to run it with.
func (s *Service) searchByID(ctx context.Context, claimsJSON, id string) ([]Result, bool, error) {
	results := []Result{}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var canSeeAll bool
		if err := tx.QueryRow(ctx, `select knowledge.can_see_all()`).Scan(&canSeeAll); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, idSQL, id, canSeeAll)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r Result
			if err := rows.Scan(
				&r.DocumentID, &r.ChunkIndex, &r.Content,
				&r.Title, &r.Valid, &r.Approved, &r.Rejected, &r.RejectedReason,
				&r.CreatedByName, &r.ApprovedByName, &r.StoragePath, &r.StorageContentType,
				&r.StoragePreviewPath, &r.ContentType, &r.GraphStatus, &r.GraphStatusDetail,
				&r.ValidUntil, &r.Expired, &r.ChunkCount,
			); err != nil {
				return err
			}
			r.Score = 1
			r.MatchedByID = true
			r.Status = string(docfilter.StatusOf(r.Approved, r.Rejected))
			results = append(results, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		return addSources(ctx, tx, results)
	})
	if err != nil {
		return nil, false, err
	}
	return results, false, nil
}

// shadowTimeout bounds one security shadow query, the event write included.
// It runs after the search answered, so it costs the caller nothing; the bound
// only keeps a slow one from holding a pool connection. Measured at 50,000
// documents: about 0.1 s.
const shadowTimeout = 2 * time.Second

// detectorSlots is how many shadow queries may run at once: a quarter of the
// connection pool, at least one, so they can never take the connections the
// searches themselves need. Beyond that a detection is skipped and logged
// rather than queued: a queue would let a burst of searches pile up pool
// connections behind requests that were already answered.
func detectorSlots(database *db.DB) int {
	if database == nil {
		return 1
	}
	return max(1, int(database.Pool().Config().MaxConns)/4)
}

// shadowSQL asks knowledge.hidden_hits (migration 0039_search_function.sql)
// how many documents among the best candidates of the query the caller may NOT
// see: the candidatePool nearest chunks within shadowVectorMaxDistance and the
// candidatePool best full-text matches, over every currently valid document.
//
// Meaning: "at least this many hidden documents among the best
// candidates", no longer the exact number of hidden matching documents in the
// whole corpus. The exact number needed a distance computation for every chunk
// in the corpus (2.6 s warm, 14 s cold at 500,000 chunks, after every search);
// a hidden match far down the ranking is no signal anyway. The alarm
// (internal/httpapi securityAlertData) counts events per user, not this
// number; the number is kept in audit.security_event.hidden_count.
//
// The function reads the caller from the claims set on this transaction and
// is executable by ks_app only. $1 = query vector, $2 = query text, $3 =
// candidate pool, $4 = shadowVectorMaxDistance.
const shadowSQL = `select knowledge.hidden_hits($1::vector, $2, $3, $4)`

// startHiddenHitDetection runs detectHiddenHits in the background for a
// caller who may not see everything. It never blocks: when as many
// detections are already running (detectorSlots), this one is skipped and
// logged.
func (s *Service) startHiddenHitDetection(claimsJSON string, dims userDims, tool, query, qvec string, pool int) {
	if dims.canSeeAll || dims.userID == "" {
		return
	}
	select {
	case s.detectorSlots <- struct{}{}:
	default:
		s.logger.Warn("security shadow query skipped: too many running", "limit", cap(s.detectorSlots), "user", dims.userID, "tool", tool)
		return
	}
	s.detectors.Add(1)
	go func() {
		defer s.detectors.Done()
		defer func() { <-s.detectorSlots }()
		// Its own context: the request's is cancelled as soon as the answer is
		// written, which is exactly when this starts.
		ctx, cancel := context.WithTimeout(context.Background(), shadowTimeout)
		defer cancel()
		if err := s.detectHiddenHits(ctx, claimsJSON, dims, tool, query, qvec, pool); err != nil {
			s.logger.Error("security shadow query failed", "err", err, "user", dims.userID, "tool", tool)
		}
	}()
}

// detectHiddenHits runs the shadow query and, only if the caller's query
// found material they may not see among the best candidates, records ONE
// security event. It runs on the backend's own connection (ks_app), not as
// the caller: knowledge.hidden_hits is not executable by `authenticated`, so a
// user can never ask how many documents they cannot see match a query.
//
// Query and event write are one transaction with a server-side
// statement_timeout: a detection that runs out of time is rolled back by the
// database itself, so it can never write its event later, after the caller
// already gave up on it.
func (s *Service) detectHiddenHits(ctx context.Context, claimsJSON string, dims userDims, tool, query, qvec string, pool int) error {
	return pgx.BeginFunc(ctx, s.db.Pool(), func(tx pgx.Tx) error {
		// The caller's identity for auth.uid() inside the function; transaction
		// local, like db.WithUser, so the pooled connection keeps nothing.
		if _, err := tx.Exec(ctx, "select set_config('request.jwt.claims', $1, true)", claimsJSON); err != nil {
			return fmt.Errorf("set claims: %w", err)
		}
		if _, err := tx.Exec(ctx, "select set_config('statement_timeout', $1, true)", fmt.Sprintf("%dms", shadowTimeout.Milliseconds())); err != nil {
			return fmt.Errorf("set statement_timeout: %w", err)
		}
		if err := ApplyVectorScanSettings(ctx, tx); err != nil {
			return err
		}
		var hidden int
		if err := tx.QueryRow(ctx, shadowSQL, qvec, query, pool, shadowVectorMaxDistance).Scan(&hidden); err != nil {
			return err
		}
		if hidden == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			insert into audit.security_event
			  (supabase_user_id, tool_name, hidden_count)
			values ($1::uuid, $2, $3)
		`, dims.userID, tool, hidden); err != nil {
			return fmt.Errorf("write security event: %w", err)
		}
		return nil
	})
}
