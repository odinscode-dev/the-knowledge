package rlstest

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// TestDepartmentRequired: a new document is never filed anywhere by
// default. It needs a department, and while the caller sees none besides the
// reserved ones there is nowhere to file it.
func TestDepartmentRequired(t *testing.T) {
	requireDB(t)
	svc := ingest.New(testDB, stubEmbeddingServer(t), nil, nil, nil, slog.Default(), 800, 0, 800)
	meta := func(departments ...string) ingest.Meta {
		return ingest.Meta{Title: "A note", Departments: departments, GraphExtractionProvided: true}
	}

	// A member of a group attached to a real department.
	member := newUser(t, "user1")
	group := newGroup(t, "writers")
	addMember(t, member, group)
	dept := newDepartment(t, "Book", "approved", "")
	attachGroup(t, dept, group)

	// Someone who sees no real department at all.
	loner := newUser(t, "user1")

	t.Run("no department named: refused", func(t *testing.T) {
		_, err := svc.Ingest(ctx(), claims(member), meta(), "text", nil, nil)
		if !errors.Is(err, ingest.ErrDepartmentRequired) {
			t.Errorf("err = %v, want ErrDepartmentRequired", err)
		}
	})

	t.Run("no department to see: refused, even when public is named", func(t *testing.T) {
		for _, refs := range [][]string{nil, {"Public"}} {
			_, err := svc.Ingest(ctx(), claims(loner), meta(refs...), "text", nil, nil)
			if !errors.Is(err, ingest.ErrNoDepartments) {
				t.Errorf("refs %v: err = %v, want ErrNoDepartments", refs, err)
			}
		}
	})

	t.Run("a department named: filed there and nowhere else", func(t *testing.T) {
		res, err := svc.Ingest(ctx(), claims(member), meta(dept), "text", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := adminDB.Pool().QueryRow(ctx(),
			`select count(*) from public.document_departments where document_id = $1::uuid and department_id = $2::uuid`,
			res.DocumentID, dept).Scan(&n); err != nil || n != 1 {
			t.Errorf("filed under the department: n=%d err=%v", n, err)
		}
		if err := adminDB.Pool().QueryRow(ctx(),
			`select count(*) from public.document_departments where document_id = $1::uuid`, res.DocumentID).Scan(&n); err != nil || n != 1 {
			t.Errorf("departments of the document: n=%d err=%v", n, err)
		}
	})

	t.Run("public on purpose next to a real department: allowed", func(t *testing.T) {
		if _, err := svc.Ingest(ctx(), claims(member), meta("Public", dept), "text", nil, nil); err != nil {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("seed documents are exempt and land in public", func(t *testing.T) {
		admin := newUser(t, "admin")
		m := meta()
		m.Seed = true
		res, err := svc.Ingest(ctx(), claims(admin), m, "text", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := adminDB.Pool().QueryRow(ctx(),
			`select count(*) from public.document_departments dd join public.departments d on d.id = dd.department_id
			 where dd.document_id = $1::uuid and d.system_slug = 'public'`, res.DocumentID).Scan(&n); err != nil || n != 1 {
			t.Errorf("seed in public: n=%d err=%v", n, err)
		}
	})
}
