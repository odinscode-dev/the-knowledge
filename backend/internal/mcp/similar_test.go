package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

func dist(f float64) *float64 { return &f }

func TestAddKnowledge_NamesVerySimilarDocuments(t *testing.T) {
	srch := &stubSearcher{results: []search.Result{
		{DocumentID: "new-doc", Title: "Itself", VectorDistance: dist(0.01)},
		{DocumentID: "a", Title: "Pumpe warten", VectorDistance: dist(0.12)},
		{DocumentID: "a", Title: "Pumpe warten", VectorDistance: dist(0.15)},
		{DocumentID: "fts-only", Title: "Nur Wörter"},
		{DocumentID: "b", Title: "Pumpe tauschen", VectorDistance: dist(0.29)},
		{DocumentID: "far", Title: "Heizung", VectorDistance: dist(0.41)},
	}}
	ig := &stubIngester{docID: "new-doc", status: "approved", chunkCount: 1}
	s := newTestServerWith(srch, ig)
	res, rerr := s.callIngest(context.Background(), "{}", json.RawMessage(`{"title":"Pumpe","departments":["x"],"entities":[],"relations":[],
		"chunks":["Die Pumpe wird jährlich gewartet."],"preflight":`+fullPreflight+`}`))
	if rerr != nil || res["isError"] != false {
		t.Fatalf("refused: %v %v", res, rerr)
	}
	text := resultText(t, res)
	if !strings.Contains(text, `"Pumpe warten" (document_id=a, distance 0.12)`) || !strings.Contains(text, `"Pumpe tauschen"`) {
		t.Errorf("the very close documents must be named once: %q", text)
	}
	for _, not := range []string{"Itself", "Nur Wörter", "Heizung"} {
		if strings.Contains(text, not) {
			t.Errorf("%q must not be named: %q", not, text)
		}
	}
	similar := res["structuredContent"].(map[string]any)["similar"].([]similarDoc)
	if len(similar) != 2 {
		t.Errorf("structured similar: %v", similar)
	}
	if srch.gotArgs.tool != similarityTool || !strings.HasPrefix(srch.gotArgs.query, "Pumpe\nDie Pumpe") {
		t.Errorf("lookup: tool %q query %q", srch.gotArgs.tool, srch.gotArgs.query)
	}
}

func TestAddKnowledge_SimilarLookupFailureCostsNothing(t *testing.T) {
	srch := &stubSearcher{err: errors.New("embedding service down")}
	ig := &stubIngester{docID: "new-doc", status: "approved", chunkCount: 1}
	s := newTestServerWith(srch, ig)
	res, _ := s.callIngest(context.Background(), "{}", json.RawMessage(`{"title":"T","departments":["x"],"entities":[],"relations":[],
		"chunks":["Text."],"preflight":`+fullPreflight+`}`))
	if res["isError"] != false || strings.Contains(resultText(t, res), "similar") {
		t.Errorf("a failed lookup must leave the answer as it was: %v", res)
	}
}

func TestIsSimilarityCheck(t *testing.T) {
	if !IsSimilarityCheck(similarityTool) || IsSimilarityCheck(toolName) {
		t.Error("only the similarity lookup is a similarity check")
	}
}
