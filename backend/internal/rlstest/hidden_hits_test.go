package rlstest

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// the security shadow query is knowledge.hidden_hits, run in the
// background after the search answered. It counts the documents among the
// best candidates of the query (vector and full text, each the candidate
// pool) that the caller may not see — "at least this many", no longer the
// exact number in the whole corpus.

// eventsOf returns the hidden counts recorded for a user, oldest first.
func eventsOf(t *testing.T, uid string) []int {
	t.Helper()
	rows, err := adminDB.Pool().Query(ctx(),
		`select hidden_count from audit.security_event where supabase_user_id = $1::uuid order by id`, uid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// hiddenByOracle counts the fixture documents a shadow query may report for
// the caller: currently valid (not expired, not lapsed) and not visible to
// them by can_access_document.
func (f *searchFixture) hiddenByOracle(t *testing.T, uid string) int {
	t.Helper()
	visible := visibleByOldRule(t, uid, f.docs)
	n := 0
	for _, d := range f.docs {
		if f.lapsed[d] || f.expired[d] || contains(visible, d) {
			continue
		}
		n++
	}
	return n
}

// TestHiddenHits_RecordsHiddenAmongBestCandidates: each arm on its own finds
// the hidden documents, and the recorded number is what the per-row rule
// says is hidden; callers who see everything record nothing.
func TestHiddenHits_RecordsHiddenAmongBestCandidates(t *testing.T) {
	requireDB(t)
	f := newSearchFixture(t)
	emb, stub := newVecStub(t)
	svc := search.New(testDB, emb, slog.Default(), 4, 50)
	nomatch := "nichtszutreffen" + strings.ReplaceAll(randSuffix(), "-", "")

	for name, uid := range f.callers {
		want := f.hiddenByOracle(t, uid)
		if f.seesAll[uid] {
			want = 0
		} else if want == 0 {
			t.Fatalf("%s: the oracle hides nothing, the fixture is wrong", name)
		}
		for _, arm := range []struct {
			name, query string
			vec         []float32
		}{{"full-text arm", f.term, f.far}, {"vector arm", nomatch, f.near}} {
			before := len(eventsOf(t, uid))
			stub.set(arm.vec)
			if _, _, err := svc.Search(ctx(), claims(uid), "search", arm.query, 10, nil, nil, docfilter.Filter{}); err != nil {
				t.Fatalf("%s: search: %v", name, err)
			}
			svc.Wait()
			events := eventsOf(t, uid)[before:]
			switch {
			case want == 0 && len(events) != 0:
				t.Errorf("%s, %s: %d security events, want none", name, arm.name, len(events))
			case want > 0 && (len(events) != 1 || events[0] != want):
				t.Errorf("%s, %s: events %v, want one with hidden_count %d", name, arm.name, events, want)
			}
		}
	}
}

// TestHiddenHits_OnlyAmongBestCandidates pins the meaning: a
// hidden document behind the candidate pool is not reported. 50 public
// chunks lie exactly on the query vector, a hidden one just behind them; with
// a pool of 50 nothing is recorded, with a pool of 60 it is.
func TestHiddenHits_OnlyAmongBestCandidates(t *testing.T) {
	requireDB(t)
	author := newUser(t, "admin")
	reader := newUser(t, "user2")
	public := reservedDeptID(t, "public")
	closed := newDepartment(t, "hidden-behind", "approved", "")
	dir := freshDirection()

	for i := 0; i < 50; i++ {
		id := newDocument(t, "candidate", author, true, public)
		if _, err := adminDB.Pool().Exec(ctx(),
			`insert into public.document_chunks (document_id, chunk_index, content, embedding) values ($1::uuid, 0, 'c', $2::vector)`,
			id, vecLiteral(dir)); err != nil {
			t.Fatal(err)
		}
	}
	hidden := newDocument(t, "behind", author, true, closed)
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_chunks (document_id, chunk_index, content, embedding) values ($1::uuid, 0, 'c', $2::vector)`,
		hidden, nearLiteral(dir)); err != nil {
		t.Fatal(err)
	}

	emb, stub := newVecStub(t)
	stub.set(dir)
	nomatch := "nichtszutreffen" + strings.ReplaceAll(randSuffix(), "-", "")
	for _, c := range []struct {
		pool int
		want []int
	}{{50, nil}, {60, []int{1}}} {
		before := len(eventsOf(t, reader))
		svc := search.New(testDB, emb, slog.Default(), 1, c.pool)
		if _, _, err := svc.Search(ctx(), claims(reader), "search", nomatch, 10, nil, nil, docfilter.Filter{}); err != nil {
			t.Fatalf("search: %v", err)
		}
		svc.Wait()
		if got := eventsOf(t, reader)[before:]; !equalInts(got, c.want) {
			t.Errorf("pool %d: events %v, want %v", c.pool, got, c.want)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestHiddenHits_SearchDoesNotWait: the security event table is locked, so the
// detector's write hangs until its own timeout. The search still answers at
// once and correctly; the detector gives up, records nothing, and Wait
// returns after its timeout.
func TestHiddenHits_SearchDoesNotWait(t *testing.T) {
	requireDB(t)
	f := newSearchFixture(t)
	emb, stub := newVecStub(t)
	stub.set(f.far)
	svc := search.New(testDB, emb, slog.Default(), 4, 50)
	member := f.callers["group member"]
	want := f.expected(t, member, nil)

	lock, err := adminDB.Pool().Begin(ctx())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx()) }()
	if _, err := lock.Exec(ctx(), `lock table audit.security_event in access exclusive mode`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	results, _, err := svc.Search(ctx(), claims(member), "search", f.term, 50, nil, nil, docfilter.Filter{})
	answered := time.Since(start)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if got := distinctDocs(results); !equal(got, want) {
		t.Errorf("results while the detector hangs:\n got  %v\n want %v", got, want)
	}
	if answered > time.Second {
		t.Errorf("search answered after %v, it waited for the detector", answered)
	}

	waitStart := time.Now()
	svc.Wait()
	waited := time.Since(waitStart)
	if err := lock.Rollback(ctx()); err != nil {
		t.Fatal(err)
	}
	// The control: the detector really was stuck behind the lock until its
	// timeout (otherwise the test proved nothing about waiting).
	if waited < time.Second {
		t.Errorf("Wait returned after %v: the detector was not blocked, the test proves nothing", waited)
	}
	if waited > 5*time.Second {
		t.Errorf("Wait returned after %v: the detector's timeout did not hold", waited)
	}
	if events := eventsOf(t, member); len(events) != 0 {
		t.Errorf("events %v: the timed-out write must not land", events)
	}
	t.Logf("search answered in %v, detector gave up after %v", answered, waited)
}

// TestHiddenHits_FailureDoesNotAffectSearch: the detector fails outright (its
// function may not be executed); the search answers as always.
func TestHiddenHits_FailureDoesNotAffectSearch(t *testing.T) {
	requireDB(t)
	f := newSearchFixture(t)
	emb, stub := newVecStub(t)
	stub.set(f.far)
	svc := search.New(testDB, emb, slog.Default(), 4, 50)
	member := f.callers["group member"]

	const fn = "knowledge.hidden_hits(public.vector, text, int, float8)"
	if _, err := adminDB.Pool().Exec(ctx(), `revoke execute on function `+fn+` from ks_app`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := adminDB.Pool().Exec(ctx(), `grant execute on function `+fn+` to ks_app`); err != nil {
			t.Errorf("restore grant: %v", err)
		}
	})

	results, _, err := svc.Search(ctx(), claims(member), "search", f.term, 50, nil, nil, docfilter.Filter{})
	svc.Wait()
	if err != nil {
		t.Fatalf("search failed with the detector: %v", err)
	}
	if got, want := distinctDocs(results), f.expected(t, member, nil); !equal(got, want) {
		t.Errorf("results with a failing detector:\n got  %v\n want %v", got, want)
	}
	if events := eventsOf(t, member); len(events) != 0 {
		t.Errorf("events %v with a failing detector", events)
	}
}

// TestHiddenHits_Grants: the function tells how many documents the caller may
// NOT see match a query. Only the backend's own role may call it, never a
// signed-in user directly. ks_app no longer reads the tables for it.
func TestHiddenHits_Grants(t *testing.T) {
	requireDB(t)
	const fn = "knowledge.hidden_hits(public.vector, text, int, float8)"
	for role, want := range map[string]bool{"ks_app": true, "authenticated": false, "anon": false} {
		var got bool
		if err := adminDB.Pool().QueryRow(ctx(), `select has_function_privilege($1, $2, 'execute')`, role, fn).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s may execute hidden_hits = %v, want %v", role, got, want)
		}
	}
	var public bool
	if err := adminDB.Pool().QueryRow(ctx(), `
		select exists (select 1 from pg_proc p, aclexplode(p.proacl) a
		               where p.oid = $1::regprocedure and a.grantee = 0)`, fn).Scan(&public); err != nil {
		t.Fatal(err)
	}
	if public {
		t.Errorf("PUBLIC may execute hidden_hits")
	}
	for _, c := range []struct{ table, column string }{
		{"public.document_chunks", "embedding"}, {"public.document_chunks", "fts"},
		{"public.documents", "valid_until"}, {"public.document_departments", "department_id"},
	} {
		var got bool
		if err := adminDB.Pool().QueryRow(ctx(),
			`select has_column_privilege('ks_app', $1, $2, 'select')`, c.table, c.column).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got {
			t.Errorf("ks_app still reads %s.%s", c.table, c.column)
		}
	}
}
