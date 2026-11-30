package rlstest

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/doclist"
)

// listAll walks every page for q and returns the titles in the order served.
func listAll(t *testing.T, userID string, q doclist.Query) (titles []string, total int) {
	t.Helper()
	for {
		page, err := doclist.List(ctx(), testDB, claims(userID), q)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		total = page.Total
		for _, d := range page.Documents {
			titles = append(titles, d.Title)
		}
		if page.NextCursor == "" {
			return titles, total
		}
		q.After = page.NextCursor
	}
}

// TestDocList: the list pages through exactly the documents the caller may see,
// in a fixed order, each once, with the departments and status of every row.
func TestDocList(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	dept := newDepartment(t, "doclist-a", "approved", "")
	other := newDepartment(t, "doclist-b", "approved", "")
	var deptName string
	if err := adminDB.Pool().QueryRow(ctx(), `select name from public.departments where id = $1::uuid`, dept).Scan(&deptName); err != nil {
		t.Fatalf("department name: %v", err)
	}

	var want []string
	for i := 1; i <= 5; i++ {
		title := fmt.Sprintf("Dok-%d Alpha", i)
		newDocument(t, title, admin, true, dept)
		want = append(want, title)
	}
	newDocument(t, "Dok-x Beta", admin, true, other)

	// Pages of two: every document once, oldest first, whatever the page size.
	for _, limit := range []int{1, 2, 5, 50} {
		got, total := listAll(t, admin, doclist.Query{Departments: []string{dept}, Limit: limit})
		if !slices.Equal(got, want) || total != 5 {
			t.Errorf("limit %d: got %v (total %d), want %v (total 5)", limit, got, total, want)
		}
	}

	// The department may be named by id or by name.
	if got, _ := listAll(t, admin, doclist.Query{Departments: []string{deptName}}); !slices.Equal(got, want) {
		t.Errorf("by name: got %v, want %v", got, want)
	}

	// Title fragment, ignoring case; % and _ are literal, not wildcards.
	if got, total := listAll(t, admin, doclist.Query{Departments: []string{dept}, Title: "dok-3 ALPHA"}); !slices.Equal(got, []string{"Dok-3 Alpha"}) || total != 1 {
		t.Errorf("title filter: got %v (total %d)", got, total)
	}
	if got, _ := listAll(t, admin, doclist.Query{Departments: []string{dept}, Title: "%"}); len(got) != 0 {
		t.Errorf("title %% must not match everything, got %v", got)
	}

	// Each row carries its departments and status.
	page, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{dept}, Limit: 1})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	d := page.Documents[0]
	if len(d.Departments) != 1 || d.Departments[0].ID != dept || d.Departments[0].Name != deptName {
		t.Errorf("departments = %+v, want [%s %s]", d.Departments, dept, deptName)
	}
	if !d.Approved || !d.Valid || d.Expired || d.UpdatedAt.Before(d.CreatedAt) {
		t.Errorf("status = %+v", d)
	}
	if page.NextCursor == "" {
		t.Error("want a next cursor after the first of five documents")
	}

	// Caller mistakes are named, not swallowed.
	var unknown doclist.UnknownDepartmentError
	if _, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{"gibt-es-nicht"}}); !errors.As(err, &unknown) || unknown.Ref != "gibt-es-nicht" {
		t.Errorf("unknown department: err = %v", err)
	}
	if _, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{After: "kein-cursor"}); !errors.Is(err, doclist.ErrInvalidCursor) {
		t.Errorf("bad cursor: err = %v", err)
	}
}

// TestDocListFilingWhilePagingSkipsNothing: the reason paging is cursor-based.
// Documents filed away between two pages leave the department being walked;
// an offset would then jump over as many documents as were moved.
func TestDocListFilingWhilePagingSkipsNothing(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	from := newDepartment(t, "doclist-from", "approved", "")
	to := newDepartment(t, "doclist-to", "approved", "")

	var ids, titles []string
	for i := 1; i <= 6; i++ {
		title := fmt.Sprintf("Umzug-%d", i)
		ids = append(ids, newDocument(t, title, admin, true, from))
		titles = append(titles, title)
	}

	first, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{from}, Limit: 2})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	seen := []string{first.Documents[0].Title, first.Documents[1].Title}

	// File the two just served under another department and drop them from the first.
	for _, id := range ids[:2] {
		if _, err := adminDB.Pool().Exec(ctx(),
			`insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)`, id, to); err != nil {
			t.Fatalf("file: %v", err)
		}
		if _, err := adminDB.Pool().Exec(ctx(),
			`delete from public.document_departments where document_id = $1::uuid and department_id = $2::uuid`, id, from); err != nil {
			t.Fatalf("unfile: %v", err)
		}
	}

	rest, _ := listAll(t, admin, doclist.Query{Departments: []string{from}, Limit: 2, After: first.NextCursor})
	if got := append(seen, rest...); !slices.Equal(got, titles) {
		t.Errorf("walk = %v, want %v", got, titles)
	}
}

// TestDocListVisibility: the list shows what documents_read shows and no more —
// drafts only to their creator and admins, restricted departments only to their
// groups — and a department the caller cannot see is unknown to them.
func TestDocListVisibility(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	reader := newUser(t, "user2")
	member := newUser(t, "user2")
	group := newGroup(t, "doclist-vis")
	addMember(t, member, group)

	restricted := newDepartment(t, "doclist-restricted", "approved", "")
	attachGroup(t, restricted, group)
	open := reservedDeptID(t, "public")

	secret := newDocument(t, "Sichtbarkeit-eingeschränkt", admin, true, restricted)
	draft := newDocument(t, "Sichtbarkeit-Entwurf", admin, false, open)
	shown := newDocument(t, "Sichtbarkeit-offen", admin, true, open)

	// The expectations rest on the policy itself, not on a guess about it.
	if canReadDocument(t, reader, secret) || !canReadDocument(t, member, secret) ||
		canReadDocument(t, reader, draft) || !canReadDocument(t, reader, shown) {
		t.Fatal("fixture does not behave as assumed — documents_read changed?")
	}

	titlesFor := func(userID string) []string {
		got, _ := listAll(t, userID, doclist.Query{Title: "Sichtbarkeit-"})
		slices.Sort(got)
		return got
	}
	if got, want := titlesFor(reader), []string{"Sichtbarkeit-offen"}; !slices.Equal(got, want) {
		t.Errorf("reader sees %v, want %v", got, want)
	}
	if got, want := titlesFor(member), []string{"Sichtbarkeit-eingeschränkt", "Sichtbarkeit-offen"}; !slices.Equal(got, want) {
		t.Errorf("member sees %v, want %v", got, want)
	}
	if got, want := titlesFor(admin), []string{"Sichtbarkeit-Entwurf", "Sichtbarkeit-eingeschränkt", "Sichtbarkeit-offen"}; !slices.Equal(got, want) {
		t.Errorf("admin sees %v, want %v", got, want)
	}

	// The restricted department is not even a valid filter for someone outside it.
	var unknown doclist.UnknownDepartmentError
	if _, err := doclist.List(ctx(), testDB, claims(reader), doclist.Query{Departments: []string{restricted}}); !errors.As(err, &unknown) {
		t.Errorf("hidden department as reader: err = %v, want unknown department", err)
	}
}

// TestDocGet: one whole document with all chunks in order, its text when stored
// and none when not, and 'not found' for an unknown id and for a document the
// caller may not see.
func TestDocGet(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	reader := newUser(t, "user2")
	dept := newDepartment(t, "docget-restricted", "approved", "")

	withText := newDocument(t, "Get-mit-Text", admin, true, reservedDeptID(t, "public"))
	oldDoc := newDocument(t, "Get-Altdokument", admin, true, reservedDeptID(t, "public"))
	hidden := newDocument(t, "Get-verborgen", admin, true, dept)

	if _, err := adminDB.Pool().Exec(ctx(),
		`update public.documents set text = 'Erst. Zweit. Dritt.', content_type = 'text/markdown' where id = $1::uuid`, withText); err != nil {
		t.Fatalf("set text: %v", err)
	}
	for _, id := range []string{withText, oldDoc, hidden} {
		// Inserted out of order, to see the ordering come from chunk_index.
		for _, c := range []struct {
			i int
			s string
		}{{2, "Dritt."}, {0, "Erst. "}, {1, "Zweit. "}} {
			if _, err := adminDB.Pool().Exec(ctx(),
				`insert into public.document_chunks (document_id, chunk_index, content) values ($1::uuid, $2, $3)`, id, c.i, c.s); err != nil {
				t.Fatalf("chunk: %v", err)
			}
		}
	}

	got, err := doclist.Get(ctx(), testDB, claims(reader), withText)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Title != "Get-mit-Text" || got.ContentType != "text/markdown" || got.Text == nil || *got.Text != "Erst. Zweit. Dritt." {
		t.Errorf("row = %+v", got)
	}
	var joined string
	for i, c := range got.Chunks {
		if c.Index != i {
			t.Errorf("chunk %d has index %d", i, c.Index)
		}
		joined += c.Content
	}
	if joined != "Erst. Zweit. Dritt." || len(got.Departments) != 1 || !got.Approved {
		t.Errorf("chunks joined = %q, departments = %+v", joined, got.Departments)
	}

	old, err := doclist.Get(ctx(), testDB, claims(reader), oldDoc)
	if err != nil || old.Text != nil || len(old.Chunks) != 3 {
		t.Errorf("document without stored text: text = %v, chunks = %d, err = %v", old.Text, len(old.Chunks), err)
	}

	for name, id := range map[string]string{"hidden": hidden, "unknown": "00000000-0000-0000-0000-000000000000", "malformed": "kein-uuid"} {
		if _, err := doclist.Get(ctx(), testDB, claims(reader), id); !errors.Is(err, doclist.ErrNotFound) {
			t.Errorf("%s: err = %v, want not found", name, err)
		}
	}
	if _, err := doclist.Get(ctx(), testDB, claims(admin), hidden); err != nil {
		t.Errorf("admin must see the restricted document: %v", err)
	}
}

// TestDocListSeveralDepartments: several departments list the documents filed
// under any of them, each once — also one filed under two of them — and count
// them the same way.
func TestDocListSeveralDepartments(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	a := newDepartment(t, "doclist-multi-a", "approved", "")
	b := newDepartment(t, "doclist-multi-b", "approved", "")
	c := newDepartment(t, "doclist-multi-c", "approved", "")
	newDocument(t, "Nur-A", admin, true, a)
	both := newDocument(t, "A-und-B", admin, true, a)
	newDocument(t, "Nur-B", admin, true, b)
	newDocument(t, "Nur-C", admin, true, c)
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)`,
		both, b); err != nil {
		t.Fatalf("file under second department: %v", err)
	}

	for _, limit := range []int{1, 50} {
		got, total := listAll(t, admin, doclist.Query{Departments: []string{a, b}, Limit: limit})
		if !slices.Equal(got, []string{"Nur-A", "A-und-B", "Nur-B"}) || total != 3 {
			t.Errorf("limit %d: got %v (total %d), want [Nur-A A-und-B Nur-B] (total 3)", limit, got, total)
		}
	}

	// Blank references are ignored rather than matching nothing.
	if got, _ := listAll(t, admin, doclist.Query{Departments: []string{" ", c}}); !slices.Equal(got, []string{"Nur-C"}) {
		t.Errorf("blank plus c: got %v, want [Nur-C]", got)
	}

	// One unknown reference among known ones is still the caller's mistake.
	var unknown doclist.UnknownDepartmentError
	if _, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Departments: []string{a, "gibt-es-nicht"}}); !errors.As(err, &unknown) {
		t.Errorf("unknown among known: err = %v", err)
	}
}
