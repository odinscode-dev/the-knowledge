package rlstest

import (
	"errors"
	"log/slog"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// a document in the trash is gone for everyone, administrators included,
// in every set the database hands out; restoring brings back exactly what each
// caller saw before; who may trash, restore and purge.

func trashService(t *testing.T) *ingest.Service {
	t.Helper()
	return ingest.New(testDB, fakeEmbedder(t), nil, nil, nil, slog.Default(), 1000, 100, 800)
}

// countAs counts the rows the query returns to the caller under RLS.
func countAs(t *testing.T, uid, query string, args ...any) int {
	t.Helper()
	var n int
	err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx(), query, args...).Scan(&n)
	})
	if err != nil {
		t.Fatalf("%s as %s: %v", query, uid, err)
	}
	return n
}

func TestTrash_HiddenFromEveryoneEverywhere(t *testing.T) {
	requireDB(t)
	f := newSearchFixture(t)
	emb, stub := newVecStub(t)
	searchSvc := search.New(testDB, emb, slog.Default(), 4, 50)
	svc := trashService(t)
	admin := f.callers["admin"]

	// Each caller's view before anything is trashed.
	type view struct{ read, searched []string }
	snapshot := func(uid string) view {
		var v view
		for _, doc := range f.docs {
			if canReadDocument(t, uid, doc) {
				v.read = append(v.read, doc)
			}
		}
		stub.set(f.near)
		results, _, err := searchSvc.Search(ctx(), claims(uid), "search", f.term, 50, nil, nil, docfilter.Filter{})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		v.searched = distinctDocs(results)
		return v
	}
	before := map[string]view{}
	for name, uid := range f.callers {
		before[name] = snapshot(uid)
		if len(before[name].read) == 0 {
			t.Fatalf("%s sees no fixture document; the test would prove nothing", name)
		}
	}

	hiddenFor := func(uid string) int {
		t.Helper()
		var hidden int
		err := pgx.BeginFunc(ctx(), testDB.Pool(), func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx(), "select set_config('request.jwt.claims', $1, true)", claims(uid)); err != nil {
				return err
			}
			return tx.QueryRow(ctx(), `select knowledge.hidden_hits($1::vector, $2, 50, 0.001)`, nearLiteral(f.near), f.term).Scan(&hidden)
		})
		if err != nil {
			t.Fatalf("hidden_hits: %v", err)
		}
		return hidden
	}
	if hiddenFor(f.callers["outsider"]) == 0 {
		t.Fatal("the outsider has no hidden hits before trashing; the check below would prove nothing")
	}

	for _, doc := range f.docs {
		if err := svc.Trash(ctx(), claims(admin), doc); err != nil {
			t.Fatalf("trash %s: %v", doc, err)
		}
	}

	for name, uid := range f.callers {
		if got := countAs(t, uid, `select count(*) from public.documents where id = any($1::uuid[])`, f.docs); got != 0 {
			t.Errorf("%s reads %d trashed documents", name, got)
		}
		if got := countAs(t, uid, `select count(*) from public.document_chunks where document_id = any($1::uuid[])`, f.docs); got != 0 {
			t.Errorf("%s reads %d chunks of trashed documents", name, got)
		}
		if got := countAs(t, uid, `select count(*) from public.document_departments where document_id = any($1::uuid[])`, f.docs); got != 0 {
			t.Errorf("%s reads %d department links of trashed documents", name, got)
		}
		if got := countAs(t, uid, `select count(*) from knowledge.visible_document_ids() v where v = any($1::uuid[])`, f.docs); got != 0 {
			t.Errorf("%s: visible_document_ids holds %d trashed documents", name, got)
		}
		for _, arm := range []struct {
			name, query string
			vec         []float32
		}{{"full text", f.term, f.far}, {"vector", "nichtszutreffen", f.near}} {
			stub.set(arm.vec)
			results, _, err := searchSvc.Search(ctx(), claims(uid), "search", arm.query, 50, nil, nil, docfilter.Filter{})
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			for _, doc := range distinctDocs(results) {
				if slices.Contains(f.docs, doc) {
					t.Errorf("%s: the %s search returns trashed document %s", name, arm.name, doc)
				}
			}
		}
		// The security shadow query must not count a trashed document as hidden (the
		// distance is tiny so the vector arm only reaches the fixture's own chunks).
		if !f.seesAll[uid] {
			if hidden := hiddenFor(uid); hidden != 0 {
				t.Errorf("%s: hidden_hits counts %d trashed documents", name, hidden)
			}
		}
	}
	if got := countAs(t, admin, `select count(*) from knowledge.list_trash() where id = any($1::uuid[])`, f.docs); got != len(f.docs) {
		t.Errorf("admin's trash lists %d of %d documents", got, len(f.docs))
	}

	for _, doc := range f.docs {
		if err := svc.Restore(ctx(), claims(admin), doc); err != nil {
			t.Fatalf("restore %s: %v", doc, err)
		}
	}
	for name, uid := range f.callers {
		after := snapshot(uid)
		if !slices.Equal(after.read, before[name].read) || !slices.Equal(after.searched, before[name].searched) {
			t.Errorf("%s: after restore reads %v and finds %v, before %v and %v", name, after.read, after.searched, before[name].read, before[name].searched)
		}
	}
}

func TestTrash_WhoMayDoWhat(t *testing.T) {
	requireDB(t)
	svc := trashService(t)
	admin := newUser(t, "admin")
	author := newUser(t, "user2")
	other := newUser(t, "user2")
	public := reservedDeptID(t, "public")

	own := newDocument(t, "trash-own", author, true, public)
	foreign := newDocument(t, "trash-foreign", author, true, public)

	// Visible but not theirs: not the creator, not admin.
	if err := svc.Trash(ctx(), claims(other), foreign); !errors.Is(err, ingest.ErrNotOwner) {
		t.Fatalf("a stranger trashing a visible document: %v, want ErrNotOwner", err)
	}
	if err := svc.Trash(ctx(), claims(other), "00000000-0000-4000-8000-000000000000"); !errors.Is(err, ingest.ErrNotFound) {
		t.Fatalf("trashing a missing document: %v, want ErrNotFound", err)
	}
	if err := svc.Trash(ctx(), claims(author), own); err != nil {
		t.Fatalf("the creator trashing: %v", err)
	}
	if canReadDocument(t, author, own) || canReadDocument(t, admin, own) {
		t.Fatal("a trashed document is still readable")
	}
	// A second trash finds nothing.
	if err := svc.Trash(ctx(), claims(author), own); !errors.Is(err, ingest.ErrNotFound) {
		t.Fatalf("trashing twice: %v, want ErrNotFound", err)
	}

	list := func(uid string) []string {
		docs, err := svc.ListTrash(ctx(), claims(uid))
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, d := range docs {
			ids = append(ids, d.ID)
		}
		return ids
	}
	if got := list(author); !slices.Contains(got, own) {
		t.Errorf("the creator's trash lacks their document: %v", got)
	}
	if got := list(admin); !slices.Contains(got, own) {
		t.Errorf("the admin's trash lacks it: %v", got)
	}
	if got := list(other); slices.Contains(got, own) {
		t.Errorf("a stranger sees somebody else's trash: %v", got)
	}

	if err := svc.Restore(ctx(), claims(other), own); !errors.Is(err, ingest.ErrNotInTrash) {
		t.Fatalf("a stranger restoring: %v, want ErrNotInTrash", err)
	}
	if err := svc.PurgeTrashed(ctx(), claims(author), own); !errors.Is(err, ingest.ErrNotAdmin) {
		t.Fatalf("the creator purging: %v, want ErrNotAdmin", err)
	}
	if err := svc.PurgeTrashed(ctx(), claims(admin), foreign); !errors.Is(err, ingest.ErrNotInTrash) {
		t.Fatalf("purging a document that is not in the trash: %v, want ErrNotInTrash", err)
	}
	if err := svc.Restore(ctx(), claims(author), own); err != nil {
		t.Fatalf("the creator restoring: %v", err)
	}
	if !canReadDocument(t, author, own) {
		t.Fatal("a restored document is not readable")
	}

	// Purge, as admin: the rows are gone, the audit has the three events.
	seedChunk(t, own, 0)
	if err := svc.Trash(ctx(), claims(admin), own); err != nil {
		t.Fatal(err)
	}
	if err := svc.PurgeTrashed(ctx(), claims(admin), own); err != nil {
		t.Fatalf("admin purging: %v", err)
	}
	var docs int
	if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from public.documents where id = $1::uuid`, own).Scan(&docs); err != nil {
		t.Fatal(err)
	}
	if docs != 0 || countChunks(t, own) != 0 {
		t.Errorf("after purge: %d document rows, %d chunks, want none", docs, countChunks(t, own))
	}
	var actions []string
	rows, err := adminDB.Pool().Query(ctx(), `select action from audit.event where target_id = $1::uuid order by occurred_at, id`, own)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, a)
	}
	rows.Close()
	if want := []string{"trash", "restore", "trash", "purge"}; !slices.Equal(actions, want) {
		t.Errorf("audit actions %v, want %v", actions, want)
	}
}

func TestTrash_Retention(t *testing.T) {
	requireDB(t)
	svc := trashService(t)
	author := newUser(t, "user2")
	public := reservedDeptID(t, "public")
	setRetention := func(days int) {
		t.Helper()
		if _, err := adminDB.Pool().Exec(ctx(), `update public.app_settings set trash_retention_days = $1 where id`, days); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { setRetention(30) })
	exists := func(doc string) bool {
		var n int
		if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from public.documents where id = $1::uuid`, doc).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}

	old := newDocument(t, "trash-old", author, true, public)
	recent := newDocument(t, "trash-recent", author, true, public)
	for _, d := range []string{old, recent} {
		if err := svc.Trash(ctx(), claims(author), d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set deleted_at = now() - interval '31 days' where id = $1::uuid`, old); err != nil {
		t.Fatal(err)
	}
	if n := svc.PurgeExpired(ctx()); n < 1 {
		t.Fatalf("the retention run removed %d documents, want at least the old one", n)
	}
	if exists(old) {
		t.Error("a document past its retention is still there")
	}
	if !exists(recent) {
		t.Error("a document inside its retention was removed")
	}

	// A shorter retention counts from the moment of deleting.
	setRetention(7)
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set deleted_at = now() - interval '8 days' where id = $1::uuid`, recent); err != nil {
		t.Fatal(err)
	}
	svc.PurgeExpired(ctx())
	if exists(recent) {
		t.Error("a document past a shortened retention is still there")
	}

	// 0 removes at once, on the delete itself.
	setRetention(0)
	instant := newDocument(t, "trash-instant", author, true, public)
	if err := svc.Trash(ctx(), claims(author), instant); err != nil {
		t.Fatal(err)
	}
	if exists(instant) {
		t.Error("with a retention of 0 the document is still there after deleting")
	}
}

func TestTrash_FunctionGrants(t *testing.T) {
	requireDB(t)
	for fn, want := range map[string]map[string]bool{
		"knowledge.trash_document(uuid)":         {"authenticated": true, "anon": false, "ks_app": false},
		"knowledge.restore_document(uuid)":       {"authenticated": true, "anon": false, "ks_app": false},
		"knowledge.list_trash()":                 {"authenticated": true, "anon": false, "ks_app": false},
		"knowledge.purge_trashed_document(uuid)": {"authenticated": true, "anon": false, "ks_app": false},
		"knowledge.purge_expired_trash(int)":     {"authenticated": false, "anon": false, "ks_app": true},
		"knowledge.trashed_document_ids()":       {"authenticated": true, "anon": false, "ks_app": true},
	} {
		for role, allowed := range want {
			var got bool
			if err := adminDB.Pool().QueryRow(ctx(), `select has_function_privilege($1, $2, 'execute')`, role, fn).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != allowed {
				t.Errorf("%s may execute %s = %v, want %v", role, fn, got, allowed)
			}
		}
	}
}
