package mcp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
)

func callValidity(t *testing.T, up *stubUpdater, arguments string) map[string]any {
	t.Helper()
	srv := newTestServerWithUpdater(up)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"set_knowledge_validity","arguments":`+arguments+`}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return decode(t, resp).Result.(map[string]any)
}

func resultText(t *testing.T, result map[string]any) string {
	t.Helper()
	content := result["content"].([]any)
	return content[0].(map[string]any)["text"].(string)
}

func TestSetKnowledgeValidityListed(t *testing.T) {
	srv := newTestServerWithUpdater(&stubUpdater{})
	resp, _, err := srv.Handle(context.Background(), `{}`, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tl := range decode(t, resp).Result.(map[string]any)["tools"].([]any) {
		if tl.(map[string]any)["name"] == "set_knowledge_validity" {
			found = true
		}
	}
	if !found {
		t.Fatal("set_knowledge_validity is not listed")
	}
}

func TestSetKnowledgeValidityPassesChange(t *testing.T) {
	until := time.Date(2027, 3, 31, 21, 59, 59, 0, time.UTC)
	up := &stubUpdater{}
	up.validity.result = docvalidity.NewResult(docvalidity.State{Valid: true, Until: &until}, true, until.Add(-time.Hour))

	result := callValidity(t, up, `{"document_id":"doc-1","valid":true,"valid_until":"2027-03-31T23:59:59+02:00","valid_from":null,"reason":"renewed after review"}`)
	if result["isError"] != false {
		t.Fatalf("isError: %v — %s", result["isError"], resultText(t, result))
	}
	c := up.validity.change
	if up.validity.docID != "doc-1" || c.Valid == nil || !*c.Valid || c.Reason != "renewed after review" {
		t.Fatalf("change not threaded: %+v", up.validity)
	}
	if !c.Until.Set || c.Until.Time == nil || !c.Until.Time.Equal(until) {
		t.Errorf("until = %+v", c.Until)
	}
	if !c.From.Set || c.From.Time != nil {
		t.Errorf("null valid_from must clear, got %+v", c.From)
	}
	sc := result["structuredContent"].(map[string]any)
	if sc["valid"] != true || sc["changed"] != true || sc["expired"] != false || sc["valid_until"] != "2027-03-31T21:59:59Z" || sc["valid_from"] != nil {
		t.Errorf("structuredContent = %v", sc)
	}
}

func TestSetKnowledgeValidityLeavesOutWhatIsNotGiven(t *testing.T) {
	up := &stubUpdater{}
	callValidity(t, up, `{"document_id":"doc-1","valid":false}`)
	c := up.validity.change
	if c.Valid == nil || *c.Valid || c.From.Set || c.Until.Set {
		t.Fatalf("only valid may be part of the change: %+v", c)
	}
}

func TestSetKnowledgeValidityRejects(t *testing.T) {
	cases := []struct{ name, args, want string }{
		{"no document", `{"valid":true}`, "document_id is required"},
		{"nothing to change", `{"document_id":"doc-1"}`, "nothing to change"},
		{"only a reason", `{"document_id":"doc-1","reason":"x"}`, "nothing to change"},
		{"date without zone", `{"document_id":"doc-1","valid_until":"2027-03-31"}`, "RFC 3339"},
		{"date that is not one", `{"document_id":"doc-1","valid_until":"soon"}`, "RFC 3339"},
		{"reason too long", `{"document_id":"doc-1","valid":false,"reason":"` + strings.Repeat("x", docvalidity.MaxReasonRunes+1) + `"}`, "reason is longer"},
	}
	for _, c := range cases {
		up := &stubUpdater{}
		result := callValidity(t, up, c.args)
		if result["isError"] != true || !strings.Contains(resultText(t, result), c.want) {
			t.Errorf("%s: got %v %q, want an error containing %q", c.name, result["isError"], resultText(t, result), c.want)
		}
		if up.validity.calls != 0 {
			t.Errorf("%s: the service must not be called", c.name)
		}
	}
}

func TestSetKnowledgeValiditySurfacesServiceError(t *testing.T) {
	up := &stubUpdater{}
	up.validity.err = errors.New("only the document's creator or an admin/supervisor may change its validity")
	result := callValidity(t, up, `{"document_id":"doc-1","valid":false}`)
	if result["isError"] != true || !strings.Contains(resultText(t, result), "may change its validity") {
		t.Fatalf("got %v %q", result["isError"], resultText(t, result))
	}
}

func TestSetKnowledgeValidityUnchangedIsSaid(t *testing.T) {
	up := &stubUpdater{}
	up.validity.result = docvalidity.NewResult(docvalidity.State{Valid: false}, false, time.Now())
	result := callValidity(t, up, `{"document_id":"doc-1","valid":false}`)
	text := resultText(t, result)
	if result["isError"] != false || !strings.Contains(text, "Nothing to change") || !strings.Contains(text, "invalid") {
		t.Fatalf("got %v %q", result["isError"], text)
	}
}

func TestSetKnowledgeValidityNotAvailable(t *testing.T) {
	srv := NewServer(&stubSearcher{}, &stubIngester{}, nil, &stubDeleter{}, &stubGroups{}, nil, nil, &stubAttachments{}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	resp, _, err := srv.Handle(context.Background(), `{}`,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"set_knowledge_validity","arguments":{"document_id":"d","valid":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("want a tool error, got %v", result)
	}
}

func TestAddKnowledgePassesValidity(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"departments":["d"],"entities":[],"relations":[],"valid_from":"2026-10-01T00:00:00Z","valid_until":"2027-10-01T00:00:00Z","preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if result := decode(t, resp).Result.(map[string]any); result["isError"] != false {
		t.Fatalf("isError: %v %s", result["isError"], resultText(t, result))
	}
	w := ig.gotArgs.window
	if w.From == nil || w.Until == nil || w.From.Year() != 2026 || w.Until.Year() != 2027 {
		t.Fatalf("window = %+v", w)
	}
}

func TestAddKnowledgeRejectsInvertedWindow(t *testing.T) {
	ig := &stubIngester{docID: "doc-1", chunkCount: 1}
	srv := newTestServerWith(&stubSearcher{}, ig)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"add_knowledge","arguments":{"title":"T","text":"body","chunks":["body"],"departments":["d"],"entities":[],"relations":[],"valid_from":"2027-10-01T00:00:00Z","valid_until":"2026-10-01T00:00:00Z","preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	result := decode(t, resp).Result.(map[string]any)
	if result["isError"] != true || !strings.Contains(resultText(t, result), "valid_until must be after valid_from") {
		t.Fatalf("got %v %q", result["isError"], resultText(t, result))
	}
	if ig.gotArgs.title != "" {
		t.Error("the document must not be stored")
	}
}
