package rlstest

import (
	"encoding/json"
	"testing"
	"time"
)

// TestDigestCounts: the weekly overview's numbers come from one function the
// app role may call: documents created in the window count as new, older ones changed
// in it as changed, per department, trashed ones not at all.
func TestDigestCounts(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	writer, dept := queueWriter(t)
	since := time.Now().Add(-time.Minute)
	preflight := map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true}
	add := func(title string) string {
		_, sc, isErr := mcpTool(t, call, writer, "add_knowledge", map[string]any{
			"title": title, "departments": []string{dept}, "entities": []any{}, "relations": []any{},
			"chunks": []string{"Inhalt von " + title}, "preflight": preflight,
		})
		if isErr {
			t.Fatalf("add %s", title)
		}
		return sc["document_id"].(string)
	}
	add("Neu eins")
	add("Neu zwei")
	old := add("Alt")
	gone := add("Weg")
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set created_at = now() - interval '30 days', changed_at = now() where id = $1::uuid`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set deleted_at = now() where id = $1::uuid`, gone); err != nil {
		t.Fatal(err)
	}

	var newDocs, changed, expiring, waiting, curatorOpen int
	var depts []byte
	if err := testDB.Pool().QueryRow(ctx(), `select new_documents, changed_documents, expiring, waiting, curator_open, departments from knowledge.digest_counts($1, 14)`, since).
		Scan(&newDocs, &changed, &expiring, &waiting, &curatorOpen, &depts); err != nil {
		t.Fatalf("the app role must be able to read the overview: %v", err)
	}
	var list []struct {
		Name         string
		New, Changed int
	}
	_ = json.Unmarshal(depts, &list)
	var deptName string
	if err := adminDB.Pool().QueryRow(ctx(), `select name from public.departments where id::text = $1 or name = $1`, dept).Scan(&deptName); err != nil {
		t.Fatal(err)
	}
	var mine *struct {
		Name         string
		New, Changed int
	}
	for i := range list {
		if list[i].Name == deptName {
			mine = &list[i]
		}
	}
	if newDocs < 2 || changed < 1 || mine == nil || mine.New != 2 || mine.Changed != 1 {
		t.Errorf("new %d changed %d departments %s", newDocs, changed, depts)
	}
}
