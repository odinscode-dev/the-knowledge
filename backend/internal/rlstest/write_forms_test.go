package rlstest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// mcpTool calls one MCP tool as userID through the whole HTTP stack and returns the
// text and structured content of its answer.
func mcpTool(t *testing.T, call func(userID, method, path, body string) *httptest.ResponseRecorder, userID, tool string, args map[string]any) (string, map[string]any, bool) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	rec := call(userID, http.MethodPost, "/mcp",
		fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, raw))
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Structured map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
		t.Fatalf("%s: %d %s", tool, rec.Code, rec.Body)
	}
	return out.Result.Content[0].Text, out.Result.Structured, out.Result.IsError
}

func storedTextAndChunks(t *testing.T, docID string) (string, []string) {
	t.Helper()
	var text string
	if err := adminDB.Pool().QueryRow(ctx(), `select text from public.documents where id = $1::uuid`, docID).Scan(&text); err != nil {
		t.Fatal(err)
	}
	contents, _ := chunkVectors(t, docID)
	return text, contents
}

// TestWriteForms_OverMCP: a document sent once — as text with marker
// lines, then corrected as chunks alone — is stored with the text the agent meant and
// its split, answered with index_status indexing, and read_knowledge follows it to ready.
func TestWriteForms_OverMCP(t *testing.T) {
	requireDB(t)
	call, svc := apiFor(t)
	writer, dept := queueWriter(t)
	preflight := map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true}

	text, sc, isErr := mcpTool(t, call, writer, "add_knowledge", map[string]any{
		"title": "Pumpe", "departments": []string{dept}, "entities": []any{}, "relations": []any{}, "preflight": preflight,
		"text": "# Aufbau\nZwei Schrauben.\n<<<chunk>>>\n# Betrieb\nNie trocken laufen lassen.\n",
	})
	if isErr {
		t.Fatalf("add_knowledge refused: %s", text)
	}
	if sc["index_status"] != "indexing" || !strings.Contains(text, "index_status=indexing") {
		t.Errorf("add answer: %q %v, want index_status indexing", text, sc)
	}
	doc, _ := sc["document_id"].(string)
	stored, chunks := storedTextAndChunks(t, doc)
	if stored != "# Aufbau\nZwei Schrauben.\n# Betrieb\nNie trocken laufen lassen." ||
		!reflect.DeepEqual(chunks, []string{"# Aufbau\nZwei Schrauben.\n", "# Betrieb\nNie trocken laufen lassen."}) {
		t.Errorf("stored text %q, chunks %q", stored, chunks)
	}

	text, _, isErr = mcpTool(t, call, writer, "update_knowledge", map[string]any{
		"document_id": doc, "title": "Pumpe", "entities": []any{}, "relations": []any{}, "preflight": preflight,
		"chunks": []string{"# Aufbau\nDrei Schrauben.\n", "# Betrieb\nNie trocken laufen lassen.\n"},
	})
	if isErr {
		t.Fatalf("update_knowledge refused: %s", text)
	}
	stored, chunks = storedTextAndChunks(t, doc)
	if stored != "# Aufbau\nDrei Schrauben.\n# Betrieb\nNie trocken laufen lassen." || len(chunks) != 2 {
		t.Errorf("after update: stored text %q, chunks %q", stored, chunks)
	}

	// A refused split names the problem, and nothing changes.
	text, _, isErr = mcpTool(t, call, writer, "update_knowledge", map[string]any{
		"document_id": doc, "title": "Pumpe", "entities": []any{}, "relations": []any{}, "preflight": preflight,
		"text": strings.Repeat("Lang. ", 200) + "\n<<<chunk>>>\nKurz.",
	})
	if !isErr || !strings.Contains(text, "exceeding the 800-character limit") || !strings.Contains(text, "<<<chunk>>>") {
		t.Errorf("an oversized marked chunk: %v %q", isErr, text)
	}
	if again, _ := storedTextAndChunks(t, doc); again != stored {
		t.Errorf("a refused update changed the text to %q", again)
	}

	text, sc, _ = mcpTool(t, call, writer, "read_knowledge", map[string]any{"document_id": doc})
	if sc["index_status"] != "indexing" || !strings.Contains(text, "index=indexing") {
		t.Errorf("read before indexing: %q %v", text, sc)
	}
	if ran, err := svc.IndexDocument(ctx(), doc); err != nil || !ran {
		t.Fatalf("index job: ran=%v err=%v", ran, err)
	}
	text, sc, _ = mcpTool(t, call, writer, "read_knowledge", map[string]any{"document_id": doc})
	if sc["index_status"] != "ready" || !strings.Contains(text, "index=ready") {
		t.Errorf("read after indexing: %q %v", text, sc)
	}
}
