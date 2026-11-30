package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// patchingUpdater is a stubUpdater that also patches, recording what it got.
type patchingUpdater struct {
	stubUpdater
	gotEdits     []ChunkEdit
	gotTitle     string
	gotEntities  *[]GraphEntityArg
	patchErr     error
	patchedCalls int
}

func (p *patchingUpdater) PatchDocument(_ context.Context, _, _, title, _ string, edits []ChunkEdit, entities *[]GraphEntityArg, _ *[]GraphRelationArg) (int, string, WriteOutcome, error) {
	p.patchedCalls++
	p.gotEdits, p.gotTitle, p.gotEntities = edits, title, entities
	if p.patchErr != nil {
		return 0, "", WriteOutcome{}, p.patchErr
	}
	return 4, "approved", WriteOutcome{IndexStatus: "indexing", Graph: GraphEnrichmentStatus{Status: "queued"}}, nil
}

func callPatchTool(t *testing.T, ctx context.Context, u Updater, args string) map[string]any {
	t.Helper()
	s := newTestServerWithUpdater(u)
	res, rerr := s.callPatch(ctx, "{}", json.RawMessage(args))
	if rerr != nil {
		t.Fatalf("rpc error: %v", rerr)
	}
	return res
}

const fullPreflight = `{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}`

func TestPatch_ResolvesEditsAndKeepsGraph(t *testing.T) {
	u := &patchingUpdater{}
	res := callPatchTool(t, context.Background(), u, `{"document_id":"d","title":" Neu ","preflight":`+fullPreflight+`,"edits":[
		{"op":"replace","chunk":2,"text":"eins\n<<<chunk>>>\nzwei"},
		{"op":"delete","chunk":3},
		{"op":"append","text":"drei"}]}`)
	if res["isError"] != false {
		t.Fatalf("refused: %v", res)
	}
	want := []ChunkEdit{
		{Op: "replace", Chunk: 2, Chunks: []string{"eins\n", "zwei"}},
		{Op: "delete", Chunk: 3},
		{Op: "append", Chunks: []string{"drei"}},
	}
	if !reflect.DeepEqual(u.gotEdits, want) {
		t.Errorf("edits = %#v, want %#v", u.gotEdits, want)
	}
	if u.gotTitle != "Neu" || u.gotEntities != nil {
		t.Errorf("title %q, entities %v", u.gotTitle, u.gotEntities)
	}
	if text := resultText(t, res); !strings.Contains(text, "Graph links kept") || !strings.Contains(text, "now 4 passage(s)") {
		t.Errorf("answer: %q", text)
	}
}

func TestPatch_Refusals(t *testing.T) {
	for name, args := range map[string]string{
		"no id":             `{"preflight":` + fullPreflight + `,"edits":[{"op":"delete","chunk":1}]}`,
		"no edits":          `{"document_id":"d","preflight":` + fullPreflight + `}`,
		"entities alone":    `{"document_id":"d","preflight":` + fullPreflight + `,"entities":[],"edits":[{"op":"delete","chunk":1}]}`,
		"no preflight":      `{"document_id":"d","edits":[{"op":"delete","chunk":1}]}`,
		"empty marker part": `{"document_id":"d","preflight":` + fullPreflight + `,"edits":[{"op":"append","text":"a\n<<<chunk>>>\n<<<chunk>>>\nb"}]}`,
	} {
		u := &patchingUpdater{}
		if res := callPatchTool(t, context.Background(), u, args); res["isError"] != true || u.patchedCalls != 0 {
			t.Errorf("%s: %v (calls %d)", name, res, u.patchedCalls)
		}
	}
	// A server whose updater cannot patch says so.
	res := callPatchTool(t, context.Background(), &stubUpdater{}, `{"document_id":"d","preflight":`+fullPreflight+`,"edits":[{"op":"delete","chunk":1}]}`)
	if res["isError"] != true || !strings.Contains(resultText(t, res), "not available") {
		t.Errorf("without a patcher: %v", res)
	}
}

func TestPreflight_TrustedWrite(t *testing.T) {
	noConsent := &PreflightArg{SourcesFullyExtracted: true, ChunkingReviewed: true}
	if msg := preflightError(context.Background(), noConsent); !strings.Contains(msg, "user_confirmed") {
		t.Errorf("an ordinary token must be asked for user_confirmed: %q", msg)
	}
	trusted := WithTrustedWrite(context.Background())
	if msg := preflightError(trusted, noConsent); msg != "" {
		t.Errorf("a trusted token needs no user_confirmed: %q", msg)
	}
	if msg := preflightError(trusted, &PreflightArg{UserConfirmed: true, ChunkingReviewed: true}); !strings.Contains(msg, "sources_fully_extracted") {
		t.Errorf("the other checks stay for a trusted token: %q", msg)
	}
	if msg := preflightError(trusted, nil); !strings.Contains(msg, "user_confirmed is not needed") {
		t.Errorf("missing preflight on a trusted token: %q", msg)
	}
	req := preflightFieldSchema()["required"].([]string)
	if strings.Join(req, ",") != "sources_fully_extracted,chunking_reviewed" {
		t.Errorf("required preflight fields: %v", req)
	}
}

func TestInitialize_TrustedWriteNote(t *testing.T) {
	s := newTestServer(nil)
	instructions := func(ctx context.Context) string {
		raw, _, err := s.Handle(ctx, "{}", []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Result struct {
				Instructions string `json:"instructions"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out.Result.Instructions
	}
	if strings.Contains(instructions(context.Background()), "may save without asking") {
		t.Error("an ordinary token must not get the note")
	}
	if !strings.Contains(instructions(WithTrustedWrite(context.Background())), "may save without asking") {
		t.Error("a trusted token must get the note")
	}
}
