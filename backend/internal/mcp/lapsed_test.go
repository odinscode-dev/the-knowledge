package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

func callLapsedTool(t *testing.T, srv *Server, arguments string) map[string]any {
	t.Helper()
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":41,"method":"tools/call","params":{"name":"invalid_knowledge","arguments":%s}}`, arguments)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"alice"}`, []byte(req))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return decode(t, resp).Result.(map[string]any)
}

func strp(s string) *string { return &s }

func TestInvalidKnowledgeAsksForBothCasesByDefault(t *testing.T) {
	l := &stubLister{}
	result := callLapsedTool(t, newTestServerWithLister(l), `{}`)
	if result["isError"] != false {
		t.Fatalf("isError: %v", result)
	}
	want := DocumentListQuery{Sort: "title", Order: "asc", Limit: listKnowledgeDefaultLimit, Filter: docfilter.Filter{Validity: docfilter.ValidityLapsed}}
	if l.got.query != want {
		t.Fatalf("query = %+v, want %+v", l.got.query, want)
	}
	if l.got.claims != `{"sub":"alice"}` {
		t.Errorf("claims not threaded: %q", l.got.claims)
	}
	if text := resultText(t, result); !strings.Contains(text, "No documents that no longer apply") {
		t.Errorf("text = %q", text)
	}
}

func TestInvalidKnowledgeStateAndPaging(t *testing.T) {
	cases := map[string]docfilter.Validity{"expired": docfilter.ValidityExpired, "invalid": docfilter.ValidityInvalid}
	for state, want := range cases {
		l := &stubLister{}
		callLapsedTool(t, newTestServerWithLister(l), fmt.Sprintf(`{"state":%q,"department":"Prime","limit":500,"after":"cur"}`, state))
		q := l.got.query
		if q.Filter.Validity != want || q.Department != "Prime" || q.After != "cur" || q.Limit != listKnowledgeMaxLimit {
			t.Errorf("%s: query = %+v", state, q)
		}
	}
}

func TestInvalidKnowledgeRejectsOtherStates(t *testing.T) {
	l := &stubLister{}
	result := callLapsedTool(t, newTestServerWithLister(l), `{"state":"current"}`)
	if result["isError"] != true || !strings.Contains(resultText(t, result), "state must be expired or invalid") {
		t.Fatalf("got %v %q", result["isError"], resultText(t, result))
	}
}

func TestInvalidKnowledgeSaysWhichCaseSinceWhenAndWhy(t *testing.T) {
	invalidated := time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC)
	until := time.Date(2026, 8, 1, 21, 59, 59, 0, time.UTC)
	l := &stubLister{page: DocumentListPage{
		Documents: []DocumentSummary{
			{DocumentID: "d1", Title: "Alt", Valid: false, InvalidatedAt: &invalidated,
				InvalidatedByName: strp("Alex"), InvalidatedReason: strp("ersetzt durch Neu")},
			{DocumentID: "d2", Title: "Abgelaufen", Valid: true, Expired: true, ValidUntil: &until},
			{DocumentID: "d3", Title: "Beides", Valid: false, Expired: true, ValidUntil: &until},
		},
		Total: 3, NextCursor: "next",
	}}
	result := callLapsedTool(t, newTestServerWithLister(l), `{}`)
	text := resultText(t, result)
	for _, want := range []string{
		"3 of 3 document(s)",
		`marked invalid by hand on 2026-09-30T10:00:00Z by Alex, reason: "ersetzt durch Neu"`,
		"expired on 2026-08-01T21:59:59Z",
		`after="next"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if n := strings.Count(text, "expired on"); n != 2 {
		t.Errorf("both expired documents say so, got %d", n)
	}
	structured := result["structuredContent"].(map[string]any)
	first := structured["documents"].([]any)[0].(map[string]any)
	if first["invalidated_reason"] != "ersetzt durch Neu" || first["invalidated_by_name"] != "Alex" {
		t.Errorf("structuredContent lacks the invalidation: %v", first)
	}
}

func TestInvalidKnowledgePassesOnCallerMistakes(t *testing.T) {
	l := &stubLister{err: fmt.Errorf("%w: \"x\"", ErrUnknownDepartment)}
	result := callLapsedTool(t, newTestServerWithLister(l), `{"department":"x"}`)
	if result["isError"] != true || !strings.Contains(resultText(t, result), "unknown department") {
		t.Fatalf("got %v %q", result["isError"], resultText(t, result))
	}
	l = &stubLister{err: errors.New("db down")}
	result = callLapsedTool(t, newTestServerWithLister(l), `{}`)
	if result["isError"] != true || strings.Contains(resultText(t, result), "db down") {
		t.Fatalf("an internal error must not leak: %q", resultText(t, result))
	}
}

func TestListKnowledgeShowsWhyADocumentLapsed(t *testing.T) {
	at := time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC)
	l := &stubLister{page: DocumentListPage{
		Documents: []DocumentSummary{{DocumentID: "d1", Title: "Alt", Valid: false, InvalidatedAt: &at, InvalidatedReason: strp("überholt")}},
		Total:     1,
	}}
	text := resultText(t, callListKnowledge(t, newTestServerWithLister(l), `{}`))
	if !strings.Contains(text, "invalidated") || !strings.Contains(text, `reason: "überholt"`) {
		t.Errorf("text = %q", text)
	}
}
