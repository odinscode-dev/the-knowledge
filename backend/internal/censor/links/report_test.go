package links

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
)

// TestScan: every document is read, a link named in two documents is checked once and names
// both, an internal one is not fetched, and the counts add up.
func TestScan(t *testing.T) {
	var fetched []string
	sites := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched = append(fetched, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/gone" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sites.Close()

	texts := map[string]string{
		"d1": "Siehe " + sites.URL + "/page und " + sites.URL + "/gone.",
		"d2": "Auch hier: " + sites.URL + "/page, intern https://projects/issues/1.",
		"d3": "Kein Link.",
	}
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	tkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/me":
			fmt.Fprint(w, `{"user_id":"u","display_name":"","first_name":"","last_name":"","role":"admin","language":null}`)
		case r.URL.Path == "/api/v1/version":
			fmt.Fprint(w, `{"version":"abc"}`)
		case r.URL.Path == "/api/v1/documents":
			docs := []doclist.Document{}
			for _, id := range []string{"d1", "d2", "d3"} {
				docs = append(docs, doclist.Document{DocumentID: id, Title: "Titel " + id, Departments: []doclist.Department{},
					Status: "approved", Approved: true, Valid: true, CreatedAt: now, UpdatedAt: now})
			}
			_ = json.NewEncoder(w).Encode(doclist.Page{Documents: docs, Total: 3})
		default:
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/documents/")
			text := texts[id]
			_ = json.NewEncoder(w).Encode(doclist.Detail{Document: doclist.Document{DocumentID: id, Title: "Titel " + id,
				Departments: []doclist.Department{}, Status: "approved", Approved: true, Valid: true, CreatedAt: now, UpdatedAt: now},
				GraphStatus: "ok", Text: &text, Chunks: []doclist.Chunk{}})
		}
	}))
	defer tkSrv.Close()
	c, err := tk.New(tk.Config{Instance: "test", BaseURL: tkSrv.URL, Token: "ks_test", ReadInterval: 1, SearchInterval: 1})
	if err != nil {
		t.Fatal(err)
	}
	// Only the sites server is let through; the internal link stays internal.
	checker, _ := testChecker(t, sites)

	r, err := Scan(context.Background(), c, checker)
	if err != nil {
		t.Fatal(err)
	}
	if r.Documents != 3 || r.WithLinks != 2 || r.TKVersion != "abc" || len(r.Links) != 3 {
		t.Fatalf("report = %d documents, %d with links, version %q, %d links", r.Documents, r.WithLinks, r.TKVersion, len(r.Links))
	}
	byValue := map[string]Link{}
	for _, l := range r.Links {
		byValue[l.Value] = l
	}
	if l := byValue[sites.URL+"/page"]; l.Class != ClassOK || len(l.Documents) != 2 {
		t.Errorf("shared link = %+v", l)
	}
	if l := byValue[sites.URL+"/gone"]; l.Class != ClassBroken || l.Documents[0].Title != "Titel d1" {
		t.Errorf("broken link = %+v", l)
	}
	if r.Counts[ClassOK] != 1 || r.Counts[ClassBroken] != 1 || r.Counts[ClassInternal] != 1 || len(r.Findings()) != 1 {
		t.Errorf("counts = %v, findings %d", r.Counts, len(r.Findings()))
	}
	for _, f := range fetched {
		if strings.Contains(f, "issues") {
			t.Errorf("an internal link was fetched: %s", f)
		}
	}
}
