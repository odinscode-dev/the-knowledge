package rlstest

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The fixture helpers below all seed through adminDB.Pool() (the superuser role),
// which bypasses RLS — seeding is not what is under test, the policies are. The
// assertions then read back through testDB.WithUser(), which drops into the
// `authenticated` role so RLS decides what is visible/allowed. Every helper
// t.Fatal's on error: a broken fixture is a broken test, not a finding.

// ctx is a short helper so call sites stay terse.
func ctx() context.Context { return context.Background() }

// claims builds the JWT-claims JSON db.WithUser injects. auth.uid() reads "sub";
// the DB role is always `authenticated` (WithUser sets it), and the app's own
// role (admin/user1/…) lives in profiles.role, not here — so "role" is just the
// Postgres role, matching how the app mints its tokens.
func claims(userID string) string {
	return fmt.Sprintf(`{"sub":%q,"role":"authenticated"}`, userID)
}

// newUser creates an auth.users row and its profile with the given app role
// (admin | supervisor | user1 | user2) and returns the user id.
func newUser(t *testing.T, role string) string {
	t.Helper()
	var id string
	if err := adminDB.Pool().QueryRow(ctx(),
		`insert into auth.users (id, email) values (gen_random_uuid(), $1) returning id::text`,
		fmt.Sprintf("%s-%s@test.local", role, randSuffix()),
	).Scan(&id); err != nil {
		t.Fatalf("create auth.user: %v", err)
	}
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.profiles (user_id, role, display_name) values ($1::uuid, $2, $3)`,
		id, role, role,
	); err != nil {
		t.Fatalf("create profile: %v", err)
	}
	return id
}

// newGroup creates a people group and returns its id.
func newGroup(t *testing.T, name string) string {
	t.Helper()
	var id string
	if err := adminDB.Pool().QueryRow(ctx(),
		`insert into public.groups (name) values ($1) returning id::text`,
		name+"-"+randSuffix(),
	).Scan(&id); err != nil {
		t.Fatalf("create group: %v", err)
	}
	return id
}

// addMember puts a user in a group.
func addMember(t *testing.T, userID, groupID string) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.memberships (user_id, group_id) values ($1::uuid, $2::uuid)`,
		userID, groupID,
	); err != nil {
		t.Fatalf("add membership: %v", err)
	}
}

// newDepartment creates a real (non-reserved) department and returns its id.
// status is "approved" or "pending"; ownerID may be "" for no owner.
func newDepartment(t *testing.T, name, status, ownerID string) string {
	t.Helper()
	var owner any
	if ownerID != "" {
		owner = ownerID
	}
	var id string
	if err := adminDB.Pool().QueryRow(ctx(),
		`insert into public.departments (name, status, owner_user_id)
		 values ($1, $2, $3::uuid) returning id::text`,
		name+"-"+randSuffix(), status, owner,
	).Scan(&id); err != nil {
		t.Fatalf("create department: %v", err)
	}
	return id
}

// attachGroup grants a group access to a department.
func attachGroup(t *testing.T, deptID, groupID string) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.department_groups (department_id, group_id) values ($1::uuid, $2::uuid)`,
		deptID, groupID,
	); err != nil {
		t.Fatalf("attach group: %v", err)
	}
}

// reservedDeptID returns the id of a reserved department by system_slug
// ("public" or "orphan"), which the 0019 migration seeds.
func reservedDeptID(t *testing.T, slug string) string {
	t.Helper()
	var id string
	if err := adminDB.Pool().QueryRow(ctx(),
		`select id::text from public.departments where system_slug = $1`, slug,
	).Scan(&id); err != nil {
		t.Fatalf("reserved department %q: %v", slug, err)
	}
	return id
}

// newDocument creates a document owned by ownerID, filed under deptID, in one
// transaction so the deferred documents_require_department constraint (a document
// must have >=1 department at commit, migration 0020) is satisfied. approved
// controls the draft gate: an unapproved document is a draft, visible only to its
// owner and admins/supervisors. Returns the document id.
func newDocument(t *testing.T, title, ownerID string, approved bool, deptID string) string {
	t.Helper()
	tx, err := adminDB.Pool().Begin(ctx())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx()) }()

	approvedAt := "now()"
	if !approved {
		approvedAt = "null"
	}
	var id string
	if err := tx.QueryRow(ctx(),
		fmt.Sprintf(`insert into public.documents (title, owner_user_id, approved_at)
		 values ($1, $2::uuid, %s) returning id::text`, approvedAt),
		title, ownerID,
	).Scan(&id); err != nil {
		t.Fatalf("insert document: %v", err)
	}
	if _, err := tx.Exec(ctx(),
		`insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)`,
		id, deptID,
	); err != nil {
		t.Fatalf("file document under department: %v", err)
	}
	if err := tx.Commit(ctx()); err != nil {
		t.Fatalf("commit document: %v", err)
	}
	return id
}

// canReadDocument reports whether the given user sees the document through the
// documents_read policy.
func canReadDocument(t *testing.T, userID, docID string) bool {
	t.Helper()
	var visible bool
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx(),
			`select exists (select 1 from public.documents where id = $1::uuid)`, docID,
		).Scan(&visible)
	})
	if err != nil {
		t.Fatalf("read document as %s: %v", userID, err)
	}
	return visible
}

// tryInsertDocument attempts to create a document as the given user through RLS
// (documents_insert), filing it under deptID, and returns whether it succeeded.
// A policy denial surfaces as an error, which is the expected outcome for the
// deny cases — so this returns (ok, err) rather than fataling.
//
// The id is generated up front and the insert uses no RETURNING — exactly the
// production path (internal/ingest.Service.Ingest): INSERT ... RETURNING would
// re-run the SELECT policy against the fresh row, which has no department yet, so
// it would wrongly fail here for reasons that have nothing to do with the insert
// policy under test.
func tryInsertDocument(userID, ownerID, deptID string) (bool, error) {
	var docID string
	if err := adminDB.Pool().QueryRow(ctx(), `select gen_random_uuid()::text`).Scan(&docID); err != nil {
		return false, err
	}
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx(),
			`insert into public.documents (id, title, owner_user_id, approved_at)
			 values ($1::uuid, 't', $2::uuid, now())`, docID, ownerID,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx(),
			`insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)`,
			docID, deptID,
		)
		return err
	})
	return err == nil, err
}

// tryInsertGroup attempts to create a group as the given user (groups_insert)
// and reports success. No RETURNING: groups_read is open to all, but keeping the
// pattern uniform avoids any SELECT re-check surprise.
func tryInsertGroup(userID string) (bool, error) {
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx(),
			`insert into public.groups (name) values ('g-'||substr(gen_random_uuid()::text,1,8))`)
		return err
	})
	return err == nil, err
}

// tryAddMember attempts to add memberUserID to groupID as actorID
// (memberships_insert) and reports success.
func tryAddMember(actorID, memberUserID, groupID string) (bool, error) {
	err := testDB.WithUser(ctx(), claims(actorID), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx(),
			`insert into public.memberships (user_id, group_id) values ($1::uuid, $2::uuid)`,
			memberUserID, groupID)
		return err
	})
	return err == nil, err
}

// seedChunk inserts one chunk for a document via the superuser pool (bypassing
// RLS). embedding is left null (the column is nullable) so tests need no
// 1024-dim vector literal.
func seedChunk(t *testing.T, docID string, index int) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_chunks (document_id, chunk_index, content) values ($1::uuid, $2, 'chunk')`,
		docID, index,
	); err != nil {
		t.Fatalf("seed chunk: %v", err)
	}
}

// countChunks returns how many chunks a document has (via the superuser pool, so
// it reflects the true row count regardless of who could read them).
func countChunks(t *testing.T, docID string) int {
	t.Helper()
	var n int
	if err := adminDB.Pool().QueryRow(ctx(),
		`select count(*) from public.document_chunks where document_id = $1::uuid`, docID,
	).Scan(&n); err != nil {
		t.Fatalf("count chunks: %v", err)
	}
	return n
}

// tryUpdateDocumentTitle attempts to rename a document as the given user. RLS
// filters non-permitted rows out of the UPDATE silently (no error, 0 rows), so
// success is "a row was actually changed".
func tryUpdateDocumentTitle(userID, docID string) (bool, error) {
	var affected int64
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx(),
			`update public.documents set title = 'renamed' where id = $1::uuid`, docID)
		affected = tag.RowsAffected()
		return err
	})
	return affected > 0, err
}

// tryDeleteDocument attempts to delete a document as the given user. As with
// update, a denied delete removes 0 rows without error.
func tryDeleteDocument(userID, docID string) (bool, error) {
	var affected int64
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx(), `delete from public.documents where id = $1::uuid`, docID)
		affected = tag.RowsAffected()
		return err
	})
	return affected > 0, err
}

// tryDeleteChunks attempts to delete a document's chunks as the given user
// (document_chunks_delete, the policy migration 0013 fixed to can_write_document).
func tryDeleteChunks(userID, docID string) (bool, error) {
	var affected int64
	err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx(),
			`delete from public.document_chunks where document_id = $1::uuid`, docID)
		affected = tag.RowsAffected()
		return err
	})
	return affected > 0, err
}

// randSuffix keeps fixture names/emails unique across tests sharing one DB.
func randSuffix() string {
	var s string
	if err := adminDB.Pool().QueryRow(ctx(),
		`select substr(gen_random_uuid()::text, 1, 8)`).Scan(&s); err != nil {
		return "x"
	}
	return s
}
