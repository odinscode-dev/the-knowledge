package rlstest

import (
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// the read policies test membership in knowledge.visible_document_ids()
// (once per statement) instead of calling can_access_document per row. The old
// function is still in the database, so it serves as the oracle: for every
// caller and every document, each policy-filtered table must show exactly what
// can_access_document says, and the set function must agree with both.
func TestVisibilitySet_MatchesPerRowRule(t *testing.T) {
	requireDB(t)

	admin := newUser(t, "admin")
	supervisor := newUser(t, "supervisor")
	manager := newUser(t, "user1")  // owns a pending department
	member := newUser(t, "user2")   // in the group attached to deptA
	member2 := newUser(t, "user2")  // in the group attached to deptB
	outsider := newUser(t, "user2") // in no group
	author := newUser(t, "user2")   // in no group, owns drafts

	groupA := newGroup(t, "vis-a")
	groupB := newGroup(t, "vis-b")
	addMember(t, member, groupA)
	addMember(t, member2, groupB)

	public := reservedDeptID(t, "public")
	orphan := reservedDeptID(t, "orphan")
	deptA := newDepartment(t, "vis-a", "approved", "")
	deptB := newDepartment(t, "vis-b", "approved", "")
	deptNone := newDepartment(t, "vis-none", "approved", "")
	deptPending := newDepartment(t, "vis-pending", "pending", manager)
	attachGroup(t, deptA, groupA)
	attachGroup(t, deptB, groupB)

	var docs []string
	byName := map[string]string{}
	add := func(title, owner string, approved bool, dept string) string {
		id := newDocument(t, title, owner, approved, dept)
		byName[strings.TrimPrefix(title, "vis-")] = id
		seedChunk(t, id, 0)
		seedChunk(t, id, 1)
		docs = append(docs, id)
		return id
	}
	for _, d := range []struct {
		name string
		dept string
	}{{"public", public}, {"orphan", orphan}, {"a", deptA}, {"b", deptB}, {"none", deptNone}, {"pending", deptPending}} {
		add("vis-approved-"+d.name, author, true, d.dept)
		add("vis-draft-"+d.name, author, false, d.dept)
		add("vis-draft-of-member-"+d.name, member, false, d.dept)
	}
	// One document filed under two departments: visible through either.
	both := add("vis-both", author, true, deptNone)
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)`,
		both, deptA); err != nil {
		t.Fatal(err)
	}
	// Archived versions, with chunks, for a document in deptA.
	versioned := add("vis-versioned", author, true, deptA)
	var versionID string
	if err := adminDB.Pool().QueryRow(ctx(),
		`insert into public.document_versions (document_id, version_number, title, text, chunk_count)
		 values ($1::uuid, 1, 'v1', 'text', 1) returning id::text`, versioned).Scan(&versionID); err != nil {
		t.Fatalf("seed version: %v", err)
	}
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_version_chunks (version_id, chunk_index, content) values ($1::uuid, 0, 'c')`,
		versionID); err != nil {
		t.Fatalf("seed version chunk: %v", err)
	}

	callers := map[string]string{
		"admin": admin, "supervisor": supervisor, "user1 (pending dept owner)": manager,
		"user2 in group A": member, "user2 in group B": member2, "user2 no group": outsider,
		"user2 author of drafts": author,
	}
	for name, uid := range callers {
		want := visibleByOldRule(t, uid, docs)
		if len(want) == 0 && name != "user2 no group" && name != "user2 in group B" {
			t.Errorf("%s: the oracle finds no visible document, the fixture is wrong", name)
		}
		if got := visibleByQuery(t, uid, `select id::text from public.documents where id = any($1::uuid[])`, docs); !equal(got, want) {
			t.Errorf("%s: documents_read shows %d documents, can_access_document says %d\n got  %v\n want %v", name, len(got), len(want), got, want)
		}
		if got := visibleByQuery(t, uid, `select distinct document_id::text from public.document_chunks where document_id = any($1::uuid[])`, docs); !equal(got, want) {
			t.Errorf("%s: document_chunks_read differs from can_access_document\n got  %v\n want %v", name, got, want)
		}
		if got := visibleByQuery(t, uid, `select distinct document_id::text from public.document_departments where document_id = any($1::uuid[])`, docs); !equal(got, want) {
			t.Errorf("%s: document_departments_read differs from can_access_document\n got  %v\n want %v", name, got, want)
		}
		if got := visibleByQuery(t, uid, `select knowledge.visible_document_ids()::text intersect select unnest($1::text[])`, docs); !equal(got, want) {
			t.Errorf("%s: visible_document_ids() differs from can_access_document\n got  %v\n want %v", name, got, want)
		}
		// Version chunks follow their document; only the versioned one has any.
		seesVersioned := contains(want, versioned)
		var n int
		if err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
			return tx.QueryRow(ctx(), `select count(*) from public.document_version_chunks where version_id = $1::uuid`, versionID).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		if (n == 1) != seesVersioned {
			t.Errorf("%s: sees %d version chunks, but sees the document=%v", name, n, seesVersioned)
		}
		if err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
			return tx.QueryRow(ctx(), `select count(*) from public.document_versions where id = $1::uuid`, versionID).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		if (n == 1) != seesVersioned {
			t.Errorf("%s: sees %d versions, but sees the document=%v", name, n, seesVersioned)
		}
	}

	// Spot checks, so the oracle cannot drift together with the new rule.
	for _, c := range []struct {
		who  string
		uid  string
		doc  string
		want bool
	}{
		{"group member, approved in the group's department", member, byName["approved-a"], true},
		{"outsider, approved in a group department", outsider, byName["approved-a"], false},
		{"anyone, approved public", outsider, byName["approved-public"], true},
		{"author, own draft in public", author, byName["draft-public"], true},
		{"outsider, someone else's draft in public", outsider, byName["draft-public"], false},
		{"member, draft of their own in a group department", member, byName["draft-of-member-a"], true},
		{"pending department owner, approved document in it", manager, byName["approved-pending"], true},
		{"user2, pending department of someone else", outsider, byName["approved-pending"], false},
		{"supervisor, orphan", supervisor, byName["approved-orphan"], true},
		{"user2, orphan", member, byName["approved-orphan"], false},
	} {
		if got := canReadDocument(t, c.uid, c.doc); got != c.want {
			t.Errorf("%s: sees=%v, want %v", c.who, got, c.want)
		}
	}
}

// visibleByOldRule asks the per-row function, one document at a time.
func visibleByOldRule(t *testing.T, userID string, docs []string) []string {
	t.Helper()
	var out []string
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		for _, d := range docs {
			var ok bool
			if err := tx.QueryRow(ctx(), `select knowledge.can_access_document($1::uuid)`, d).Scan(&ok); err != nil {
				return err
			}
			if ok {
				out = append(out, d)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("old rule: %v", err)
	}
	sort.Strings(out)
	return out
}

func visibleByQuery(t *testing.T, userID, query string, docs []string) []string {
	t.Helper()
	var out []string
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx(), query, docs)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out = append(out, id)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	sort.Strings(out)
	return out
}

func equal(a, b []string) bool {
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

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// the point of the change is the SHAPE of the plan. The role check must be
// an initplan and the visible set a hashed subplan; a policy written slightly
// differently (no parentheses, a correlated exists) compiles and returns the
// same rows but runs the function per row again, which no result test notices.
func TestVisibilitySet_PlanIsHashedNotPerRow(t *testing.T) {
	requireDB(t)
	user := newUser(t, "user2")

	for _, table := range []string{"document_chunks", "documents", "document_departments", "document_attachments", "document_versions"} {
		var plan string
		err := testDB.WithUser(ctx(), claims(user), func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx(), `explain (costs off) select count(*) from public.`+table)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					return err
				}
				plan += line + "\n"
			}
			return rows.Err()
		})
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if strings.Contains(plan, "can_access_document") || strings.Contains(plan, "document_visible_via_department") {
			t.Errorf("%s: the plan calls the per-row function again:\n%s", table, plan)
		}
		if !strings.Contains(plan, "InitPlan") || !strings.Contains(plan, "hashed SubPlan") {
			t.Errorf("%s: want an InitPlan for the role check and a hashed SubPlan for the visible set:\n%s", table, plan)
		}
	}
}
