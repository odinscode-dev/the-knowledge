package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// guideLister answers ListDocuments with the given rows and ReadDocument with
// a text per id, recording what it was asked.
type guideLister struct {
	rows    []DocumentSummary
	texts   map[string]string
	listErr error
	readErr error
	claims  []string
	queries []DocumentListQuery
	readIDs []string
}

func (l *guideLister) ListDocuments(_ context.Context, claimsJSON string, q DocumentListQuery) (DocumentListPage, error) {
	l.claims = append(l.claims, claimsJSON)
	l.queries = append(l.queries, q)
	return DocumentListPage{Documents: l.rows, Total: len(l.rows)}, l.listErr
}

func (l *guideLister) ReadDocument(_ context.Context, claimsJSON, id string) (DocumentContent, error) {
	l.claims = append(l.claims, claimsJSON)
	l.readIDs = append(l.readIDs, id)
	if l.readErr != nil {
		return DocumentContent{}, l.readErr
	}
	text, ok := l.texts[id]
	if !ok {
		return DocumentContent{}, ErrDocumentNotFound
	}
	return DocumentContent{DocumentSummary: DocumentSummary{DocumentID: id}, ContentType: "text/markdown", Text: text}, nil
}

func inForce(id, title string) DocumentSummary {
	return DocumentSummary{DocumentID: id, Title: title, Status: "approved", Approved: true, Valid: true}
}

func rpc(t *testing.T, srv *Server, method, params string) rpcResponse {
	t.Helper()
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":%q,"params":%s}`, method, params)
	resp, notif, err := srv.Handle(context.Background(), `{"sub":"alice"}`, []byte(req))
	if err != nil || notif {
		t.Fatalf("err=%v notif=%v", err, notif)
	}
	return decode(t, resp)
}

func TestInitializeAnnouncesResourcesAndPrompts(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	result := rpc(t, srv, "initialize", `{"protocolVersion":"2025-06-18"}`).Result.(map[string]any)
	caps := result["capabilities"].(map[string]any)
	for _, c := range []string{"tools", "resources", "prompts"} {
		if _, ok := caps[c].(map[string]any); !ok {
			t.Errorf("capability %q missing: %v", c, caps)
		}
	}
	instructions := result["instructions"].(string)
	if !strings.Contains(instructions, agentGuideURI) {
		t.Errorf("instructions do not point at %s", agentGuideURI)
	}
	// The fallback for clients without resources must survive.
	if !strings.Contains(instructions, "search_knowledge for a document titled \""+onboardingDocTitle+"\"") {
		t.Errorf("instructions lost the search fallback: %s", instructions)
	}
}

func TestInitializeNegotiatesProtocolVersion(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	for requested, want := range map[string]string{
		"2024-11-05": "2024-11-05",
		"2025-06-18": "2025-06-18",
		"1999-01-01": protocolVersion,
		"":           protocolVersion,
	} {
		result := rpc(t, srv, "initialize", fmt.Sprintf(`{"protocolVersion":%q}`, requested)).Result.(map[string]any)
		if result["protocolVersion"] != want {
			t.Errorf("requested %q: got %v, want %s", requested, result["protocolVersion"], want)
		}
	}
}

func TestResourcesList(t *testing.T) {
	srv := newTestServerWithLister(&guideLister{})
	result := rpc(t, srv, "resources/list", `{}`).Result.(map[string]any)
	list := result["resources"].([]any)
	if len(list) != 7 {
		t.Fatalf("want the Agent Guide, the handbook in two languages and the four shipped documents, got %v", list)
	}
	r := list[0].(map[string]any)
	if r["uri"] != agentGuideURI || r["name"] == "" || r["mimeType"] != "text/markdown" {
		t.Errorf("unexpected entry %v", r)
	}
	if list[1].(map[string]any)["uri"] != handbookURIPrefix+"de" || list[2].(map[string]any)["uri"] != handbookURIPrefix+"en" {
		t.Errorf("handbook resources: %v %v", list[1], list[2])
	}

	if list[3].(map[string]any)["uri"] != shippedURIPrefix+"agent-guide" {
		t.Errorf("shipped agent guide: %v", list[3])
	}

	templates := rpc(t, srv, "resources/templates/list", `{}`).Result.(map[string]any)
	if got, ok := templates["resourceTemplates"].([]any); !ok || len(got) != 0 {
		t.Errorf("want an empty template list, got %v", templates)
	}
}

func TestResourcesReadAgentGuide(t *testing.T) {
	l := &guideLister{
		rows: []DocumentSummary{
			inForce("copy", "Agent Guide (old)"), // substring hit, not the guide
			{DocumentID: "draft", Title: "Agent Guide", Status: "pending", Valid: true},
			inForce("guide", "Agent Guide"),
			inForce("second", "Agent Guide"),
		},
		texts: map[string]string{"guide": "# Agent Guide\n\nRules.", "second": "other"},
	}
	srv := newTestServerWithLister(l)
	r := rpc(t, srv, "resources/read", `{"uri":"knowledge://agent-guide"}`)
	if r.Error != nil {
		t.Fatalf("unexpected error %+v", r.Error)
	}
	contents := r.Result.(map[string]any)["contents"].([]any)
	c := contents[0].(map[string]any)
	if c["uri"] != agentGuideURI || c["mimeType"] != "text/markdown" || c["text"] != "# Agent Guide\n\nRules." {
		t.Errorf("unexpected contents %v", c)
	}
	if len(l.readIDs) != 1 || l.readIDs[0] != "guide" {
		t.Errorf("want the oldest approved exact match read, got %v", l.readIDs)
	}
	if q := l.queries[0]; q.Title != onboardingDocTitle || q.Sort != "created" || q.Order != "asc" {
		t.Errorf("unexpected lookup query %+v", q)
	}
	for _, c := range l.claims {
		if c != `{"sub":"alice"}` {
			t.Errorf("lookup did not run under the caller's claims: %q", c)
		}
	}
}

func TestResourcesReadMissingGuide(t *testing.T) {
	for name, l := range map[string]*guideLister{
		"no document":         {rows: []DocumentSummary{inForce("x", "Agent Guide draft")}},
		"only a draft":        {rows: []DocumentSummary{{DocumentID: "d", Title: "Agent Guide", Status: "pending", Valid: true}}},
		"expired":             {rows: []DocumentSummary{{DocumentID: "d", Title: "Agent Guide", Status: "approved", Valid: true, Expired: true}}},
		"gone before reading": {rows: []DocumentSummary{inForce("d", "Agent Guide")}, texts: map[string]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			r := rpc(t, newTestServerWithLister(l), "resources/read", `{"uri":"knowledge://agent-guide"}`)
			if r.Error == nil || r.Error.Code != codeResourceNotFound {
				t.Fatalf("want resource-not-found, got %+v / %v", r.Error, r.Result)
			}
			if !strings.Contains(r.Error.Message, "Agent Guide") {
				t.Errorf("error does not name the guide: %s", r.Error.Message)
			}
			data, _ := json.Marshal(r.Error.Data)
			if !strings.Contains(string(data), agentGuideURI) {
				t.Errorf("error data does not carry the uri: %s", data)
			}
		})
	}
}

func TestResourcesReadErrors(t *testing.T) {
	t.Run("unknown uri", func(t *testing.T) {
		r := rpc(t, newTestServerWithLister(&guideLister{}), "resources/read", `{"uri":"knowledge://nope"}`)
		if r.Error == nil || r.Error.Code != codeResourceNotFound {
			t.Fatalf("got %+v", r.Error)
		}
	})
	t.Run("no uri", func(t *testing.T) {
		r := rpc(t, newTestServerWithLister(&guideLister{}), "resources/read", `{}`)
		if r.Error == nil || r.Error.Code != codeInvalidParams {
			t.Fatalf("got %+v", r.Error)
		}
	})
	t.Run("database failure is internal, not not-found", func(t *testing.T) {
		r := rpc(t, newTestServerWithLister(&guideLister{listErr: errors.New("boom")}), "resources/read", `{"uri":"knowledge://agent-guide"}`)
		if r.Error == nil || r.Error.Code != codeInternalError || strings.Contains(r.Error.Message, "boom") {
			t.Fatalf("got %+v", r.Error)
		}
	})
	t.Run("no lister configured", func(t *testing.T) {
		r := rpc(t, newTestServer(&stubSearcher{}), "resources/read", `{"uri":"knowledge://agent-guide"}`)
		if r.Error == nil || r.Error.Code != codeInternalError {
			t.Fatalf("got %+v", r.Error)
		}
	})
}

func TestPromptsListAndGet(t *testing.T) {
	l := &guideLister{rows: []DocumentSummary{inForce("guide", "Agent Guide")}, texts: map[string]string{"guide": "Rules."}}
	srv := newTestServerWithLister(l)

	prompts := rpc(t, srv, "prompts/list", `{}`).Result.(map[string]any)["prompts"].([]any)
	if len(prompts) != 1 || prompts[0].(map[string]any)["name"] != agentGuidePromptName {
		t.Fatalf("unexpected prompts %v", prompts)
	}

	r := rpc(t, srv, "prompts/get", `{"name":"agent-guide"}`)
	if r.Error != nil {
		t.Fatalf("unexpected error %+v", r.Error)
	}
	messages := r.Result.(map[string]any)["messages"].([]any)
	last := messages[len(messages)-1].(map[string]any)
	content := last["content"].(map[string]any)
	resource, _ := content["resource"].(map[string]any)
	if last["role"] != "user" || content["type"] != "resource" || resource["uri"] != agentGuideURI || resource["text"] != "Rules." {
		t.Errorf("guide not embedded as a resource: %v", last)
	}
}

func TestPromptsGetErrors(t *testing.T) {
	t.Run("unknown prompt", func(t *testing.T) {
		r := rpc(t, newTestServerWithLister(&guideLister{}), "prompts/get", `{"name":"nope"}`)
		if r.Error == nil || r.Error.Code != codeInvalidParams {
			t.Fatalf("got %+v", r.Error)
		}
	})
	t.Run("missing guide", func(t *testing.T) {
		r := rpc(t, newTestServerWithLister(&guideLister{}), "prompts/get", `{"name":"agent-guide"}`)
		if r.Error == nil || r.Error.Code != codeResourceNotFound {
			t.Fatalf("got %+v", r.Error)
		}
	})
}

func TestHandbookResourceAndTool(t *testing.T) {
	srv := newTestServerWithLister(&guideLister{})
	res := rpc(t, srv, "resources/read", `{"uri":"knowledge://handbook/de"}`).Result.(map[string]any)
	text := res["contents"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(text, "# Was The Knowledge ist") {
		t.Errorf("German handbook starts %q", text[:30])
	}
	if e := rpc(t, srv, "resources/read", `{"uri":"knowledge://handbook/xx"}`).Error; e == nil || e.Code != codeResourceNotFound {
		t.Errorf("unknown language: %+v", e)
	}
	out, rerr := srv.callHandbook(context.Background(), "{}", readHandbookToolName, json.RawMessage(`{"query":"Schichtübergabe","lang":"de"}`))
	if rerr != nil || out["isError"] != false || !strings.Contains(out["content"].([]any)[0].(map[string]any)["text"].(string), "Schichtübergabe") {
		t.Errorf("search: %v %v", out, rerr)
	}
	toc, _ := srv.callHandbook(context.Background(), "{}", readHandbookToolName, nil)
	if !strings.Contains(toc["content"].([]any)[0].(map[string]any)["text"].(string), "id=") {
		t.Errorf("table of contents: %v", toc)
	}
}

func TestShippedResources(t *testing.T) {
	srv := newTestServerWithLister(&guideLister{})
	for uri, start := range map[string]string{
		"knowledge://shipped/agent-guide":   "# Agent Guide",
		"knowledge://shipped/user-guide/de": "# Willkommen",
	} {
		r := rpc(t, srv, "resources/read", `{"uri":"`+uri+`"}`)
		if r.Error != nil {
			t.Fatalf("%s: %+v", uri, r.Error)
		}
		text := r.Result.(map[string]any)["contents"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.HasPrefix(text, start) {
			t.Errorf("%s starts with %q", uri, text[:min(40, len(text))])
		}
	}
	if r := rpc(t, srv, "resources/read", `{"uri":"knowledge://shipped/user-guide/fr"}`); r.Error == nil {
		t.Error("an unknown language must not be found")
	}
}
