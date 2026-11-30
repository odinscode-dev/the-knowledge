package mcp

import (
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// The rerank score appears in the text output only when the
// reranking stage set it; without it the line reads exactly as before.
func TestFormatResultsShowsRerankScore(t *testing.T) {
	d := 0.31
	score := 0.875
	out := formatResults([]search.Result{
		{DocumentID: "a", Title: "A", Content: "x", Score: 0.0164, VectorDistance: &d, RerankScore: &score, ChunkCount: 2, Approved: true},
		{DocumentID: "b", Title: "B", Content: "y", Score: 0.0161, ChunkCount: 1, Approved: true},
	}, false)
	if !strings.Contains(out, "score=0.0164, vector_distance=0.310, rerank_score=0.875)") {
		t.Errorf("rerank score missing:\n%s", out)
	}
	if !strings.Contains(out, "(document_id=b, chunk=0 of 1, score=0.0161)") {
		t.Errorf("a hit without a rerank score changed shape:\n%s", out)
	}
}
