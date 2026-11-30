package rlstest

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// queueEmbedder is an embedding service whose behaviour a test switches: "ok" answers
// with a vector whose first component is the input's length in characters (so a test
// can tell which text a stored vector was computed from), "fail" answers 503, "block"
// never answers until the test ends. An input containing "TOOLONG" is refused with 422,
// like the real service refuses a chunk over its token limit.
type queueEmbedder struct {
	mode    atomic.Value // string
	calls   atomic.Int32
	onCall  func() // runs before the answer, once, if set
	once    sync.Once
	release chan struct{}
	client  *embed.Client
}

func newQueueEmbedder(t *testing.T, mode string) *queueEmbedder {
	t.Helper()
	q := &queueEmbedder{release: make(chan struct{})}
	q.mode.Store(mode)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q.calls.Add(1)
		var req struct {
			Inputs []string `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		if q.onCall != nil {
			q.once.Do(q.onCall)
		}
		switch q.mode.Load().(string) {
		case "fail":
			http.Error(w, "model loading", http.StatusServiceUnavailable)
			return
		case "block":
			select {
			case <-q.release:
			case <-r.Context().Done():
			}
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		out := make([][]float32, len(req.Inputs))
		for i, in := range req.Inputs {
			if strings.Contains(in, "TOOLONG") {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"error":"Input validation error: inputs must have less than 8192 tokens","error_type":"Validation"}`))
				return
			}
			v := make([]float32, embedDim)
			v[0] = float32(utf8.RuneCountInString(in))
			v[1] = 1
			out[i] = v
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(func() {
		close(q.release)
		srv.Close()
	})
	q.client = embed.New(srv.URL, embedDim)
	return q
}

// queueWriter is a user1 who may file documents under a department of their own.
func queueWriter(t *testing.T) (userID, dept string) {
	t.Helper()
	userID = newUser(t, "user1")
	group := newGroup(t, "queue-writers")
	addMember(t, userID, group)
	dept = newDepartment(t, "Queue "+randSuffix(), "approved", "")
	attachGroup(t, dept, group)
	return userID, dept
}

type jobRow struct {
	exists      bool
	generation  int64
	attempts    int
	claimed     bool
	lastError   string
	due         bool
	hasGraph    bool
	replaceEdge bool
}

func indexJobOf(t *testing.T, docID string) jobRow {
	t.Helper()
	var j jobRow
	var lastError *string
	err := adminDB.Pool().QueryRow(ctx(), `
		select true, generation, attempts, claimed_at is not null, last_error, next_attempt_at <= now(),
		       graph is not null, replace_graph
		from knowledge.index_job where document_id = $1::uuid
	`, docID).Scan(&j.exists, &j.generation, &j.attempts, &j.claimed, &lastError, &j.due, &j.hasGraph, &j.replaceEdge)
	if err != nil && !strings.Contains(err.Error(), "no rows") {
		t.Fatalf("read index job: %v", err)
	}
	if lastError != nil {
		j.lastError = *lastError
	}
	return j
}

func indexStatusOf(t *testing.T, docID string) (status, detail string) {
	t.Helper()
	var d *string
	if err := adminDB.Pool().QueryRow(ctx(), `select index_status, index_status_detail from public.documents where id = $1::uuid`, docID).Scan(&status, &d); err != nil {
		t.Fatalf("read index status: %v", err)
	}
	if d != nil {
		detail = *d
	}
	return status, detail
}

// chunkVectors returns, per chunk in order, its content and the first component of its
// vector (-1 for none).
func chunkVectors(t *testing.T, docID string) (contents []string, firsts []float64) {
	t.Helper()
	rows, err := adminDB.Pool().Query(ctx(), `
		select content, coalesce((embedding::real[])[1], -1)
		from public.document_chunks where document_id = $1::uuid order by chunk_index
	`, docID)
	if err != nil {
		t.Fatalf("read chunks: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c string
		var f float64
		if err := rows.Scan(&c, &f); err != nil {
			t.Fatal(err)
		}
		contents, firsts = append(contents, c), append(firsts, f)
	}
	return contents, firsts
}

// TestIndexQueue_WriteAnswersBeforeEmbedding: add_knowledge does not wait for
// the embedding service — not even when it never answers — and the document is found by
// full text and read by id until its job ran; then every chunk has the vector of its own
// text and the document is ready.
func TestIndexQueue_WriteAnswersBeforeEmbedding(t *testing.T) {
	requireDB(t)
	writer, dept := queueWriter(t)
	blocked := newQueueEmbedder(t, "block")
	svc := ingest.New(testDB, blocked.client, nil, nil, nil, slog.Default(), 1000, 100, 800)

	word := "quokkaqueue" + randSuffix()
	chunks := make([]string, 0, 1500)
	for i := range 1500 {
		chunks = append(chunks, strings.Repeat("Absatz über Wasserstand. ", 20)+word+" "+strings.Repeat("x", i%7)+"\n")
	}
	chunks[len(chunks)-1] = strings.TrimRight(chunks[len(chunks)-1], "\n")
	text := strings.Join(chunks, "")

	writeCtx, cancel := context.WithTimeout(ctx(), 20*time.Second)
	defer cancel()
	started := time.Now()
	res, err := svc.Ingest(writeCtx, claims(writer), ingest.Meta{Title: "Pegel", Departments: []string{dept}, GraphExtractionProvided: true}, text, chunks, nil)
	took := time.Since(started)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	t.Logf("ingest of %d chunks took %s", len(chunks), took)
	if took > 5*time.Second {
		t.Errorf("ingest took %s, want an answer without waiting for the embedding service", took)
	}
	if n := blocked.calls.Load(); n != 0 {
		t.Errorf("the write called the embedding service %d times, want none", n)
	}
	if res.IndexStatus != ingest.IndexIndexing || res.GraphStatus != "disabled" || res.Chunks != len(chunks) {
		t.Errorf("result = %+v, want indexing, graph disabled, %d chunks", res, len(chunks))
	}
	if status, _ := indexStatusOf(t, res.DocumentID); status != ingest.IndexIndexing {
		t.Errorf("index_status = %q, want indexing", status)
	}
	if j := indexJobOf(t, res.DocumentID); !j.exists || j.generation != 1 || !j.hasGraph || j.replaceEdge {
		t.Errorf("job = %+v, want generation 1 with the (empty) extraction, not replacing", j)
	}

	// Found by its words and by id while nothing has a vector yet; the search's own
	// query embedding comes from a working service.
	working := newQueueEmbedder(t, "ok")
	searchSvc := search.New(testDB, working.client, slog.Default(), 4, 50)
	for _, q := range []string{word, res.DocumentID} {
		hits, _, err := searchSvc.Search(ctx(), claims(writer), "search", q, 10, nil, nil, docfilter.Filter{})
		if err != nil {
			t.Fatalf("search %q: %v", q, err)
		}
		found := false
		for _, h := range hits {
			found = found || h.DocumentID == res.DocumentID
		}
		if !found {
			t.Errorf("search %q before indexing: %d hits, none of them the document", q, len(hits))
		}
	}

	// The job runs on another instance — as after a restart — against a working service.
	worker := ingest.New(testDB, working.client, nil, nil, nil, slog.Default(), 1000, 100, 800)
	if ran, err := worker.IndexDocument(ctx(), res.DocumentID); err != nil || !ran {
		t.Fatalf("index job: ran=%v err=%v", ran, err)
	}
	contents, firsts := chunkVectors(t, res.DocumentID)
	for i := range contents {
		if firsts[i] != float64(utf8.RuneCountInString(contents[i])) {
			t.Fatalf("chunk %d: vector of a text with %v characters, want %d", i+1, firsts[i], utf8.RuneCountInString(contents[i]))
		}
	}
	if status, detail := indexStatusOf(t, res.DocumentID); status != ingest.IndexReady || detail != "" {
		t.Errorf("index status = %q (%q), want ready", status, detail)
	}
	if j := indexJobOf(t, res.DocumentID); j.exists {
		t.Errorf("job still queued after a successful run: %+v", j)
	}
	var graphStatus string
	if err := adminDB.Pool().QueryRow(ctx(), `select graph_status from public.documents where id = $1::uuid`, res.DocumentID).Scan(&graphStatus); err != nil || graphStatus != "disabled" {
		t.Errorf("graph_status = %q (%v), want disabled recorded by the job", graphStatus, err)
	}
}

// TestIndexQueue_EmbeddingFailureRetries: a failing embedding service never loses
// the document: the job stays, counts the attempt, records the error, waits (backoff)
// and succeeds once the service is back.
func TestIndexQueue_EmbeddingFailureRetries(t *testing.T) {
	requireDB(t)
	writer, dept := queueWriter(t)
	down := newQueueEmbedder(t, "fail")
	svc := ingest.New(testDB, down.client, nil, nil, nil, slog.Default(), 1000, 100, 800)

	res, err := svc.Ingest(ctx(), claims(writer), ingest.Meta{Title: "Ausfall", Departments: []string{dept}}, "Erster Absatz.\nZweiter Absatz.", []string{"Erster Absatz.\n", "Zweiter Absatz."}, nil)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if ran, err := svc.IndexDocument(ctx(), res.DocumentID); err != nil || !ran {
			t.Fatalf("attempt %d: ran=%v err=%v", attempt, ran, err)
		}
		j := indexJobOf(t, res.DocumentID)
		if !j.exists || j.attempts != attempt || j.claimed || j.due || !strings.Contains(j.lastError, "503") {
			t.Fatalf("after failed attempt %d: job = %+v, want it kept, unclaimed, waiting, with the error", attempt, j)
		}
		status, detail := indexStatusOf(t, res.DocumentID)
		if status != ingest.IndexIndexing || !strings.Contains(detail, "retrying") {
			t.Errorf("after failed attempt %d: index status %q (%q), want indexing with the error", attempt, status, detail)
		}
	}
	if n := countAs(t, writer, `select count(*) from public.documents where id = $1::uuid`, res.DocumentID); n != 1 {
		t.Fatalf("the document is gone for its writer after failed attempts")
	}

	down.mode.Store("ok")
	if ran, err := svc.IndexDocument(ctx(), res.DocumentID); err != nil || !ran {
		t.Fatalf("retry: ran=%v err=%v", ran, err)
	}
	if status, _ := indexStatusOf(t, res.DocumentID); status != ingest.IndexReady {
		t.Errorf("index status after the service came back = %q, want ready", status)
	}
	if _, firsts := chunkVectors(t, res.DocumentID); len(firsts) != 2 || firsts[0] < 0 || firsts[1] < 0 {
		t.Errorf("vectors after the retry: %v, want both chunks embedded", firsts)
	}
}

// TestIndexQueue_RestartReleasesClaims: a job whose run died with its process is
// not lost: a live claim keeps other runs off it, a new process releases it at start, and
// an old claim expires by itself.
func TestIndexQueue_RestartReleasesClaims(t *testing.T) {
	requireDB(t)
	writer, dept := queueWriter(t)
	emb := newQueueEmbedder(t, "ok")
	svc := ingest.New(testDB, emb.client, nil, nil, nil, slog.Default(), 1000, 100, 800)

	ingestOne := func(title string) string {
		t.Helper()
		res, err := svc.Ingest(ctx(), claims(writer), ingest.Meta{Title: title, Departments: []string{dept}}, "Inhalt.", []string{"Inhalt."}, nil)
		if err != nil {
			t.Fatalf("ingest: %v", err)
		}
		return res.DocumentID
	}

	// A run of the crashed process holds the claim.
	doc := ingestOne("Neustart")
	if _, err := adminDB.Pool().Exec(ctx(), `update knowledge.index_job set claimed_at = now() where document_id = $1::uuid`, doc); err != nil {
		t.Fatal(err)
	}
	if ran, err := svc.IndexDocument(ctx(), doc); err != nil || ran {
		t.Fatalf("claimed job: ran=%v err=%v, want it left to the run holding it", ran, err)
	}
	restarted := ingest.New(testDB, emb.client, nil, nil, nil, slog.Default(), 1000, 100, 800)
	if err := restarted.ReleaseIndexClaims(ctx()); err != nil {
		t.Fatalf("release claims: %v", err)
	}
	if ran, err := restarted.IndexDocument(ctx(), doc); err != nil || !ran {
		t.Fatalf("after restart: ran=%v err=%v", ran, err)
	}
	if status, _ := indexStatusOf(t, doc); status != ingest.IndexReady {
		t.Errorf("index status after restart = %q, want ready", status)
	}

	// A claim older than the lease is taken over without a restart.
	stale := ingestOne("Hängt")
	if _, err := adminDB.Pool().Exec(ctx(), `update knowledge.index_job set claimed_at = now() - interval '1 hour' where document_id = $1::uuid`, stale); err != nil {
		t.Fatal(err)
	}
	if ran, err := svc.IndexDocument(ctx(), stale); err != nil || !ran {
		t.Fatalf("stale claim: ran=%v err=%v, want it taken over", ran, err)
	}
	if status, _ := indexStatusOf(t, stale); status != ingest.IndexReady {
		t.Errorf("index status after a stale claim = %q, want ready", status)
	}
}

// TestIndexQueue_UpdateSupersedesPendingJob: an update replaces a pending job
// rather than queueing a second one, keeps the extraction a pending job had not written
// yet when it brings none of its own, and a run overtaken by an update writes nothing:
// no vector of the old text ever lands next to the new one.
func TestIndexQueue_UpdateSupersedesPendingJob(t *testing.T) {
	requireDB(t)
	writer, dept := queueWriter(t)
	emb := newQueueEmbedder(t, "ok")
	svc := ingest.New(testDB, emb.client, nil, nil, nil, slog.Default(), 1000, 100, 800)

	meta := ingest.Meta{
		Title: "Vertrag", Departments: []string{dept}, GraphExtractionProvided: true,
		GraphEntities: []graph.RawEntity{{ID: "e1", Name: "Muster GmbH", Type: "company"}},
	}
	res, err := svc.Ingest(ctx(), claims(writer), meta, "Alt.", []string{"Alt."}, nil)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	doc := res.DocumentID

	// A person corrects the text before the job ran: one job, next generation, the
	// agent's extraction kept, and the graph now replaces edges.
	if _, err := svc.Update(ctx(), claims(writer), doc, ingest.Meta{Title: "Vertrag"}, "Neu und länger.", []string{"Neu und länger."}); err != nil {
		t.Fatalf("update: %v", err)
	}
	var jobs int
	if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from knowledge.index_job where document_id = $1::uuid`, doc).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("jobs for the document = %d (%v), want 1", jobs, err)
	}
	if j := indexJobOf(t, doc); j.generation != 2 || !j.hasGraph || !j.replaceEdge {
		t.Errorf("superseding job = %+v, want generation 2 keeping the extraction, replacing edges", j)
	}

	// An update lands while a run is embedding: that run must not store its vectors.
	emb.onCall = func() {
		if _, err := svc.Update(ctx(), claims(writer), doc, ingest.Meta{Title: "Vertrag"}, "Dritte Fassung, noch länger.", []string{"Dritte Fassung, noch länger."}); err != nil {
			t.Errorf("update during the run: %v", err)
		}
	}
	if ran, err := svc.IndexDocument(ctx(), doc); err != nil || !ran {
		t.Fatalf("overtaken run: ran=%v err=%v", ran, err)
	}
	contents, firsts := chunkVectors(t, doc)
	if len(contents) != 1 || contents[0] != "Dritte Fassung, noch länger." || firsts[0] != -1 {
		t.Fatalf("after the overtaken run: chunks %q with vectors %v, want the newest text without a vector", contents, firsts)
	}
	if j := indexJobOf(t, doc); !j.exists || j.generation != 3 || j.claimed {
		t.Fatalf("after the overtaken run: job = %+v, want generation 3, unclaimed", j)
	}
	if status, _ := indexStatusOf(t, doc); status != ingest.IndexIndexing {
		t.Errorf("index status after the overtaken run = %q, want indexing", status)
	}

	if ran, err := svc.IndexDocument(ctx(), doc); err != nil || !ran {
		t.Fatalf("newest run: ran=%v err=%v", ran, err)
	}
	contents, firsts = chunkVectors(t, doc)
	if len(contents) != 1 || firsts[0] != float64(utf8.RuneCountInString(contents[0])) {
		t.Errorf("after the newest run: chunks %q with vectors %v, want the vector of the newest text", contents, firsts)
	}
	if status, _ := indexStatusOf(t, doc); status != ingest.IndexReady {
		t.Errorf("index status = %q, want ready", status)
	}
}

// TestIndexQueue_RefusedChunkFailsTheIndex: a chunk the embedding service refuses
// for good does not block the others or loop forever: they get their vectors, the
// document is marked failed naming the chunk, and it stays found by full text.
func TestIndexQueue_RefusedChunkFailsTheIndex(t *testing.T) {
	requireDB(t)
	writer, dept := queueWriter(t)
	emb := newQueueEmbedder(t, "ok")
	svc := ingest.New(testDB, emb.client, nil, nil, nil, slog.Default(), 1000, 100, 800)

	chunks := []string{"Kopf.\n", "Mitte TOOLONG.\n", "Schluss."}
	res, err := svc.Ingest(ctx(), claims(writer), ingest.Meta{Title: "Zu dicht", Departments: []string{dept}}, strings.Join(chunks, ""), chunks, nil)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if ran, err := svc.IndexDocument(ctx(), res.DocumentID); err != nil || !ran {
		t.Fatalf("index job: ran=%v err=%v", ran, err)
	}
	status, detail := indexStatusOf(t, res.DocumentID)
	if status != ingest.IndexFailed || !strings.Contains(detail, "chunk 2") {
		t.Errorf("index status = %q (%q), want failed naming chunk 2", status, detail)
	}
	if _, firsts := chunkVectors(t, res.DocumentID); firsts[0] < 0 || firsts[1] != -1 || firsts[2] < 0 {
		t.Errorf("vectors = %v, want all but the refused chunk", firsts)
	}
	if j := indexJobOf(t, res.DocumentID); j.exists {
		t.Errorf("a final failure stays queued: %+v", j)
	}
}

// TestIndexQueue_WorkerPicksUpWrites: the background worker runs a queued job
// by itself, woken by the write, without anyone calling it.
func TestIndexQueue_WorkerPicksUpWrites(t *testing.T) {
	requireDB(t)
	writer, dept := queueWriter(t)
	emb := newQueueEmbedder(t, "ok")
	svc := ingest.New(testDB, emb.client, nil, nil, nil, slog.Default(), 1000, 100, 800)
	runCtx, stop := context.WithCancel(ctx())
	done := make(chan struct{})
	go func() {
		svc.RunIndexQueue(runCtx)
		close(done)
	}()
	defer func() {
		stop()
		<-done
	}()

	res, err := svc.Ingest(ctx(), claims(writer), ingest.Meta{Title: "Von selbst", Departments: []string{dept}}, "Läuft im Hintergrund.", []string{"Läuft im Hintergrund."}, nil)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if status, _ := indexStatusOf(t, res.DocumentID); status == ingest.IndexReady {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the worker did not index the document within 15 s")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestIndexQueue_GraphWrittenLater: the caller's extraction reaches the graph
// from the queue, and the outcome is recorded on the document then.
func TestIndexQueue_GraphWrittenLater(t *testing.T) {
	g := requireGraph(t)
	writer, dept := queueWriter(t)
	emb := newQueueEmbedder(t, "ok")
	svc := ingest.New(testDB, emb.client, nil, nil, g, slog.Default(), 1000, 100, 800)

	company := "Queue Werke " + randSuffix()
	res, err := svc.Ingest(ctx(), claims(writer), ingest.Meta{
		Title: "Liefervertrag", Departments: []string{dept}, GraphExtractionProvided: true,
		GraphEntities:  []graph.RawEntity{{ID: "c", Name: company, Type: "company"}},
		GraphRelations: []graph.RawRelation{{From: "self", To: "c", Type: "supplier"}},
	}, "Lieferung durch die Werke.", []string{"Lieferung durch die Werke."}, nil)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if res.GraphStatus != "queued" {
		t.Errorf("graph status of the write = %q, want queued", res.GraphStatus)
	}
	if edges, err := g.DocumentEdges(ctx(), res.DocumentID); err != nil || len(edges) != 0 {
		t.Fatalf("edges before the job ran: %v (%v), want none", edges, err)
	}
	if ran, err := svc.IndexDocument(ctx(), res.DocumentID); err != nil || !ran {
		t.Fatalf("index job: ran=%v err=%v", ran, err)
	}
	edges, err := g.DocumentEdges(ctx(), res.DocumentID)
	if err != nil || len(edges) != 1 || edges[0].Type != "supplier" || edges[0].To.Name != company {
		t.Errorf("edges after the job = %+v (%v), want the supplier edge", edges, err)
	}
	var status string
	if err := adminDB.Pool().QueryRow(ctx(), `select graph_status from public.documents where id = $1::uuid`, res.DocumentID).Scan(&status); err != nil || status != "ok" {
		t.Errorf("recorded graph status = %q (%v), want ok", status, err)
	}
}
