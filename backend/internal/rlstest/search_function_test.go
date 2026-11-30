package rlstest

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// the hybrid search runs in knowledge.search_chunks, a SECURITY DEFINER
// function. Row-level security does not apply inside it; its own visibility
// filter is the only gate. These tests are that gate's proof: against the
// per-row rule (can_access_document) as the oracle, against the search it
// replaced (legacyHybridSQL, run under RLS) for identical results, for a full
// candidate pool for a restricted caller, and for the shape of its plan.

// legacyHybridSQL is the hybrid search as it was before (commit 95a822f),
// verbatim: one statement under the caller's row-level security. It is kept
// here only as the reference the function must agree with.  =
// includeExpired, the other parameters as in knowledge.search_chunks.
var legacyHybridSQL = `
with vec as (
  select c.id, c.embedding <=> $1::vector as dist,
         row_number() over (order by c.embedding <=> $1::vector) as rnk
  from public.document_chunks c
  join public.documents d on d.id = c.document_id
  where c.embedding is not null
    and c.embedding <=> $1::vector <= $7
    and d.valid
    and (d.valid_from is null or d.valid_from <= now())
    and (d.valid_until is null or d.valid_until >= now() or $6)
    and ($8::uuid[] is null or exists (
      select 1 from public.document_departments dd
      where dd.document_id = d.id and dd.department_id = any ($8::uuid[])
    ))
    and not exists (
      select 1 from public.document_departments dd
      where dd.document_id = d.id and dd.department_id = any ($9::uuid[])
    )
    and ` + docfilter.SQL(10) + `
  order by c.embedding <=> $1::vector
  limit $4
),
fts_matches as (
  select c.id,
         ts_rank(c.fts, websearch_to_tsquery('simple', $2)) as rank,
         count(*) over () as total_matches
  from public.document_chunks c
  join public.documents d on d.id = c.document_id
  where c.fts @@ websearch_to_tsquery('simple', $2)
    and d.valid
    and (d.valid_from is null or d.valid_from <= now())
    and (d.valid_until is null or d.valid_until >= now() or $6)
    and ($8::uuid[] is null or exists (
      select 1 from public.document_departments dd
      where dd.document_id = d.id and dd.department_id = any ($8::uuid[])
    ))
    and not exists (
      select 1 from public.document_departments dd
      where dd.document_id = d.id and dd.department_id = any ($9::uuid[])
    )
    and ` + docfilter.SQL(10) + `
),
fts as (
  select id, row_number() over (order by rank desc) as rnk, total_matches
  from fts_matches
  order by rank desc
  limit $4
),
fused as (
  select coalesce(v.id, f.id) as id,
         v.dist as vector_distance,
         (coalesce(1.0 / ($5 + v.rnk), 0) + coalesce(1.0 / ($5 + f.rnk), 0))::float8 as score,
         f.total_matches as fts_total_matches
  from vec v
  full outer join fts f on v.id = f.id
)
select c.document_id::text, c.chunk_index, c.content, fused.score, fused.vector_distance,
       d.title, d.valid, (d.approved_at is not null), (d.rejected_at is not null), d.rejected_reason,
       d.created_by_name, d.approved_by_name, d.storage_path, d.storage_content_type,
       d.storage_preview_path, d.content_type, d.graph_status, d.graph_status_detail,
       fused.fts_total_matches, d.valid_until,
       (d.valid_until is not null and d.valid_until < now()) as expired,
       (select count(*) from public.document_chunks x where x.document_id = c.document_id)::int
from fused
join public.document_chunks c on c.id = fused.id
join public.documents d on d.id = c.document_id
order by fused.score desc, c.document_id, c.chunk_index
limit $3
`

// vecStub is an embedding server whose answer the test sets per search.
type vecStub struct {
	mu sync.Mutex
	v  []float32
}

func (s *vecStub) set(v []float32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.v = v
}

func newVecStub(t *testing.T) (*embed.Client, *vecStub) {
	t.Helper()
	stub := &vecStub{v: walsh(1)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		stub.mu.Lock()
		v := stub.v
		stub.mu.Unlock()
		out := make([][]float32, len(req.Inputs))
		for i := range out {
			out[i] = v
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return embed.New(srv.URL, embedDim), stub
}

// walsh returns a +-1 vector whose sign at position j is the parity of
// j & mask. Two different masks give orthogonal vectors (cosine distance 1),
// and every one of them is orthogonal to the constant vector the other tests
// embed with, so a test's documents stay out of every other test's vector arm.
func walsh(mask int) []float32 {
	v := make([]float32, embedDim)
	for j := range v {
		v[j] = 1
		if bitsSet(j&mask)%2 == 1 {
			v[j] = -1
		}
	}
	return v
}

func bitsSet(x int) int {
	n := 0
	for ; x != 0; x &= x - 1 {
		n++
	}
	return n
}

var (
	maskMu   sync.Mutex
	nextMask = 16
)

// freshDirection returns a direction no other test (and no earlier run of the
// same test in this process) has used.
func freshDirection() []float32 {
	maskMu.Lock()
	defer maskMu.Unlock()
	nextMask++
	return walsh(nextMask)
}

// nearLiteral is base plus a little noise, as a pgvector literal: cosine
// distance to base well below the search's cutoff.
func nearLiteral(base []float32) string {
	parts := make([]string, len(base))
	for j, x := range base {
		parts[j] = fmt.Sprintf("%g", x+float32(rand.Float64()*0.2-0.1))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func vecLiteral(v []float32) string {
	parts := make([]string, len(v))
	for j, x := range v {
		parts[j] = fmt.Sprintf("%g", x)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// searchFixture is a small corpus covering every visibility rule, each
// document with one chunk that carries the fixture's own term and an
// embedding near the fixture's own direction.
type searchFixture struct {
	term    string
	near    []float32
	far     []float32
	docs    []string
	callers map[string]string
	seesAll map[string]bool
	// lapsed are documents no search may return to anyone (invalidated by
	// hand, or not valid yet); expired ones only to admin/supervisor.
	lapsed  map[string]bool
	expired map[string]bool
	inOpen  map[string]bool
	open    string
	closedA string
}

func newSearchFixture(t *testing.T) *searchFixture {
	t.Helper()
	f := &searchFixture{
		term:    "suchprobe" + strings.ReplaceAll(randSuffix(), "-", ""),
		near:    freshDirection(),
		far:     freshDirection(),
		callers: map[string]string{},
		seesAll: map[string]bool{},
		lapsed:  map[string]bool{},
		expired: map[string]bool{},
		inOpen:  map[string]bool{},
	}
	admin := newUser(t, "admin")
	supervisor := newUser(t, "supervisor")
	manager := newUser(t, "user1") // owns a pending department
	member := newUser(t, "user2")  // in the group attached to open
	outsider := newUser(t, "user2")
	author := newUser(t, "user2") // owns drafts
	f.callers = map[string]string{
		"admin": admin, "supervisor": supervisor, "pending department owner": manager,
		"group member": member, "outsider": outsider, "draft author": author,
	}
	f.seesAll[admin], f.seesAll[supervisor] = true, true

	group := newGroup(t, "search-fn")
	addMember(t, member, group)
	public := reservedDeptID(t, "public")
	orphan := reservedDeptID(t, "orphan")
	f.open = newDepartment(t, "search-fn-open", "approved", "")
	attachGroup(t, f.open, group)
	f.closedA = newDepartment(t, "search-fn-closed-a", "approved", "")
	closedB := newDepartment(t, "search-fn-closed-b", "approved", "")
	pending := newDepartment(t, "search-fn-pending", "pending", manager)

	add := func(title, owner string, approved bool, dept string) string {
		id := newDocument(t, title, owner, approved, dept)
		if _, err := adminDB.Pool().Exec(ctx(),
			`insert into public.document_chunks (document_id, chunk_index, content, embedding)
			 values ($1::uuid, 0, $2, $3::vector)`,
			id, title+" "+f.term, nearLiteral(f.near)); err != nil {
			t.Fatalf("seed chunk: %v", err)
		}
		f.docs = append(f.docs, id)
		if dept == f.open {
			f.inOpen[id] = true
		}
		return id
	}
	for _, d := range []struct{ name, id string }{
		{"public", public}, {"orphan", orphan}, {"open", f.open}, {"closed-a", f.closedA}, {"closed-b", closedB}, {"pending", pending},
	} {
		add("approved-"+d.name, author, true, d.id)
	}
	add("draft-open", author, false, f.open)
	add("draft-of-member-open", member, false, f.open)
	add("draft-closed-a", author, false, f.closedA)
	both := add("approved-closed-a-and-open", author, true, f.closedA)
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)`,
		both, f.open); err != nil {
		t.Fatal(err)
	}
	f.inOpen[both] = true

	expiredOpen := add("expired-open", author, true, f.open)
	expiredClosed := add("expired-closed-a", author, true, f.closedA)
	invalid := add("invalid-open", author, true, f.open)
	future := add("future-public", author, true, public)
	if _, err := adminDB.Pool().Exec(ctx(),
		`update public.documents set valid_until = now() - interval '1 day' where id = any($1::uuid[])`,
		[]string{expiredOpen, expiredClosed}); err != nil {
		t.Fatal(err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set valid = false where id = $1::uuid`, invalid); err != nil {
		t.Fatal(err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set valid_from = now() + interval '1 day' where id = $1::uuid`, future); err != nil {
		t.Fatal(err)
	}
	f.expired[expiredOpen], f.expired[expiredClosed] = true, true
	f.lapsed[invalid], f.lapsed[future] = true, true
	return f
}

// expected is what a search may return to the caller, by the oracle: every
// fixture document can_access_document allows, minus the ones no search shows
// (and minus the expired ones, unless the caller sees everything).
func (f *searchFixture) expected(t *testing.T, uid string, keep func(doc string) bool) []string {
	t.Helper()
	var out []string
	for _, d := range visibleByOldRule(t, uid, f.docs) {
		if f.lapsed[d] || (f.expired[d] && !f.seesAll[uid]) {
			continue
		}
		if keep != nil && !keep(d) {
			continue
		}
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func distinctDocs(results []search.Result) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range results {
		if !seen[r.DocumentID] {
			seen[r.DocumentID] = true
			out = append(out, r.DocumentID)
		}
	}
	sort.Strings(out)
	return out
}

// TestSearchChunks_RestrictedCallerSeesNoForeignHits: through the production
// path (search.Service), each arm on its own, every caller gets exactly the
// documents the per-row rule lets them see: nothing foreign, nothing missing.
func TestSearchChunks_RestrictedCallerSeesNoForeignHits(t *testing.T) {
	requireDB(t)
	f := newSearchFixture(t)
	emb, stub := newVecStub(t)
	svc := search.New(testDB, emb, slog.Default(), 4, 50)

	run := func(uid, query string, vec []float32, include, exclude []string) []search.Result {
		t.Helper()
		stub.set(vec)
		results, _, err := svc.Search(ctx(), claims(uid), "search", query, 50, include, exclude, docfilter.Filter{})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		return results
	}
	arms := []struct {
		name  string
		query string
		vec   []float32
	}{
		// The term matches, the vector is orthogonal to every chunk (cut off).
		{"full-text arm", f.term, f.far},
		// The vector is near every chunk, the text matches nothing.
		{"vector arm", "nichtszutreffen" + strings.ReplaceAll(randSuffix(), "-", ""), f.near},
	}
	for name, uid := range f.callers {
		want := f.expected(t, uid, nil)
		if len(want) == 0 {
			t.Fatalf("%s: the oracle allows nothing, the fixture is wrong", name)
		}
		for _, arm := range arms {
			results := run(uid, arm.query, arm.vec, nil, nil)
			if got := distinctDocs(results); !equal(got, want) {
				t.Errorf("%s, %s: got %d documents, the per-row rule allows %d\n got  %v\n want %v", name, arm.name, len(got), len(want), got, want)
			}
			for _, r := range results {
				if r.Expired != f.expired[r.DocumentID] {
					t.Errorf("%s, %s: %s expired = %v, want %v", name, arm.name, r.DocumentID, r.Expired, f.expired[r.DocumentID])
				}
			}
		}
	}

	member := f.callers["group member"]
	admin := f.callers["admin"]
	for _, arm := range arms {
		// The exclude filter narrows WITHIN what the caller may see.
		got := distinctDocs(run(member, arm.query, arm.vec, nil, []string{f.open}))
		if want := f.expected(t, member, func(d string) bool { return !f.inOpen[d] }); !equal(got, want) {
			t.Errorf("group member, %s, open excluded:\n got  %v\n want %v", arm.name, got, want)
		}
		// An include filter never widens it: closed-a is not the member's.
		got = distinctDocs(run(member, arm.query, arm.vec, []string{f.closedA}, nil))
		if want := f.expected(t, member, func(d string) bool { return d == "" }); len(got) != 0 {
			t.Errorf("group member, %s, closed-a included: got %v, want %v (closed-a resolves to nothing for them)", arm.name, got, want)
		}
		// ... and narrows for the admin.
		var inClosedA []string
		if err := adminDB.Pool().QueryRow(ctx(),
			`select coalesce(array_agg(document_id::text), '{}') from public.document_departments where department_id = $1::uuid`,
			f.closedA).Scan(&inClosedA); err != nil {
			t.Fatal(err)
		}
		got = distinctDocs(run(admin, arm.query, arm.vec, []string{f.closedA}, nil))
		if want := f.expected(t, admin, func(d string) bool { return contains(inClosedA, d) }); !equal(got, want) {
			t.Errorf("admin, %s, closed-a included:\n got  %v\n want %v", arm.name, got, want)
		}
	}
}

// TestSearchChunks_SameResultsAsBefore: for every caller, each arm alone and
// both together, and the filters, the function returns the same rows, in the
// same order and with the same values, as the statement it replaced did under
// row-level security.
func TestSearchChunks_SameResultsAsBefore(t *testing.T) {
	requireDB(t)
	f := newSearchFixture(t)
	nomatch := "nichtszutreffen" + strings.ReplaceAll(randSuffix(), "-", "")

	collect := func(rows pgx.Rows) ([]string, error) {
		defer rows.Close()
		var out []string
		for rows.Next() {
			vals, err := rows.Values()
			if err != nil {
				return nil, err
			}
			out = append(out, fmt.Sprintf("%v", vals))
		}
		return out, rows.Err()
	}
	type variant struct {
		name             string
		include, exclude []string
		filter           docfilter.Filter
	}
	variants := []variant{
		{name: "no filter"},
		{name: "include open", include: []string{f.open}},
		{name: "exclude open", exclude: []string{f.open}},
		{name: "approved", filter: docfilter.Filter{Status: docfilter.StatusApproved}},
		{name: "pending", filter: docfilter.Filter{Status: docfilter.StatusPending}},
		{name: "expired", filter: docfilter.Filter{Validity: docfilter.ValidityExpired}},
		{name: "current", filter: docfilter.Filter{Validity: docfilter.ValidityCurrent}},
		{name: "without attachments", filter: docfilter.Filter{Attachments: docfilter.AttachmentsWithout}},
	}
	compared := 0
	for name, uid := range f.callers {
		for _, arm := range []struct {
			name, query string
			vec         []float32
		}{{"full text", f.term, f.far}, {"vector", nomatch, f.near}, {"both", f.term, f.near}} {
			for _, v := range variants {
				exclude := v.exclude
				if exclude == nil {
					exclude = []string{}
				}
				var before, after []string
				err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
					if err := search.ApplyVectorScanSettings(ctx(), tx); err != nil {
						return err
					}
					qvec := vecLiteral(arm.vec)
					args := append([]any{qvec, arm.query, 50, 50, 60, f.seesAll[uid], 0.55, v.include, exclude}, v.filter.Args()...)
					rows, err := tx.Query(ctx(), legacyHybridSQL, args...)
					if err != nil {
						return fmt.Errorf("legacy: %w", err)
					}
					if before, err = collect(rows); err != nil {
						return err
					}
					args = append([]any{qvec, arm.query, 50, 50, 60, 0.55, v.include, exclude}, v.filter.Args()...)
					rows, err = tx.Query(ctx(),
						`select * from knowledge.search_chunks($1::vector, $2, $3, $4, $5, $6, $7::uuid[], $8::uuid[], $9, $10, $11)`, args...)
					if err != nil {
						return fmt.Errorf("function: %w", err)
					}
					after, err = collect(rows)
					return err
				})
				if err != nil {
					t.Fatalf("%s, %s, %s: %v", name, arm.name, v.name, err)
				}
				if len(before) > 0 {
					compared++
				}
				if strings.Join(before, "\n") != strings.Join(after, "\n") {
					t.Errorf("%s, %s, %s: results differ\n before (%d rows) %v\n after  (%d rows) %v", name, arm.name, v.name, len(before), before, len(after), after)
				}
			}
		}
	}
	// Guard against comparing nothing with nothing.
	if compared < 50 {
		t.Errorf("only %d comparisons had any result, the fixture is too thin", compared)
	}
}

// TestSearchChunks_RestrictedCallerGetsFullPool: like
// TestVectorScan_RestrictedCallerGetsFullPool, but through the function: a
// caller who sees a third of the corpus still gets the whole candidate pool
// from the vector arm, all of it visible to them.
func TestSearchChunks_RestrictedCallerGetsFullPool(t *testing.T) {
	requireDB(t)
	author := newUser(t, "user2")
	restricted := newUser(t, "user2")
	group := newGroup(t, "fn-pool")
	addMember(t, restricted, group)
	open := newDepartment(t, "fn-pool-open", "approved", "")
	attachGroup(t, open, group)
	closedA := newDepartment(t, "fn-pool-closed-a", "approved", "")
	closedB := newDepartment(t, "fn-pool-closed-b", "approved", "")
	dir := freshDirection()

	visible := map[string]bool{}
	depts := []string{open, closedA, closedB}
	for i := 0; i < 300; i++ {
		id := newDocument(t, "fn-pool", author, true, depts[i%3])
		if i%3 == 0 {
			visible[id] = true
		}
		if _, err := adminDB.Pool().Exec(ctx(),
			`insert into public.document_chunks (document_id, chunk_index, content, embedding) values ($1::uuid, 0, 'c', $2::vector)`,
			id, nearLiteral(dir)); err != nil {
			t.Fatalf("seed chunk: %v", err)
		}
	}

	hits := func(iterative bool) []string {
		t.Helper()
		var docs []string
		err := testDB.WithUser(ctx(), claims(restricted), func(tx pgx.Tx) error {
			// 300 rows: without this the planner prefers the exact way (read
			// the visible chunks, sort them by distance), and the test would
			// prove nothing about the index. On a real corpus the index is
			// the cheaper way (bench).
			for _, stmt := range []string{`set local enable_seqscan = off`, `set local enable_sort = off`} {
				if _, err := tx.Exec(ctx(), stmt); err != nil {
					return err
				}
			}
			if iterative {
				if err := search.ApplyVectorScanSettings(ctx(), tx); err != nil {
					return err
				}
			}
			rows, err := tx.Query(ctx(),
				`select document_id from knowledge.search_chunks($1::vector, '', 50, 50, 60, 2.0, null, '{}', '', '', '')`,
				vecLiteral(dir))
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var d string
				if err := rows.Scan(&d); err != nil {
					return err
				}
				docs = append(docs, d)
			}
			return rows.Err()
		})
		if err != nil {
			t.Fatalf("search_chunks: %v", err)
		}
		return docs
	}

	got := hits(true)
	if len(got) != 50 {
		t.Errorf("restricted caller with iterative scan: %d hits, want the full pool of 50", len(got))
	}
	for _, d := range got {
		if !visible[d] {
			t.Errorf("restricted caller got %s, a document of a closed department", d)
		}
	}
	// The control: without the setting the index stops at ef_search (40)
	// candidates before the visibility filter.
	if n := len(hits(false)); n >= 50 {
		t.Errorf("without iterative scan: %d hits, want fewer than 50 (the control no longer shows the index at work)", n)
	} else {
		t.Logf("control: without iterative scan %d of 50", n)
	}
}

// TestSearchChunks_PlanUsesIndexes: the reason for the function is the plan
// inside it. auto_explain logs the plans of the statements the function runs.
// Sequential scans (and, for the arms, sorts) are switched off, so a tiny
// test table cannot make reading everything look cheaper than an index; what
// remains is whether an index path EXISTS. Under row-level security there is
// none for the full-text arm (`@@` is not leakproof), and the join of the hits
// went by hash over all chunks.
//
// For the admin: the full-text arm is a bitmap scan on the GIN index, the
// vector arm an HNSW index scan, the join of the hits a primary key lookup.
// For a caller who sees a few documents, reading exactly their chunks by
// document id (the visible set is a constant in the plan) is a legitimate
// alternative to both arm indexes; either way no arm reads all chunks.
func TestSearchChunks_PlanUsesIndexes(t *testing.T) {
	requireDB(t)
	f := newSearchFixture(t)
	addPlanFiller(t, f)

	byDocumentID := "Index Cond: (document_id = ANY ('{"
	for _, c := range []struct {
		who  string
		arms [][]string // each: at least one of these must be in the plan
	}{
		{"admin", [][]string{
			{"Bitmap Index Scan on document_chunks_fts_idx"},
			{"Index Scan using document_chunks_embedding_idx"},
		}},
		{"group member", [][]string{
			{"Bitmap Index Scan on document_chunks_fts_idx", byDocumentID},
			{"Index Scan using document_chunks_embedding_idx", byDocumentID},
		}},
	} {
		// The arms, with sorts off: otherwise reading a few hundred rows
		// and sorting them by distance beats the HNSW index on its cost.
		plan := functionPlan(t, f.callers[c.who], vecLiteral(f.near), f.term, "enable_sort")
		for _, anyOf := range c.arms {
			found := false
			for _, w := range anyOf {
				found = found || strings.Contains(plan, w)
			}
			if !found {
				t.Errorf("%s: plan has none of %q:\n%s", c.who, anyOf, plan)
			}
		}
		// The join of the hits, with sorts on (the final order needs one).
		joined := functionPlan(t, f.callers[c.who], vecLiteral(f.near), f.term)
		if !strings.Contains(joined, "Index Scan using document_chunks_pkey") {
			t.Errorf("%s: the hits are not fetched by primary key:\n%s", c.who, joined)
		}
		for _, p := range []string{plan, joined} {
			if strings.Contains(p, "Seq Scan on document_chunks") {
				t.Errorf("%s: plan has a sequential scan over the chunks:\n%s", c.who, p)
			}
		}
	}
}

// functionPlan runs knowledge.search_chunks as the caller with auto_explain
// on and sequential scans off and returns the plan of the search statement
// inside it. off names further planner methods to switch off.
func functionPlan(t *testing.T, uid, qvec, query string, off ...string) string {
	t.Helper()
	cfg := adminDB.Pool().Config().ConnConfig.Copy()
	var mu sync.Mutex
	var notices []string
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		mu.Lock()
		defer mu.Unlock()
		notices = append(notices, n.Message)
	}
	conn, err := pgx.ConnectConfig(ctx(), cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx())

	tx, err := conn.Begin(ctx())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx()) }()
	stmts := []string{
		`load 'auto_explain'`,
		`set local auto_explain.log_min_duration = 0`,
		`set local auto_explain.log_nested_statements = on`,
		`set local auto_explain.log_level = notice`,
		`set local client_min_messages = notice`,
		`set local enable_seqscan = off`,
		`set local hnsw.iterative_scan = 'strict_order'`,
	}
	for _, o := range off {
		stmts = append(stmts, `set local `+pgx.Identifier{o}.Sanitize()+` = off`)
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(ctx(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := tx.Exec(ctx(), `select set_config('role', 'authenticated', true), set_config('request.jwt.claims', $1, true)`, claims(uid)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx(),
		`select count(*) from knowledge.search_chunks($1::vector, $2, 10, 50, 60, 0.55, null, '{}', '', '', '')`,
		qvec, query).Scan(&n); err != nil {
		t.Fatalf("search_chunks: %v", err)
	}
	if n == 0 {
		t.Fatalf("the search found nothing, its plan would prove little")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, m := range notices {
		if strings.Contains(m, "with vec as") {
			return m
		}
	}
	t.Fatalf("no plan of the search statement among %d notices", len(notices))
	return ""
}

// TestSearchChunks_Grants: the function bypasses row-level security, so who
// may call it is part of the security: signed-in users only (as the authenticated
// role), never PUBLIC or the anonymous role.
func TestSearchChunks_Grants(t *testing.T) {
	requireDB(t)
	const fn = "knowledge.search_chunks(public.vector, text, int, int, int, float8, uuid[], uuid[], text, text, text)"
	for role, want := range map[string]bool{"authenticated": true, "anon": false} {
		var got bool
		if err := adminDB.Pool().QueryRow(ctx(), `select has_function_privilege($1, $2, 'execute')`, role, fn).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s may execute search_chunks = %v, want %v", role, got, want)
		}
	}
	var public bool
	if err := adminDB.Pool().QueryRow(ctx(), `
		select exists (select 1 from pg_proc p, aclexplode(p.proacl) a
		               where p.oid = $1::regprocedure and a.grantee = 0)`, fn).Scan(&public); err != nil {
		t.Fatal(err)
	}
	if public {
		t.Errorf("PUBLIC may execute search_chunks")
	}
	var definer bool
	var config []string
	if err := adminDB.Pool().QueryRow(ctx(), `select prosecdef, proconfig from pg_proc where oid = $1::regprocedure`, fn).Scan(&definer, &config); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"search_path=\"\"", "plan_cache_mode=force_custom_plan", "jit=off"} {
		if !contains(config, want) {
			t.Errorf("search_chunks lacks the setting %s (has %v)", want, config)
		}
	}
	if !definer {
		t.Errorf("search_chunks is not SECURITY DEFINER")
	}
}

// addPlanFiller adds the bulk a plan has to be judged on: 8,000 documents with
// three chunks each in a department only admin and supervisor reach, then ANALYZE
// (what autovacuum does in a live database). On the fixture's twenty rows the
// planner's choice between an index and a join is arbitrary, and a plan test on
// them says nothing about a real installation.
func addPlanFiller(t *testing.T, f *searchFixture) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := adminDB.Pool().Exec(context.Background(), `delete from public.documents where title like 'plan filler %'`); err != nil {
			t.Errorf("remove the plan filler: %v", err)
		}
		// The HNSW index keeps the removed rows until a vacuum; later tests judge its recall.
		if _, err := adminDB.Pool().Exec(context.Background(), `vacuum public.document_chunks, public.documents, public.document_departments`); err != nil {
			t.Errorf("vacuum after the plan filler: %v", err)
		}
		// Vacuum leaves a sparse graph in the HNSW index; rebuilt, it is what the later recall tests expect.
		if _, err := adminDB.Pool().Exec(context.Background(), `reindex index public.document_chunks_embedding_idx`); err != nil {
			t.Errorf("reindex after the plan filler: %v", err)
		}
	})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := adminDB.Pool().Exec(ctx(), q, args...); err != nil {
			t.Fatalf("plan filler: %v", err)
		}
	}
	exec(`with d as (
	        insert into public.documents (title, owner_user_id, approved_at)
	        select 'plan filler '||g, $1::uuid, now() from generate_series(1, 8000) g
	        returning id)
	      insert into public.document_departments (document_id, department_id) select id, $2::uuid from d`,
		f.callers["draft author"], f.closedA)
	exec(`insert into public.document_chunks (document_id, chunk_index, content, embedding)
	      select d.id, c, 'wort'||(random()*1000)::int||' allerwelt',
	             (select ('['||string_agg(((d.rn*7+c*13+i) % 17 / 17.0)::text, ',')||']')::vector from generate_series(1, 1024) i)
	      from (select id, row_number() over () rn from public.documents where title like 'plan filler %') d,
	           generate_series(0, 2) c`)
	exec(`analyze public.documents, public.document_chunks, public.document_departments`)
}
