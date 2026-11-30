package rlstest

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/extract"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/scanimport"
	"github.com/odinscode-dev/the-knowledge/internal/source"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
)

// memoryStorage is a stand-in for the storage API: objects kept in a map by path.
func memoryStorage(t *testing.T) (*storage.Client, func() []string) {
	t.Helper()
	var mu sync.Mutex
	objects := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := r.URL.Path
		switch r.Method {
		case http.MethodPost, http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objects[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(b)
		case http.MethodDelete:
			delete(objects, key)
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := storage.New(srv.URL, "documents", "test-secret-test-secret-test-secret", "test")
	if err != nil {
		t.Fatal(err)
	}
	return c, func() []string {
		mu.Lock()
		defer mu.Unlock()
		var keys []string
		for k := range objects {
			keys = append(keys, k)
		}
		return keys
	}
}

// an upload is read page by page in the background, corrected, and stored as
// a document with page markers, the book and the originals attached; nobody else
// sees the import.
func TestScanImport_ReadCorrectStore(t *testing.T) {
	requireDB(t)
	pdftoppm, err := exec.LookPath("pdftoppm")
	if err != nil {
		t.Skip("pdftoppm not installed")
	}
	pdf, err := os.ReadFile("../extract/testdata/sample.pdf")
	if err != nil {
		t.Fatal(err)
	}
	files, objects := memoryStorage(t)
	stub := stubEmbeddingServer(t)
	ingestSvc := ingest.New(testDB, stub, files, nil, nil, slog.Default(), 1000, 0, 800)
	// tesseract is never started here: the PDF has a text layer.
	svc := scanimport.New(testDB, files, extract.New("/usr/bin/tesseract", pdftoppm), ingestSvc, slog.Default())

	owner := newUser(t, "admin")
	c := claims(owner)
	dept := newDepartment(t, "scan-"+randSuffix(), "approved", "")

	if _, err := svc.Create(ctx(), c, scanimport.NewImport{Files: []scanimport.File{{Name: "a.pdf", ContentType: "application/pdf", Data: pdf}}}); err == nil {
		t.Fatal("an import without a source was accepted")
	}
	sm, err := svc.Create(ctx(), c, scanimport.NewImport{
		Book:        &source.Book{Title: "Vertragsmuster", Edition: "1. Auflage"},
		FirstPage:   15,
		Departments: []string{dept},
		Files: []scanimport.File{
			{Name: "teil1.pdf", ContentType: "application/pdf", Data: pdf},
			{Name: "teil2.pdf", ContentType: "application/pdf", Data: pdf},
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if sm.Status != scanimport.StatusQueued || sm.Files != 2 {
		t.Fatalf("after upload: %+v", sm)
	}

	// Someone else neither sees it nor can the job function be called by an account.
	other := newUser(t, "admin")
	if _, err := svc.Get(ctx(), claims(other), sm.ID); err != scanimport.ErrNotFound {
		t.Errorf("another account reads the import: %v", err)
	}
	if n := countAs(t, other, `select count(*)::int from public.import_files`); n != 0 {
		t.Errorf("another account sees %d import files", n)
	}

	for svc.ProcessNext(ctx()) {
	}
	d, err := svc.Get(ctx(), c, sm.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != scanimport.StatusReady || len(d.Pages) != 2 {
		t.Fatalf("after reading: status %s error %q pages %d", d.Status, d.Error, len(d.Pages))
	}
	for i, p := range d.Pages {
		if !p.FromPDF || !p.HasImage || p.PrintedPage != 15+i || !strings.Contains(p.Text, "Dienstleistungsvertrag") {
			t.Errorf("page %d: %+v", i+1, p)
		}
	}
	// The running head repeats on both pages but two pages are too few to call it one.
	img, ct, err := svc.Image(ctx(), c, sm.ID, 1)
	if err != nil || ct != "image/jpeg" {
		t.Fatalf("image: %v %s", err, ct)
	}
	img.Close()

	fixed := "Korrigierter Text der zweiten Seite."
	twenty := 20
	if _, err := svc.UpdatePage(ctx(), c, sm.ID, 2, scanimport.PageChange{Text: &fixed, Printed: &twenty}); err != nil {
		t.Fatalf("correct page: %v", err)
	}
	text, _, err := svc.Text(ctx(), c, sm.ID)
	if err != nil || !strings.HasPrefix(text, "<!-- page 15 -->") || !strings.Contains(text, "<!-- page 20 -->\n\n"+fixed) {
		t.Fatalf("assembled text: %v\n%s", err, text)
	}

	res, err := svc.Store(ctx(), c, sm.ID, scanimport.Finish{Title: "Dienstleistungsvertrag, Muster"})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	doc, err := doclist.Get(ctx(), testDB, c, res.DocumentID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Book == nil || doc.Book.Title != "Vertragsmuster" || doc.Title != "Dienstleistungsvertrag, Muster" {
		t.Errorf("document: %+v %q", doc.Book, doc.Title)
	}
	if last := doc.Chunks[len(doc.Chunks)-1]; last.PageTo != 20 {
		t.Errorf("last chunk pages %d–%d, want …20", last.PageFrom, last.PageTo)
	}
	atts, err := ingestSvc.ListAttachments(ctx(), c, res.DocumentID)
	if err != nil || len(atts) != 2 {
		t.Errorf("attachments: %d %v", len(atts), err)
	}
	after, _ := svc.Get(ctx(), c, sm.ID)
	if after.Status != scanimport.StatusDone || after.DocumentID != res.DocumentID {
		t.Errorf("import after storing: %+v", after.Summary)
	}
	for _, k := range objects() {
		if strings.Contains(k, "imports%2F"+sm.ID) || strings.Contains(k, "imports/"+sm.ID) {
			t.Errorf("import file left in storage: %s", k)
		}
	}
	if _, err := svc.Store(ctx(), c, sm.ID, scanimport.Finish{}); err != scanimport.ErrNotReady {
		t.Errorf("storing twice: %v", err)
	}
	if err := svc.Delete(ctx(), c, sm.ID); err != nil {
		t.Errorf("delete: %v", err)
	}
	if _, err := doclist.Get(ctx(), testDB, c, res.DocumentID); err != nil {
		t.Errorf("deleting the import removed the document: %v", err)
	}
}
