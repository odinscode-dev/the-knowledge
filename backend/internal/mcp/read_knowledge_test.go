package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

func callRead(t *testing.T, srv *Server, arguments string) map[string]any {
	t.Helper()
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":50,"method":"tools/call","params":{"name":"read_knowledge","arguments":%s}}`, arguments)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"alice"}`, []byte(req))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return decode(t, resp).Result.(map[string]any)
}

func structured(t *testing.T, result map[string]any) map[string]any {
	t.Helper()
	s, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("no structuredContent in %v", result)
	}
	return s
}

func textOf(result map[string]any) string {
	return result["content"].([]any)[0].(map[string]any)["text"].(string)
}

func TestPageOf(t *testing.T) {
	t.Run("cuts by characters, never inside one", func(t *testing.T) {
		page, next, complete, total := pageOf("äöü€ß", 1, 2)
		if page != "öü" || next != 3 || complete || total != 5 {
			t.Errorf("got %q next=%d complete=%v total=%d", page, next, complete, total)
		}
	})
	t.Run("the last page is complete and has no next offset", func(t *testing.T) {
		page, next, complete, _ := pageOf("abcdef", 4, 10)
		if page != "ef" || next != 0 || !complete {
			t.Errorf("got %q next=%d complete=%v", page, next, complete)
		}
	})
	t.Run("a page that ends exactly at the end is complete", func(t *testing.T) {
		if _, _, complete, _ := pageOf("abcd", 2, 2); !complete {
			t.Error("want complete")
		}
	})
	t.Run("an offset past the end gives an empty, complete page", func(t *testing.T) {
		page, next, complete, total := pageOf("abc", 99, 5)
		if page != "" || next != 0 || !complete || total != 3 {
			t.Errorf("got %q next=%d complete=%v total=%d", page, next, complete, total)
		}
	})
	t.Run("an empty text is complete", func(t *testing.T) {
		if page, _, complete, total := pageOf("", 0, 5); page != "" || !complete || total != 0 {
			t.Errorf("got %q complete=%v total=%d", page, complete, total)
		}
	})
}

func TestReadKnowledge_pagesFollowEachOtherExactly(t *testing.T) {
	// A text with multi-byte characters, longer than one page.
	original := strings.Repeat("Größe € Übung — 日本語 text. ", 40)
	l := &stubLister{doc: DocumentContent{
		DocumentSummary: DocumentSummary{DocumentID: "d1", Title: "Long", Approved: true, Valid: true, ChunkCount: 7},
		ContentType:     "text/markdown", Text: original,
	}}
	srv := newTestServerWithLister(l)

	var got strings.Builder
	offset, pages := 0, 0
	for {
		result := callRead(t, srv, fmt.Sprintf(`{"document_id":"d1","offset":%d,"max_chars":100}`, offset))
		if result["isError"] == true {
			t.Fatalf("error: %v", result)
		}
		s := structured(t, result)
		got.WriteString(s["text"].(string))
		pages++
		if int(s["text_length"].(float64)) != len([]rune(original)) {
			t.Fatalf("text_length = %v, want %d", s["text_length"], len([]rune(original)))
		}
		if s["complete"] == true {
			break
		}
		next := int(s["next_offset"].(float64))
		if next <= offset {
			t.Fatalf("next_offset %d does not advance past %d", next, offset)
		}
		offset = next
		if pages > 100 {
			t.Fatal("does not terminate")
		}
	}
	if got.String() != original {
		t.Errorf("the pages do not add up to the text: got %d chars, want %d", len([]rune(got.String())), len([]rune(original)))
	}
	if pages < 2 {
		t.Errorf("expected several pages, got %d", pages)
	}
	if l.gotID != "d1" || l.got.claims != `{"sub":"alice"}` {
		t.Errorf("asked for %q with claims %q", l.gotID, l.got.claims)
	}
}

func TestReadKnowledge_saysWhenItIsNotTheWholeDocument(t *testing.T) {
	l := &stubLister{doc: DocumentContent{
		DocumentSummary: DocumentSummary{DocumentID: "d1", Title: "T", Approved: true, Valid: true},
		Text:            strings.Repeat("x", 500),
	}}
	text := textOf(callRead(t, newTestServerWithLister(l), `{"document_id":"d1","max_chars":100}`))
	if !strings.Contains(text, "NOT the whole document yet") || !strings.Contains(text, "offset=100") {
		t.Errorf("the page must say to continue at 100:\n%s", text)
	}
	whole := textOf(callRead(t, newTestServerWithLister(l), `{"document_id":"d1"}`))
	if !strings.Contains(whole, "end of document (500 characters)") {
		t.Errorf("the last page must say it is the end:\n%s", whole)
	}
}

func TestReadKnowledge_defaultsAndCaps(t *testing.T) {
	l := &stubLister{doc: DocumentContent{
		DocumentSummary: DocumentSummary{DocumentID: "d1", Title: "T"},
		Text:            strings.Repeat("y", readKnowledgeMaxChars*2),
	}}
	srv := newTestServerWithLister(l)
	if s := structured(t, callRead(t, srv, `{"document_id":"d1"}`)); len(s["text"].(string)) != readKnowledgeDefaultChars {
		t.Errorf("default page = %d chars, want %d", len(s["text"].(string)), readKnowledgeDefaultChars)
	}
	if s := structured(t, callRead(t, srv, `{"document_id":"d1","max_chars":999999}`)); len(s["text"].(string)) != readKnowledgeMaxChars {
		t.Errorf("capped page = %d chars, want %d", len(s["text"].(string)), readKnowledgeMaxChars)
	}
}

func TestReadKnowledge_approximateTextIsSaid(t *testing.T) {
	l := &stubLister{doc: DocumentContent{
		DocumentSummary:   DocumentSummary{DocumentID: "d1", Title: "Old"},
		Text:              "a\n\nb",
		TextIsApproximate: true,
	}}
	result := callRead(t, newTestServerWithLister(l), `{"document_id":"d1"}`)
	if structured(t, result)["text_is_approximate"] != true || !strings.Contains(textOf(result), "put together from its chunks") {
		t.Errorf("approximate text must be flagged: %v", result)
	}
}

func TestReadKnowledge_emptyDocument(t *testing.T) {
	l := &stubLister{doc: DocumentContent{DocumentSummary: DocumentSummary{DocumentID: "d1", Title: "Empty"}}}
	result := callRead(t, newTestServerWithLister(l), `{"document_id":"d1"}`)
	if !strings.Contains(textOf(result), "has no text") || structured(t, result)["complete"] != true {
		t.Errorf("got %v", result)
	}
}

func TestReadKnowledge_errors(t *testing.T) {
	t.Run("an unknown or hidden document is one plain answer", func(t *testing.T) {
		l := &stubLister{err: fmt.Errorf("wrapped: %w", ErrDocumentNotFound)}
		result := callRead(t, newTestServerWithLister(l), `{"document_id":"nope"}`)
		if result["isError"] != true || !strings.Contains(textOf(result), "no such document, or you cannot see it") {
			t.Errorf("got %v", result)
		}
	})
	t.Run("an unexpected failure does not leak its text", func(t *testing.T) {
		l := &stubLister{err: errors.New("pq: password authentication failed for user x")}
		result := callRead(t, newTestServerWithLister(l), `{"document_id":"d1"}`)
		if result["isError"] != true || strings.Contains(textOf(result), "password") {
			t.Errorf("got %v", result)
		}
	})
	t.Run("document_id is required, offset must not be negative", func(t *testing.T) {
		srv := newTestServerWithLister(&stubLister{})
		if r := callRead(t, srv, `{}`); r["isError"] != true {
			t.Errorf("missing id: %v", r)
		}
		if r := callRead(t, srv, `{"document_id":"d1","offset":-1}`); r["isError"] != true {
			t.Errorf("negative offset: %v", r)
		}
	})
	t.Run("without a lister the tool says it is not available", func(t *testing.T) {
		if r := callRead(t, newTestServer(&stubSearcher{}), `{"document_id":"d1"}`); r["isError"] != true {
			t.Errorf("got %v", r)
		}
	})
}

func TestToolsListIncludesReadKnowledge(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}", []byte(`{"jsonrpc":"2.0","id":51,"method":"tools/list"}`))
	names := map[string]bool{}
	for _, tl := range decode(t, resp).Result.(map[string]any)["tools"].([]any) {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	if !names[readKnowledgeToolName] {
		t.Fatalf("want read_knowledge listed, got %v", names)
	}
}

func TestFormatResults_saysWhereTheHitSitsInItsDocument(t *testing.T) {
	out := formatResults([]search.Result{
		{DocumentID: "d1", ChunkIndex: 2, ChunkCount: 5, Title: "T", Content: "c", Score: 0.5},
		{DocumentID: "d2", ChunkIndex: 0, Title: "U", Content: "c", Score: 0.4},
	}, false)
	if !strings.Contains(out, "chunk=2 of 5") {
		t.Errorf("want \"chunk=2 of 5\":\n%s", out)
	}
	if !strings.Contains(out, "document_id=d2, chunk=0,") {
		t.Errorf("a hit without a count keeps the plain form:\n%s", out)
	}
}

func TestFormatDocumentList_showsChunkCount(t *testing.T) {
	out := formatDocumentList(DocumentListPage{
		Documents: []DocumentSummary{{DocumentID: "d1", Title: "T", ChunkCount: 12}}, Total: 1,
	})
	if !strings.Contains(out, "chunks=12") {
		t.Errorf("got:\n%s", out)
	}
}

// The first thing an agent does is look for the Agent Guide; a search hit is a
// fragment, so the instructions must send it on to read_knowledge.
func TestInitializeInstructionsPointToReadKnowledge(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":60,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`))
	instructions, _ := decode(t, resp).Result.(map[string]any)["instructions"].(string)
	first, _, _ := strings.Cut(instructions, "THEN:")
	if !strings.Contains(first, "read_knowledge") || !strings.Contains(first, "COMPLETELY") {
		t.Errorf("the first step must tell the agent to read the guide completely with read_knowledge:\n%s", first)
	}
}
