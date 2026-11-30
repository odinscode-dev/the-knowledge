package rlstest

import (
	"log/slog"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// a document taken from a book names title and edition; the pages come from
// the markers in the text. Search hits and reads carry both, list_books names the
// books of visible documents only, and an update may change or remove the book.
func TestBookSources_StoredFoundAndListed(t *testing.T) {
	requireDB(t)
	stub := stubEmbeddingServer(t)
	ingestSvc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 0, 800)
	searchSvc := search.New(testDB, stub, slog.Default(), 4, 50)
	admin := newUser(t, "admin")
	dept := newDepartment(t, "books-"+randSuffix(), "approved", "")
	word := "titrationszz" + randSuffix()

	chunks := []string{
		"<!-- page 17 -->\n# Säuren\nEinleitung.",
		"\n\nMehr zu Säuren.\n<!-- Seite 18 -->\n" + word + " mit Natronlauge.",
		"\n\nWeiter auf Seite 18.",
	}
	text := chunks[0] + chunks[1] + chunks[2]
	res, err := ingestSvc.Ingest(ctx(), claims(admin), ingest.Meta{
		Title: "Säuren und Basen", Departments: []string{dept},
		GraphExtractionProvided: true,
		Book:                    &source.Book{Title: "Chemie für Laboranten", Edition: "3. Auflage 2021"},
	}, text, chunks, nil)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}

	d, err := doclist.Get(ctx(), testDB, claims(admin), res.DocumentID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if d.Book == nil || d.Book.Title != "Chemie für Laboranten" || d.Book.Edition != "3. Auflage 2021" {
		t.Fatalf("book not stored: %+v", d.Book)
	}
	want := [][2]int{{17, 17}, {17, 18}, {18, 18}}
	for i, c := range d.Chunks {
		if [2]int{c.PageFrom, c.PageTo} != want[i] {
			t.Errorf("chunk %d pages %d–%d, want %v", i, c.PageFrom, c.PageTo, want[i])
		}
	}

	hits, _, err := searchSvc.Search(ctx(), claims(admin), "search_knowledge", word, 5, nil, nil, docfilter.Filter{})
	if err != nil || len(hits) == 0 {
		t.Fatalf("search: %v %v", hits, err)
	}
	h := hits[0]
	if h.Source == nil || h.Source.Book != "Chemie für Laboranten" || h.Source.PageFrom != 17 || h.Source.PageTo != 18 {
		t.Fatalf("hit without its source: %+v", h.Source)
	}

	books, err := doclist.Books(ctx(), testDB, claims(admin))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range books {
		if b.Title == "Chemie für Laboranten" && b.Edition == "3. Auflage 2021" && b.Documents >= 1 {
			found = true
		}
	}
	if !found {
		t.Errorf("book missing from list_books: %+v", books)
	}
	outsider := newUser(t, "user2")
	if books, err := doclist.Books(ctx(), testDB, claims(outsider)); err != nil || len(books) != 0 {
		t.Errorf("someone who cannot see the document sees its book: %+v %v", books, err)
	}

	// An update without a book keeps it; with BookGiven and none it is removed.
	if _, err := ingestSvc.Update(ctx(), claims(admin), res.DocumentID, ingest.Meta{Title: "Säuren und Basen", GraphExtractionProvided: true}, text, chunks); err != nil {
		t.Fatalf("update: %v", err)
	}
	if d, _ := doclist.Get(ctx(), testDB, claims(admin), res.DocumentID); d.Book == nil {
		t.Fatal("an update without book removed it")
	}
	if _, err := ingestSvc.Update(ctx(), claims(admin), res.DocumentID, ingest.Meta{Title: "Säuren und Basen, Lehrbuch", GraphExtractionProvided: true, BookGiven: true}, text, chunks); err != nil {
		t.Fatalf("update: %v", err)
	}
	if d, _ := doclist.Get(ctx(), testDB, claims(admin), res.DocumentID); d.Book != nil {
		t.Fatalf("book not removed: %+v", d.Book)
	}
}
