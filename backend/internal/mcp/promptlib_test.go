package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPromptName(t *testing.T) {
	for title, want := range map[string]string{
		"Prompt: Release bauen":            "release-bauen",
		"prompt:   Zeit buchen (YouTrack)": "zeit-buchen-youtrack",
		"PROMPT: Über – Größe!":            "über-größe",
	} {
		if got := promptName(title); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
	if isPromptTitle("Prompt:") || isPromptTitle("Prompts sind toll") || !isPromptTitle("prompt: x") {
		t.Error("isPromptTitle")
	}
}

func TestFillPrompt(t *testing.T) {
	text := "Ticket {{ticket}} auf Done, {{minutes|30}} Minuten, Ticket {{ticket}} prüfen."
	args := promptArguments(text)
	want := []promptArgument{{name: "ticket", required: true}, {name: "minutes", fallback: "30"}}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("arguments %+v", args)
	}
	got, missing := fillPrompt(text, map[string]string{"ticket": "TK-18"})
	if len(missing) != 0 || got != "Ticket TK-18 auf Done, 30 Minuten, Ticket TK-18 prüfen." {
		t.Errorf("filled %q missing %v", got, missing)
	}
	if _, missing := fillPrompt(text, nil); !reflect.DeepEqual(missing, []string{"ticket"}) {
		t.Errorf("missing %v", missing)
	}
}

// a "Prompt: ..." document appears in prompts/list with its placeholders as
// arguments, and prompts/get returns its text filled in.
func TestPromptLibrary_ListAndGet(t *testing.T) {
	lst := &stubLister{
		page: DocumentListPage{Documents: []DocumentSummary{
			{DocumentID: "p1", Title: "Prompt: Zeit buchen"},
			{DocumentID: "x", Title: "Kein Prompt: nur im Titel"},
		}},
		doc: DocumentContent{
			DocumentSummary: DocumentSummary{DocumentID: "p1", Title: "Prompt: Zeit buchen"},
			Text:            "> Bucht die Zeit auf ein Ticket.\n\nBuche {{minutes|5}} Minuten auf {{ticket}}.",
		},
	}
	s := newTestServerWithLister(lst)

	list := s.promptsList(context.Background(), "{}")["prompts"].([]any)
	if len(list) != 2 {
		t.Fatalf("prompts: %v", list)
	}
	p := list[1].(map[string]any)
	if p["name"] != "zeit-buchen" || p["description"] != "Bucht die Zeit auf ein Ticket." || len(p["arguments"].([]any)) != 2 {
		t.Errorf("library prompt entry: %v", p)
	}
	if q := lst.got.query; q.Filter.Status != "approved" || q.Filter.Validity != "current" {
		t.Errorf("only approved, current documents may be offered: %+v", q)
	}

	res, rerr := s.promptsGet(context.Background(), "{}", json.RawMessage(`{"name":"zeit-buchen","arguments":{"ticket":"TK-18"}}`))
	if rerr != nil {
		t.Fatal(rerr.Message)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), "Buche 5 Minuten auf TK-18.") || !strings.Contains(string(raw), "document_id=p1") {
		t.Errorf("get: %s", raw)
	}
	if _, rerr := s.promptsGet(context.Background(), "{}", json.RawMessage(`{"name":"zeit-buchen"}`)); rerr == nil || !strings.Contains(rerr.Message, "ticket") {
		t.Errorf("a missing required argument must be named: %v", rerr)
	}
	if _, rerr := s.promptsGet(context.Background(), "{}", json.RawMessage(`{"name":"gibt-es-nicht"}`)); rerr == nil {
		t.Error("an unknown prompt must be refused")
	}
}
