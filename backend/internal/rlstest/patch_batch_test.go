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

// TestPatch_OverMCP: patch_knowledge changes a document by chunk number. The
// stored chunks become the patched list, unchanged chunks keep their vectors (only the
// new passages wait for the index queue), the previous text is archived as a version,
// and a second account that cannot write the document cannot patch it.
func TestPatch_OverMCP(t *testing.T) {
	requireDB(t)
	call, svc := apiFor(t)
	writer, dept := queueWriter(t)
	preflight := map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true}

	text, sc, isErr := mcpTool(t, call, writer, "add_knowledge", map[string]any{
		"title": "Heizung", "departments": []string{dept}, "entities": []any{}, "relations": []any{}, "preflight": preflight,
		"text": "# Brenner\nZündet bei 40 Grad.\n<<<chunk>>>\n# Pumpe\nLäuft immer.\n<<<chunk>>>\n# Wartung\nJährlich im Herbst.\n",
	})
	if isErr {
		t.Fatalf("add_knowledge refused: %s", text)
	}
	doc, _ := sc["document_id"].(string)
	if ran, err := svc.IndexDocument(ctx(), doc); err != nil || !ran {
		t.Fatalf("index job: ran=%v err=%v", ran, err)
	}
	_, before := chunkVectors(t, doc)
	for i, f := range before {
		if f == -1 {
			t.Fatalf("chunk %d has no vector after indexing", i+1)
		}
	}

	text, sc, isErr = mcpTool(t, call, writer, "patch_knowledge", map[string]any{
		"document_id": doc, "preflight": preflight,
		"edits": []any{
			map[string]any{"op": "replace", "chunk": 2, "text": "# Pumpe\nLäuft nur bei Bedarf."},
			map[string]any{"op": "append", "text": "# Störung\nRot blinkt: Druck prüfen."},
		},
	})
	if isErr {
		t.Fatalf("patch_knowledge refused: %s", text)
	}
	if sc["chunks"] != float64(4) || sc["index_status"] != "indexing" || !strings.Contains(text, "Graph links kept") {
		t.Errorf("patch answer: %q %v", text, sc)
	}
	stored, chunks := storedTextAndChunks(t, doc)
	want := []string{"# Brenner\nZündet bei 40 Grad.\n", "# Pumpe\nLäuft nur bei Bedarf.\n", "# Wartung\nJährlich im Herbst.\n", "# Störung\nRot blinkt: Druck prüfen."}
	if !reflect.DeepEqual(chunks, want) || stored != strings.Join(want, "") {
		t.Errorf("after patch: text %q, chunks %q", stored, chunks)
	}
	var title string
	if err := adminDB.Pool().QueryRow(ctx(), `select title from public.documents where id = $1::uuid`, doc).Scan(&title); err != nil || title != "Heizung" {
		t.Errorf("the title must stay without a new one: %q %v", title, err)
	}
	_, after := chunkVectors(t, doc)
	if after[0] != before[0] || after[2] != before[2] {
		t.Errorf("unchanged chunks must keep their vectors: before %v, after %v", before, after)
	}
	if after[1] != -1 || after[3] != -1 {
		t.Errorf("changed and new chunks must wait for the queue: %v", after)
	}
	var versions int
	if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from public.document_versions where document_id = $1::uuid`, doc).Scan(&versions); err != nil || versions != 1 {
		t.Errorf("the patched-over text must be archived once: %d %v", versions, err)
	}
	if ran, err := svc.IndexDocument(ctx(), doc); err != nil || !ran {
		t.Fatalf("index job after patch: ran=%v err=%v", ran, err)
	}
	if _, indexed := chunkVectors(t, doc); indexed[1] == -1 || indexed[3] == -1 {
		t.Errorf("the queue must embed the new chunks: %v", indexed)
	}

	// Bad edits are refused and change nothing.
	for name, edits := range map[string][]any{
		"chunk out of range": {map[string]any{"op": "delete", "chunk": 9}},
		"two edits of one":   {map[string]any{"op": "delete", "chunk": 1}, map[string]any{"op": "replace", "chunk": 1, "text": "x"}},
		"delete everything":  {map[string]any{"op": "delete", "chunk": 1}, map[string]any{"op": "delete", "chunk": 2}, map[string]any{"op": "delete", "chunk": 3}, map[string]any{"op": "delete", "chunk": 4}},
		"oversized passage":  {map[string]any{"op": "append", "text": strings.Repeat("Lang. ", 200)}},
	} {
		text, _, isErr := mcpTool(t, call, writer, "patch_knowledge", map[string]any{"document_id": doc, "preflight": preflight, "edits": edits})
		if !isErr {
			t.Errorf("%s: accepted: %q", name, text)
		}
	}
	if again, _ := storedTextAndChunks(t, doc); again != stored {
		t.Errorf("a refused patch changed the text to %q", again)
	}

	// Someone outside the department cannot patch it.
	outsider := newUser(t, "user1")
	text, _, isErr = mcpTool(t, call, outsider, "patch_knowledge", map[string]any{
		"document_id": doc, "preflight": preflight, "edits": []any{map[string]any{"op": "delete", "chunk": 1}},
	})
	if !isErr || !strings.Contains(text, "no such document") {
		t.Errorf("outsider patch: %v %q", isErr, text)
	}

	// Chunks that overlap (the server's own split) cannot be patched by number.
	if _, err := adminDB.Pool().Exec(ctx(), `update public.document_chunks set content = 'Überlappung ' || content where document_id = $1::uuid and chunk_index = 1`, doc); err != nil {
		t.Fatal(err)
	}
	text, _, isErr = mcpTool(t, call, writer, "patch_knowledge", map[string]any{
		"document_id": doc, "preflight": preflight, "edits": []any{map[string]any{"op": "delete", "chunk": 1}},
	})
	if !isErr || !strings.Contains(text, "update_knowledge") {
		t.Errorf("overlapping chunks: %v %q", isErr, text)
	}
}

// TestAddKnowledge_Batch: several documents in one add_knowledge call are stored
// one by one; a faulty one is named and does not stop the others.
func TestAddKnowledge_Batch(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	writer, dept := queueWriter(t)
	doc := func(title, text string) map[string]any {
		return map[string]any{"title": title, "departments": []string{dept}, "entities": []any{}, "relations": []any{}, "chunks": []string{text}}
	}
	broken := doc("Ohne Beziehungen", "Text.")
	delete(broken, "relations")

	text, sc, isErr := mcpTool(t, call, writer, "add_knowledge", map[string]any{
		"preflight": map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true},
		"documents": []any{doc("Erstens", "Eins."), broken, doc("Drittens", "Drei.")},
	})
	if isErr {
		t.Fatalf("batch refused: %s", text)
	}
	if sc["stored"] != float64(2) || !strings.Contains(text, "2 of 3 document(s) stored") || !strings.Contains(text, "NOT stored: entities and relations are required") {
		t.Errorf("batch answer: %q %v", text, sc)
	}
	results, _ := sc["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("results: %v", sc["results"])
	}
	for _, i := range []int{0, 2} {
		id, _ := results[i].(map[string]any)["document_id"].(string)
		if id == "" {
			t.Errorf("result %d has no id: %v", i+1, results[i])
			continue
		}
		var n int
		if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from public.documents where id = $1::uuid`, id).Scan(&n); err != nil || n != 1 {
			t.Errorf("document %d not stored", i+1)
		}
	}

	// Mixing a single document with documents is refused.
	text, _, isErr = mcpTool(t, call, writer, "add_knowledge", map[string]any{
		"title":     "Beides",
		"preflight": map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true},
		"documents": []any{doc("Erstens", "Eins.")},
	})
	if !isErr || !strings.Contains(text, "not both") {
		t.Errorf("mixed call: %v %q", isErr, text)
	}
}

// TestTrustedWriteToken: a token marked trusted_write in the web interface lets
// its agent store without preflight.user_confirmed, and is told so at initialize; an
// ordinary token is still asked for it; a token cannot mark itself or mint a marked one.
func TestTrustedWriteToken(t *testing.T) {
	requireDB(t)
	handler, signer, _ := apiHandler(t)
	writer, dept := queueWriter(t)

	session := func(method, path, body string) *httptest.ResponseRecorder {
		token, _, err := signer.MintWithClaims(writer, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	bearer := func(pat, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+pat)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	type created struct {
		ID           string `json:"id"`
		Token        string `json:"token"`
		TrustedWrite bool   `json:"trusted_write"`
	}
	mint := func(body string) created {
		rec := session(http.MethodPost, "/api/v1/tokens", body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("token create = %d %s", rec.Code, rec.Body)
		}
		var c created
		if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	add := func(pat, title string) (string, bool) {
		args, _ := json.Marshal(map[string]any{
			"title": title, "departments": []string{dept}, "entities": []any{}, "relations": []any{}, "chunks": []string{"Inhalt."},
			"preflight": map[string]any{"sources_fully_extracted": true, "chunking_reviewed": true},
		})
		rec := bearer(pat, http.MethodPost, "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_knowledge","arguments":%s}}`, args))
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
			t.Fatalf("add_knowledge: %d %s", rec.Code, rec.Body)
		}
		return out.Result.Content[0].Text, out.Result.IsError
	}
	instructions := func(pat string) string {
		rec := bearer(pat, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
		var out struct {
			Result struct {
				Instructions string `json:"instructions"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("initialize: %d %s", rec.Code, rec.Body)
		}
		return out.Result.Instructions
	}

	plain := mint(`{"label":"normal"}`)
	if plain.TrustedWrite {
		t.Fatal("a token must not be trusted by default")
	}
	if text, isErr := add(plain.Token, "Ohne Zustimmung"); !isErr || !strings.Contains(text, "user_confirmed") {
		t.Errorf("an ordinary token without user_confirmed: %v %q", isErr, text)
	}
	if strings.Contains(instructions(plain.Token), "may save without asking") {
		t.Error("an ordinary token must not be told it may save without asking")
	}

	trusted := mint(`{"label":"vertraut","trusted_write":true}`)
	if !trusted.TrustedWrite {
		t.Fatal("trusted_write not stored")
	}
	if text, isErr := add(trusted.Token, "Direkt gespeichert"); isErr {
		t.Errorf("a trusted token without user_confirmed was refused: %q", text)
	}
	if !strings.Contains(instructions(trusted.Token), "may save without asking") {
		t.Error("a trusted token must be told at initialize")
	}

	// A token cannot mark itself, nor mint a marked one.
	if rec := bearer(plain.Token, http.MethodPatch, "/api/v1/tokens/"+plain.ID, `{"trusted_write":true}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "token_trusted_needs_session") {
		t.Errorf("token marks itself = %d %s", rec.Code, rec.Body)
	}
	if rec := bearer(plain.Token, http.MethodPost, "/api/v1/tokens", `{"label":"x","trusted_write":true}`); rec.Code != http.StatusForbidden {
		t.Errorf("token mints a trusted one = %d %s", rec.Code, rec.Body)
	}

	// The person switches it off again in the web interface; the audit log has both.
	rec := session(http.MethodPatch, "/api/v1/tokens/"+trusted.ID, `{"trusted_write":false}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"trusted_write":false`) {
		t.Fatalf("switch off = %d %s", rec.Code, rec.Body)
	}
	if text, isErr := add(trusted.Token, "Wieder mit Zustimmung"); !isErr || !strings.Contains(text, "user_confirmed") {
		t.Errorf("after switching off: %v %q", isErr, text)
	}
	if rec := session(http.MethodPatch, "/api/v1/tokens/"+trusted.ID, `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("empty update = %d %s", rec.Code, rec.Body)
	}
	var audited int
	if err := adminDB.Pool().QueryRow(ctx(), `
		select count(*) from audit.event where target_id = $1 and detail ? 'trusted_write'
	`, trusted.ID).Scan(&audited); err != nil || audited < 2 {
		t.Errorf("audit rows with trusted_write: %d %v", audited, err)
	}
}
