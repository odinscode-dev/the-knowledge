package rlstest

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

const embedDim = 1024

// stubEmbeddingServer answers /embed with a constant vector: enough for the
// search path to run; the chunks seeded here have no embedding, so what matches
// is the full-text arm.
func stubEmbeddingServer(t *testing.T) *embed.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		out := make([][]float32, len(req.Inputs))
		for i := range out {
			v := make([]float32, embedDim)
			for j := range v {
				v[j] = 0.01
			}
			out[i] = v
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return embed.New(srv.URL, embedDim)
}

// TestChunkCount: a search hit names one chunk, and says how many the
// whole document has, in both search paths (ranked and by id); the document
// list and the single-document read carry the same number.
func TestChunkCount(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	doc := newDocument(t, "three passages", owner, true, reservedDeptID(t, "public"))
	for i := range 3 {
		seedChunk(t, doc, i)
	}
	empty := newDocument(t, "no passages at all", owner, true, reservedDeptID(t, "public"))

	svc := search.New(testDB, stubEmbeddingServer(t), slog.Default(), 4, 50)
	as := claims(owner)

	t.Run("a ranked hit knows how many chunks its document has", func(t *testing.T) {
		results, _, err := svc.Search(ctx(), as, "search", "chunk", 20, nil, nil, docfilter.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, r := range results {
			if r.DocumentID == doc {
				found++
				if r.ChunkCount != 3 {
					t.Errorf("chunk %d: ChunkCount = %d, want 3", r.ChunkIndex, r.ChunkCount)
				}
			}
		}
		if found == 0 {
			t.Fatalf("no hit for the document among %d results", len(results))
		}
	})

	t.Run("a hit found by id knows it too", func(t *testing.T) {
		results, _, err := svc.Search(ctx(), as, "search", doc, 20, nil, nil, docfilter.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 3 {
			t.Fatalf("by id returned %d chunks, want 3", len(results))
		}
		for _, r := range results {
			if r.ChunkCount != 3 {
				t.Errorf("chunk %d: ChunkCount = %d, want 3", r.ChunkIndex, r.ChunkCount)
			}
		}
	})

	t.Run("the list and the single read carry the count", func(t *testing.T) {
		page, err := doclist.List(ctx(), testDB, as, doclist.Query{Title: "passages"})
		if err != nil {
			t.Fatal(err)
		}
		counts := map[string]int{}
		for _, d := range page.Documents {
			counts[d.DocumentID] = d.ChunkCount
		}
		if counts[doc] != 3 || counts[empty] != 0 {
			t.Errorf("list counts = %v, want %s:3 and %s:0", counts, doc, empty)
		}
		got, err := doclist.Get(ctx(), testDB, as, doc)
		if err != nil {
			t.Fatal(err)
		}
		if got.ChunkCount != 3 || len(got.Chunks) != 3 {
			t.Errorf("get: ChunkCount %d, %d chunks; want 3 and 3", got.ChunkCount, len(got.Chunks))
		}
	})
}
