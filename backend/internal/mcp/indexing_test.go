package mcp

import (
	"context"
	"strings"
	"testing"
)

// TestReadKnowledge_showsIndexAndGraphStatus: embedding and graph links run in
// the background, so read_knowledge is where an agent sees whether they are done.
func TestReadKnowledge_showsIndexAndGraphStatus(t *testing.T) {
	l := &stubLister{doc: DocumentContent{
		DocumentSummary: DocumentSummary{DocumentID: "d1", Title: "Fresh", Approved: true, Valid: true, ChunkCount: 2},
		Text:            "Body.", IndexStatus: "indexing", IndexStatusDetail: "attempt 1 failed, retrying: embedding service status 503",
		GraphStatus: "failed", GraphStatusDetail: "graph database unreachable",
	}}
	result := callRead(t, newTestServerWithLister(l), `{"document_id":"d1"}`)
	text := textOf(result)
	for _, want := range []string{"index=indexing", "not yet by meaning", "status 503", "Graph links: failed — graph database unreachable"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	sc := structured(t, result)
	if sc["index_status"] != "indexing" || sc["graph_status"] != "failed" {
		t.Errorf("structured index_status=%v graph_status=%v", sc["index_status"], sc["graph_status"])
	}

	l.doc.IndexStatus, l.doc.IndexStatusDetail, l.doc.GraphStatus = "ready", "", "ok"
	text = textOf(callRead(t, newTestServerWithLister(l), `{"document_id":"d1"}`))
	if strings.Contains(text, "Search index") || strings.Contains(text, "Graph links") {
		t.Errorf("a ready document carries an index note:\n%s", text)
	}
}

// TestAddKnowledgeReportsIndexing: the write answers before the embedding, and
// says so, so the agent neither waits nor stores the document twice.
func TestAddKnowledgeReportsIndexing(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1, status: "approved", graphStatus: GraphEnrichmentStatus{Status: "queued"}}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"entities":[],"relations":[],"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	result := decode(t, resp).Result.(map[string]any)
	text := textOf(result)
	if !strings.Contains(text, "index_status=indexing") || !strings.Contains(text, "Do not store it again") {
		t.Errorf("text = %q, want the indexing state explained", text)
	}
	if sc := structured(t, result); sc["index_status"] != "indexing" || sc["graph_status"] != "queued" {
		t.Errorf("structured = %v", sc)
	}
}
