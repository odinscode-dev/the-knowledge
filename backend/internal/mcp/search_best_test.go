package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// include_best_document returns the best hit's first page with the search, so
// the read_knowledge call that usually follows is saved.
func TestSearch_IncludeBestDocument(t *testing.T) {
	lst := &stubLister{doc: DocumentContent{DocumentSummary: DocumentSummary{DocumentID: "best", Title: "Pumpe"}, Text: "Der ganze Text der Pumpe."}}
	s := newTestServerWithLister(lst)
	s.search = &stubSearcher{results: []search.Result{{DocumentID: "best", Title: "Pumpe", Content: "Auszug"}, {DocumentID: "second", Title: "Heizung"}}}

	res, _ := s.callSearch(context.Background(), "{}", json.RawMessage(`{"query":"pumpe","include_best_document":true}`))
	text := resultText(t, res)
	if lst.gotID != "best" || !strings.Contains(text, "Best hit in full") || !strings.Contains(text, "Der ganze Text der Pumpe.") {
		t.Errorf("best document missing: id %q, text %q", lst.gotID, text)
	}
	if res["structuredContent"].(map[string]any)["best_document"] == nil {
		t.Error("structured best_document missing")
	}

	lst.gotID = ""
	res, _ = s.callSearch(context.Background(), "{}", json.RawMessage(`{"query":"pumpe"}`))
	if lst.gotID != "" || strings.Contains(resultText(t, res), "Best hit in full") {
		t.Error("without the option nothing is read")
	}
}
