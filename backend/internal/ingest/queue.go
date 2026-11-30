package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/latency"
)

// The index queue (migration 0055). A write stores the document and its chunks
// without vectors and queues one job in the same transaction; RunIndexQueue embeds the
// chunks and writes the graph afterwards, so add_knowledge/update_knowledge answer at
// once however long the text is. Until its chunks have vectors a document is found by
// full text and by id (the vector side of the search skips chunks without one).
//
// The job row survives a restart, a failure keeps it (with the error, the attempt count
// and a backoff), and a newer write of the same document supersedes it: every write the
// worker makes checks, under a row lock on the job, that the generation it claimed is
// still the current one.

// Index status words, as stored in documents.index_status.
const (
	IndexIndexing = "indexing"
	IndexReady    = "ready"
	IndexFailed   = "failed"
)

// graphQueued is the graph status a write reports while its graph links wait in the
// queue; the outcome is recorded on the document (graph_status) once the job ran.
const graphQueued = "queued"

const (
	// indexPollEvery is how often the worker looks for due jobs without being woken: it
	// catches retries whose backoff ran out and jobs queued by another process.
	indexPollEvery = 5 * time.Second
	// indexLease is how long a claim holds. A run renews it with every stored batch, so
	// only a run that died (or hangs) loses its job to the next claim.
	indexLease = 15 * time.Minute
	// indexBatch is how many chunks one embedding call and one write carry: the
	// embedding service's own batch limit, and a stored batch is progress a crash keeps.
	indexBatch = 32
	// maxGraphAttempts bounds the retries of a graph database failure; the outcome is
	// recorded as failed after the last one (the document keeps its previous edges).
	maxGraphAttempts = 6
	backoffBase      = 10 * time.Second
	backoffMax       = 30 * time.Minute
)

// errSuperseded means a newer write of the document replaced the job while it ran: the
// run stops without writing anything, the newer job does the work.
var errSuperseded = errors.New("index job superseded by a newer write")

// graphPayload is the caller's extraction as the job carries it.
type graphPayload struct {
	Entities  []graph.RawEntity   `json:"entities"`
	Relations []graph.RawRelation `json:"relations"`
}

// indexJob is one claimed row of knowledge.index_job.
type indexJob struct {
	docID         string
	generation    int64
	graph         []byte // nil: the write brought no extraction
	replaceGraph  bool
	graphDone     bool
	attempts      int
	graphAttempts int
}

// enqueueIndex queues (or supersedes) docID's index job inside the writer's
// transaction. replaceGraph is true for an edit: its extraction replaces the edges the
// document had.
func enqueueIndex(ctx context.Context, tx pgx.Tx, docID string, meta Meta, replaceGraph bool) error {
	var payload any
	if meta.GraphExtractionProvided {
		// Empty slices, not nil: an empty extraction is a deliberate "nothing to link"
		// and must stay distinguishable from no extraction at all (JSON null).
		p := graphPayload{Entities: meta.GraphEntities, Relations: meta.GraphRelations}
		if p.Entities == nil {
			p.Entities = []graph.RawEntity{}
		}
		if p.Relations == nil {
			p.Relations = []graph.RawRelation{}
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return fmt.Errorf("marshal graph extraction: %w", err)
		}
		payload = string(raw)
	}
	if _, err := tx.Exec(ctx, `select knowledge.enqueue_index($1::uuid, $2::jsonb, $3)`, docID, payload, replaceGraph); err != nil {
		return fmt.Errorf("queue index job: %w", err)
	}
	return nil
}

// insertChunks writes a document's chunks without vectors, in one statement: a document
// of two thousand chunks would otherwise cost as many round trips inside the write.
func insertChunks(ctx context.Context, tx pgx.Tx, docID string, chunks []string) error {
	if len(chunks) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		insert into public.document_chunks (document_id, chunk_index, content)
		select $1::uuid, (t.n - 1)::int, t.content
		from unnest($2::text[]) with ordinality as t(content, n)
	`, docID, chunks); err != nil {
		return fmt.Errorf("insert chunks: %w", err)
	}
	return nil
}

// wakeIndexer tells the worker that a job was queued, without ever blocking the write.
func (s *Service) wakeIndexer() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// RunIndexQueue embeds and links queued documents until ctx ends. It first releases the
// claims a previous process left behind (one backend per database), so a job a restart
// interrupted runs again at once instead of after its lease.
func (s *Service) RunIndexQueue(ctx context.Context) {
	if err := s.ReleaseIndexClaims(ctx); err != nil {
		s.logger.Error("releasing index claims failed", "err", err)
	}
	t := time.NewTicker(indexPollEvery)
	defer t.Stop()
	for {
		s.ProcessIndexQueue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-t.C:
		}
	}
}

// ReleaseIndexClaims clears every claim, for a start of the backend: no run of this
// process holds one yet, and a claim of the process before is from a run that died.
func (s *Service) ReleaseIndexClaims(ctx context.Context) error {
	_, err := s.db.Pool().Exec(ctx, `update knowledge.index_job set claimed_at = null where claimed_at is not null`)
	return err
}

// ProcessIndexQueue runs every due job, one after the other, and returns how many ran.
func (s *Service) ProcessIndexQueue(ctx context.Context) int {
	ran := 0
	for ctx.Err() == nil {
		job, ok, err := s.claimIndexJob(ctx, "")
		if err != nil {
			s.logger.Error("claiming an index job failed", "err", err)
			return ran
		}
		if !ok {
			return ran
		}
		s.runIndexJob(ctx, job)
		ran++
	}
	return ran
}

// IndexDocument runs docID's job now, even before its backoff ran out, unless another
// run holds its claim. It reports whether a job ran.
func (s *Service) IndexDocument(ctx context.Context, docID string) (bool, error) {
	job, ok, err := s.claimIndexJob(ctx, docID)
	if err != nil || !ok {
		return false, err
	}
	s.runIndexJob(ctx, job)
	return true, nil
}

// claimIndexJob claims the next due job, or docID's job whatever its backoff when docID
// is given. A claim held by a live run (younger than indexLease) is left alone.
func (s *Service) claimIndexJob(ctx context.Context, docID string) (indexJob, bool, error) {
	var docArg any
	if docID != "" {
		docArg = docID
	}
	var job indexJob
	err := s.db.Pool().QueryRow(ctx, `
		update knowledge.index_job j
		set claimed_at = now(), updated_at = now()
		where j.document_id = (
		  select q.document_id from knowledge.index_job q
		  where (q.claimed_at is null or q.claimed_at < now() - make_interval(secs => $1))
		    and (case when $2::uuid is null then q.next_attempt_at <= now() else q.document_id = $2::uuid end)
		  order by q.next_attempt_at
		  limit 1
		  for update skip locked
		)
		returning j.document_id::text, j.generation, j.graph, j.replace_graph, j.graph_done, j.attempts, j.graph_attempts
	`, indexLease.Seconds(), docArg).Scan(&job.docID, &job.generation, &job.graph, &job.replaceGraph, &job.graphDone, &job.attempts, &job.graphAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return indexJob{}, false, nil
	}
	if err != nil {
		return indexJob{}, false, err
	}
	return job, true, nil
}

// runIndexJob embeds the job's chunks, writes its graph links and records the outcome.
// A transient failure of either service schedules a retry; nothing here ever removes the
// document or its text.
func (s *Service) runIndexJob(ctx context.Context, job indexJob) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("index job panicked", "document_id", job.docID, "panic", r)
			s.retryIndexJob(context.WithoutCancel(ctx), job, "internal error while indexing", false)
		}
	}()

	refused, err := s.embedPending(ctx, job)
	switch {
	case errors.Is(err, errSuperseded):
		return
	case err != nil:
		if ctx.Err() != nil {
			// Shutting down: the claim is released at the next start.
			return
		}
		s.logger.Warn("embedding a queued document failed, will retry", "document_id", job.docID, "attempt", job.attempts+1, "err", err)
		s.retryIndexJob(ctx, job, err.Error(), false)
		return
	}

	outcome := GraphOutcome{Status: graphUnchanged}
	if !job.graphDone {
		outcome = s.graphForJob(ctx, job)
		if ctx.Err() != nil {
			return
		}
		if outcome.Status == "failed" && outcome.retry && job.graphAttempts+1 < maxGraphAttempts {
			s.logger.Warn("graph links of a queued document failed, will retry", "document_id", job.docID, "attempt", job.graphAttempts+1, "detail", outcome.Detail)
			s.retryGraph(ctx, job, outcome)
			return
		}
	}
	s.finishIndexJob(ctx, job, refused, outcome)
}

// embedPending embeds the job's chunks that have no vector yet, batch by batch, each
// batch stored as soon as it is back. A chunk the embedding service refuses for good
// (too many tokens) is skipped and named in refused; the others still get their vector.
// Any other failure ends the run with an error (the caller retries later), keeping the
// batches already stored.
func (s *Service) embedPending(ctx context.Context, job indexJob) (refused string, err error) {
	rows, err := s.db.Pool().Query(ctx, `select id::text, chunk_index, content from knowledge.index_pending_chunks($1::uuid)`, job.docID)
	if err != nil {
		return "", fmt.Errorf("read pending chunks: %w", err)
	}
	var (
		ids      []string
		indexes  []int
		contents []string
	)
	for rows.Next() {
		var (
			id, content string
			index       int
		)
		if err := rows.Scan(&id, &index, &content); err != nil {
			rows.Close()
			return "", fmt.Errorf("read pending chunks: %w", err)
		}
		ids, indexes, contents = append(ids, id), append(indexes, index), append(contents, content)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("read pending chunks: %w", err)
	}

	var refusedNotes []string
	for start := 0; start < len(ids); start += indexBatch {
		end := min(start+indexBatch, len(ids))
		embedStart := time.Now()
		vectors, refusedAt, err := s.embedSkippingRefused(ctx, contents[start:end])
		latency.Default.Since("index.embed_batch", embedStart)
		if err != nil {
			return "", err
		}
		for _, i := range refusedAt {
			refusedNotes = append(refusedNotes, fmt.Sprintf("chunk %d (%d characters)", indexes[start+i]+1, utf8.RuneCountInString(contents[start+i])))
		}
		if err := s.storeVectors(ctx, job, ids[start:end], vectors); err != nil {
			return "", err
		}
	}
	if len(refusedNotes) > 0 {
		return fmt.Sprintf("%s: %s — found by full text, not by meaning; split it and update the document", ErrChunkTooLarge, strings.Join(refusedNotes, ", ")), nil
	}
	return "", nil
}

// embedSkippingRefused embeds texts and returns one vector per text, nil for a text the
// service refuses as too large (its position is in refused). The embedding client
// already isolates the refused input, so each refusal costs one more call.
func (s *Service) embedSkippingRefused(ctx context.Context, texts []string) ([][]float32, []int, error) {
	vectors := make([][]float32, len(texts))
	pending := make([]int, len(texts))
	for i := range pending {
		pending[i] = i
	}
	var refused []int
	for len(pending) > 0 {
		batch := make([]string, len(pending))
		for i, p := range pending {
			batch[i] = texts[p]
		}
		got, err := s.embedder.Embed(ctx, batch)
		var tooLarge *embed.TooLargeError
		if errors.As(err, &tooLarge) && tooLarge.Index >= 0 && tooLarge.Index < len(pending) {
			refused = append(refused, pending[tooLarge.Index])
			pending = append(pending[:tooLarge.Index:tooLarge.Index], pending[tooLarge.Index+1:]...)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("embed chunks: %w", err)
		}
		if len(got) != len(pending) {
			return nil, nil, fmt.Errorf("embed chunks: %d vectors for %d inputs", len(got), len(pending))
		}
		for i, p := range pending {
			vectors[p] = got[i]
		}
		break
	}
	return vectors, refused, nil
}

// lockJob locks the job row inside tx and reports whether it is still the generation
// job claimed. gone is true when the row no longer exists (the document was removed).
//
// It first takes the document's advisory lock, the one every update holds for its
// whole transaction (updateChunks): an update locks the document row, deletes chunks
// and then re-queues the job, while the worker locked the job and then wrote chunks
// and the document. Both now queue on the same lock first, so neither can hold one
// row the other waits for (deadlock).
func lockJob(ctx context.Context, tx pgx.Tx, job indexJob) (current, gone bool, err error) {
	if err := lockDocument(ctx, tx, job.docID); err != nil {
		return false, false, err
	}
	var generation int64
	err = tx.QueryRow(ctx, `select generation from knowledge.index_job where document_id = $1::uuid for update`, job.docID).Scan(&generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, true, nil
	}
	if err != nil {
		return false, false, err
	}
	return generation == job.generation, false, nil
}

// lockDocument takes docID's transaction-scoped advisory lock, which serializes
// every writer of one document: updates, purges and the index worker.
func lockDocument(ctx context.Context, tx pgx.Tx, docID string) error {
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1::text, 0))`, docID); err != nil {
		return fmt.Errorf("lock document: %w", err)
	}
	return nil
}

// storeVectors writes one batch of vectors (nil ones are skipped) and renews the claim,
// only while the job is still the current generation. The chunk ids come from the
// claimed generation: an update deletes those rows with the old text, so a vector can
// never be written next to text it was not computed from.
func (s *Service) storeVectors(ctx context.Context, job indexJob, ids []string, vectors [][]float32) error {
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return fmt.Errorf("store vectors: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	current, _, err := lockJob(ctx, tx, job)
	if err != nil {
		return fmt.Errorf("store vectors: %w", err)
	}
	if !current {
		return errSuperseded
	}
	for i, id := range ids {
		if vectors[i] == nil {
			continue
		}
		if _, err := tx.Exec(ctx, `
			update public.document_chunks set embedding = $1::vector
			where id = $2::uuid and document_id = $3::uuid
		`, embed.VectorLiteral(vectors[i]), id, job.docID); err != nil {
			return fmt.Errorf("store vectors: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `update knowledge.index_job set claimed_at = now(), updated_at = now() where document_id = $1::uuid`, job.docID); err != nil {
		return fmt.Errorf("renew index claim: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("store vectors: %w", err)
	}
	return nil
}

// graphForJob writes the job's graph links under the document's current title.
func (s *Service) graphForJob(ctx context.Context, job indexJob) GraphOutcome {
	var title string
	if err := s.db.Pool().QueryRow(ctx, `select title from public.documents where id = $1::uuid`, job.docID).Scan(&title); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Removed meanwhile; finishIndexJob sees the job gone and stops.
			return GraphOutcome{Status: graphUnchanged}
		}
		return GraphOutcome{Status: "failed", Detail: fmt.Sprintf("read document title: %s", err), retry: true}
	}
	meta := Meta{Title: title}
	if job.graph != nil {
		var p graphPayload
		if err := json.Unmarshal(job.graph, &p); err != nil {
			return GraphOutcome{Status: "failed", Detail: fmt.Sprintf("stored extraction unreadable: %s", err)}
		}
		meta.GraphEntities, meta.GraphRelations, meta.GraphExtractionProvided = p.Entities, p.Relations, true
	}
	defer latency.Default.Since("index.graph", time.Now())
	return s.enrichGraph(ctx, job.docID, meta, job.replaceGraph)
}

// backoff is the wait before attempt n+1 after n failed ones: doubling from backoffBase
// up to backoffMax.
func backoff(failed int) time.Duration {
	d := backoffBase
	for i := 1; i < failed && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}

// retryIndexJob records a failed attempt and schedules the next one. The error shows on
// the document (index_status_detail) while it stays indexing.
func (s *Service) retryIndexJob(ctx context.Context, job indexJob, reason string, graphOnly bool) {
	err := s.inJobTx(ctx, job, func(tx pgx.Tx) error {
		counter, failed := "attempts", job.attempts+1
		if graphOnly {
			counter, failed = "graph_attempts", job.graphAttempts+1
		}
		if _, err := tx.Exec(ctx, `
			update knowledge.index_job
			set `+counter+` = `+counter+` + 1, next_attempt_at = now() + make_interval(secs => $2),
			    claimed_at = null, last_error = $3, updated_at = now()
			where document_id = $1::uuid
		`, job.docID, backoff(failed).Seconds(), reason); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update public.documents set index_status_detail = $2 where id = $1::uuid`,
			job.docID, fmt.Sprintf("attempt %d failed, retrying: %s", failed, reason))
		return err
	})
	if err != nil {
		s.logger.Error("recording a failed index attempt failed", "document_id", job.docID, "err", err)
	}
}

// retryGraph records a failed graph attempt on the document at once (graph_status
// failed, as before the queue) and schedules the next one; the vectors are stored.
func (s *Service) retryGraph(ctx context.Context, job indexJob, outcome GraphOutcome) {
	if err := s.inJobTx(ctx, job, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			update public.documents
			set graph_status = 'failed', graph_status_detail = $2, graph_checked_at = now()
			where id = $1::uuid
		`, job.docID, outcome.Detail)
		return err
	}); err != nil {
		s.logger.Error("recording graph enrichment status failed", "document_id", job.docID, "err", err)
	}
	s.retryIndexJob(ctx, job, "graph database: "+outcome.Detail, true)
}

// finishIndexJob records the outcome on the document and removes the job, if it is still
// the current generation. refused, when not empty, marks the index failed for good.
func (s *Service) finishIndexJob(ctx context.Context, job indexJob, refused string, outcome GraphOutcome) {
	status, detail := IndexReady, any(nil)
	if refused != "" {
		status, detail = IndexFailed, refused
	}
	var gone bool
	tx, err := s.db.Pool().Begin(ctx)
	if err == nil {
		defer func() { _ = tx.Rollback(ctx) }()
		var current bool
		current, gone, err = lockJob(ctx, tx, job)
		switch {
		case err != nil, gone, !current:
		default:
			err = finishIn(ctx, tx, job.docID, status, detail, outcome)
			if err == nil {
				err = tx.Commit(ctx)
			}
		}
	}
	if err != nil {
		// The job keeps its claim and runs again when the lease ends: the vectors are
		// stored, the graph write is idempotent.
		s.logger.Error("finishing an index job failed", "document_id", job.docID, "err", err)
		return
	}
	if gone && outcome.Status == "ok" {
		// The document was removed for good while its graph links were written: take
		// them away again, as the removal itself did before them.
		s.dropGraphOfRemoved(ctx, job.docID)
	}
	if outcome.Status == "failed" {
		s.logger.Error("graph enrichment failed", "document_id", job.docID, "detail", outcome.Detail)
	}
	if refused != "" {
		s.logger.Error("a chunk was refused by the embedding service", "document_id", job.docID, "detail", refused)
	}
}

func finishIn(ctx context.Context, tx pgx.Tx, docID, status string, detail any, outcome GraphOutcome) error {
	if outcome.Status != graphUnchanged {
		var graphDetail any
		if outcome.Detail != "" {
			graphDetail = outcome.Detail
		}
		if _, err := tx.Exec(ctx, `
			update public.documents
			set graph_status = $2, graph_status_detail = $3, graph_checked_at = now()
			where id = $1::uuid
		`, docID, outcome.Status, graphDetail); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `update public.documents set index_status = $2, index_status_detail = $3 where id = $1::uuid`, docID, status, detail); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `delete from knowledge.index_job where document_id = $1::uuid`, docID)
	return err
}

func (s *Service) dropGraphOfRemoved(ctx context.Context, docID string) {
	if s.graphClient == nil {
		return
	}
	var exists bool
	if err := s.db.Pool().QueryRow(ctx, `select exists(select 1 from public.documents where id = $1::uuid)`, docID).Scan(&exists); err != nil || exists {
		return
	}
	if err := s.graphClient.DeleteDocument(ctx, docID); err != nil {
		s.logger.Error("delete graph edges failed", "document_id", docID, "err", err)
	}
}

// inJobTx runs fn in a transaction on the backend's own connection while the job is
// still the current generation; a superseded or removed job is left alone.
func (s *Service) inJobTx(ctx context.Context, job indexJob, fn func(tx pgx.Tx) error) error {
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	current, _, err := lockJob(ctx, tx, job)
	if err != nil || !current {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
