package ingest

import (
	"context"
	"errors"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/storage"
)

func TestDiscardBlobs_DeletesTheNamedObjectsAndSkipsEmptyOnes(t *testing.T) {
	var mu sync.Mutex
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodDelete {
			deleted = append(deleted, r.URL.EscapedPath())
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	files, err := storage.New(srv.URL, "documents", "secret", "issuer")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{files: files, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	s.discardBlobs("doc-1", "", "doc-1.preview")

	if len(deleted) != 2 || deleted[0] != "/object/documents/doc-1" || deleted[1] != "/object/documents/doc-1.preview" {
		t.Errorf("deleted = %v", deleted)
	}
}

func TestErrTooManyChunks_IsAnInvalidChunkSplit(t *testing.T) {
	if !errors.Is(ErrTooManyChunks, ErrInvalidChunks) {
		t.Error("callers that report ErrInvalidChunks must also report a document with too many chunks")
	}
}

func TestEnrichGraph_RefusesAnOversizedExtractionWithoutTouchingTheGraph(t *testing.T) {
	// A non-nil graph client would be needed to get further; the size check
	// comes before the first call to it, so a client without a pool is enough.
	s := &Service{graphClient: &graph.Client{}}
	meta := Meta{GraphExtractionProvided: true, GraphEntities: make([]graph.RawEntity, MaxGraphEntities+1)}
	out := s.enrichGraph(context.Background(), "doc", meta, true)
	if out.Status != "failed" || out.Detail == "" {
		t.Errorf("outcome = %+v", out)
	}
}
