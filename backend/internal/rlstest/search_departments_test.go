package rlstest

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// TestSearch_DepartmentNamesIgnoreCase: a department filter names a department
// regardless of case, like everywhere else department names are matched; include
// finds its documents and exclude leaves them out.
func TestSearch_DepartmentNamesIgnoreCase(t *testing.T) {
	requireDB(t)
	reader := newUser(t, "user1")
	dept := newDepartment(t, "Engineering", "approved", "")
	var name string // newDepartment adds a suffix
	if err := adminDB.Pool().QueryRow(ctx(), `select name from public.departments where id = $1::uuid`, dept).Scan(&name); err != nil {
		t.Fatal(err)
	}
	group := newGroup(t, "search-dept-readers")
	addMember(t, reader, group)
	attachGroup(t, dept, group)
	word := "zylinderkopf" + randSuffix()
	doc := newDocument(t, "Wartung "+word, reader, true, dept)
	seedChunkText(t, doc, 0, "Wartung "+word)

	svc := search.New(testDB, stubEmbeddingServer(t), slog.Default(), 4, 50)
	has := func(results []search.Result) bool {
		for _, r := range results {
			if r.DocumentID == doc {
				return true
			}
		}
		return false
	}
	lower := strings.ToLower(name)
	got, _, err := svc.Search(ctx(), claims(reader), "search", word, 20, []string{lower}, nil, docfilter.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if !has(got) {
		t.Errorf("include %q (department %q) did not find the document", lower, name)
	}
	got, _, err = svc.Search(ctx(), claims(reader), "search", word, 20, nil, []string{lower}, docfilter.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if has(got) {
		t.Errorf("exclude %q (department %q) still returned the document", lower, name)
	}
}
