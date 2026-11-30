package mcp

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

type stubLister struct {
	page DocumentListPage
	err  error
	got  struct {
		claims string
		query  DocumentListQuery
	}
	// doc is what ReadDocument answers, err aside; gotID is the id it was asked for.
	doc   DocumentContent
	gotID string
}

func (l *stubLister) ReadDocument(_ context.Context, claimsJSON, id string) (DocumentContent, error) {
	l.got.claims = claimsJSON
	l.gotID = id
	return l.doc, l.err
}

func (l *stubLister) ListDocuments(_ context.Context, claimsJSON string, q DocumentListQuery) (DocumentListPage, error) {
	l.got.claims = claimsJSON
	l.got.query = q
	return l.page, l.err
}

func newTestServerWithLister(l DocumentLister) *Server {
	return NewServer(&stubSearcher{}, &stubIngester{}, &stubUpdater{}, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, l, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func callListKnowledge(t *testing.T, srv *Server, arguments string) map[string]any {
	t.Helper()
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":40,"method":"tools/call","params":{"name":"list_knowledge","arguments":%s}}`, arguments)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"alice"}`, []byte(req))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return decode(t, resp).Result.(map[string]any)
}

func TestListKnowledgePassesArgsAndDefaultsLimit(t *testing.T) {
	l := &stubLister{page: DocumentListPage{
		Documents: []DocumentSummary{{
			DocumentID:  "d1",
			Title:       "VPD-Tabelle",
			Departments: []DocumentDepartment{{ID: "x", Name: "Public"}},
			Approved:    true, Valid: true,
			CreatedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
			UpdatedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		}},
		Total:      416,
		NextCursor: "abc",
	}}
	result := callListKnowledge(t, newTestServerWithLister(l), `{"department":"Public","title":"vpd","after":"cur"}`)

	if l.got.claims != `{"sub":"alice"}` {
		t.Fatalf("want claims threaded, got %q", l.got.claims)
	}
	want := DocumentListQuery{Department: "Public", Title: "vpd", Limit: listKnowledgeDefaultLimit, After: "cur"}
	if l.got.query != want {
		t.Fatalf("want %+v, got %+v", want, l.got.query)
	}
	if result["isError"] != false {
		t.Fatalf("want isError false, got %v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	if structured["total"] != float64(416) || structured["next_cursor"] != "abc" {
		t.Fatalf("want total and next_cursor in structuredContent, got %v", structured)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	for _, want := range []string{"1 of 416", "VPD-Tabelle", "document_id=d1", "departments=[Public]", `after="abc"`} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in text, got:\n%s", want, text)
		}
	}
}

func TestListKnowledgePassesSortAndOrder(t *testing.T) {
	l := &stubLister{}
	callListKnowledge(t, newTestServerWithLister(l), `{"sort":"title","order":"desc"}`)
	if l.got.query.Sort != "title" || l.got.query.Order != "desc" {
		t.Fatalf("want sort title desc passed on, got %+v", l.got.query)
	}
}

func TestListKnowledgeRejectsUnknownSortAndOrder(t *testing.T) {
	for _, args := range []string{`{"sort":"size"}`, `{"order":"up"}`} {
		l := &stubLister{}
		result := callListKnowledge(t, newTestServerWithLister(l), args)
		if result["isError"] != true {
			t.Fatalf("%s: want isError true, got %v", args, result)
		}
		if l.got.claims != "" {
			t.Errorf("%s: the lister must not be called", args)
		}
	}
}

func TestListKnowledgeClampsLimitToMax(t *testing.T) {
	l := &stubLister{}
	callListKnowledge(t, newTestServerWithLister(l), `{"limit":999999}`)
	if l.got.query.Limit != listKnowledgeMaxLimit {
		t.Fatalf("want limit clamped to %d, got %d", listKnowledgeMaxLimit, l.got.query.Limit)
	}
}

func TestListKnowledgeEmptyPageIsAnEmptyArray(t *testing.T) {
	result := callListKnowledge(t, newTestServerWithLister(&stubLister{}), `{}`)
	docs, ok := result["structuredContent"].(map[string]any)["documents"].([]any)
	if !ok || len(docs) != 0 {
		t.Fatalf("want documents [] (not null), got %v", result["structuredContent"])
	}
}

func TestListKnowledgeReportsCallerMistakesAsToolErrors(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("%w: %q (see list_departments)", ErrUnknownDepartment, "Nope"),
		fmt.Errorf("%w: pass the next_cursor unchanged", ErrInvalidCursor),
	} {
		result := callListKnowledge(t, newTestServerWithLister(&stubLister{err: err}), `{}`)
		if result["isError"] != true {
			t.Fatalf("want isError true for %v, got %v", err, result)
		}
		text := result["content"].([]any)[0].(map[string]any)["text"].(string)
		if text != err.Error() {
			t.Errorf("want the mistake spelled out to the agent, got %q", text)
		}
	}
}

func TestListKnowledgeHidesInternalErrors(t *testing.T) {
	result := callListKnowledge(t, newTestServerWithLister(&stubLister{err: fmt.Errorf("connection refused")}), `{}`)
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if result["isError"] != true || strings.Contains(text, "connection refused") {
		t.Fatalf("want a generic error, got %v", result)
	}
}

func TestListKnowledgeUnavailableWhenNil(t *testing.T) {
	result := callListKnowledge(t, newTestServer(&stubSearcher{}), `{}`) // lister is nil here
	if result["isError"] != true {
		t.Fatalf("want isError true when listing is not configured, got %v", result)
	}
}

func TestToolsListIncludesListKnowledge(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	resp, _, _ := srv.Handle(context.Background(), "{}",
		[]byte(`{"jsonrpc":"2.0","id":41,"method":"tools/list"}`))
	names := map[string]bool{}
	for _, tl := range decode(t, resp).Result.(map[string]any)["tools"].([]any) {
		names[tl.(map[string]any)["name"].(string)] = true
	}
	if !names[listKnowledgeToolName] {
		t.Fatalf("want list_knowledge listed, got %v", names)
	}
}

// The document filters reach the list as parsed values, and a value
// outside the allowed ones is the agent's mistake, answered before listing.
func TestListKnowledgePassesAndChecksFilters(t *testing.T) {
	l := &stubLister{}
	callListKnowledge(t, newTestServerWithLister(l), `{"status":"pending","validity":"expiring","attachments":"with"}`)
	want := docfilter.Filter{Status: docfilter.StatusPending, Validity: docfilter.ValidityExpiring, Attachments: docfilter.AttachmentsWith}
	if l.got.query.Filter != want {
		t.Fatalf("want filter %+v passed on, got %+v", want, l.got.query.Filter)
	}

	for _, args := range []string{`{"status":"draft"}`, `{"validity":"soon"}`, `{"attachments":"yes"}`} {
		l := &stubLister{}
		result := callListKnowledge(t, newTestServerWithLister(l), args)
		if result["isError"] != true || l.got.claims != "" {
			t.Errorf("%s: want a tool error without listing, got %v", args, result)
		}
	}
}

// search_knowledge takes the same filters as list_knowledge.
func TestSearchKnowledgePassesAndChecksFilters(t *testing.T) {
	call := func(s *stubSearcher, arguments string) map[string]any {
		t.Helper()
		req := fmt.Sprintf(`{"jsonrpc":"2.0","id":41,"method":"tools/call","params":{"name":"search_knowledge","arguments":%s}}`, arguments)
		resp, _, err := newTestServer(s).Handle(context.Background(), `{"sub":"alice"}`, []byte(req))
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		return decode(t, resp).Result.(map[string]any)
	}

	s := &stubSearcher{}
	call(s, `{"query":"vpd","status":"approved","validity":"current","attachments":"without"}`)
	want := docfilter.Filter{Status: docfilter.StatusApproved, Validity: docfilter.ValidityCurrent, Attachments: docfilter.AttachmentsWithout}
	if s.gotArgs.filter != want {
		t.Fatalf("want filter %+v passed on, got %+v", want, s.gotArgs.filter)
	}

	s = &stubSearcher{}
	if result := call(s, `{"query":"vpd","validity":"later"}`); result["isError"] != true || s.gotArgs.query != "" {
		t.Errorf("want a tool error without searching, got %v", result)
	}
}
