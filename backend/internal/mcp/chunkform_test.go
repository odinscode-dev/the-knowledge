package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const preflightOK = `"preflight":{"user_confirmed":true,"sources_fully_extracted":true,"chunking_reviewed":true}`

// writeCall sends add_knowledge or update_knowledge with the given text/chunks fields
// (a JSON fragment, may be empty) and returns the result.
func writeCall(t *testing.T, srv *Server, tool, fields string) map[string]any {
	t.Helper()
	args := `"title":"T","entities":[],"relations":[],` + preflightOK
	if tool == updateToolName {
		args = `"document_id":"doc-1",` + args
	}
	if fields != "" {
		args += "," + fields
	}
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":70,"method":"tools/call","params":{"name":%q,"arguments":{%s}}}`, tool, args)
	resp, _, err := srv.Handle(context.Background(), "{}", []byte(req))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return decode(t, resp).Result.(map[string]any)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestWriteForms: add_knowledge and update_knowledge take the document once —
// as chunks alone or as text with marker lines — or, as before, both; every form hands
// the same text/chunks pair to the write.
func TestWriteForms(t *testing.T) {
	marked := "# Setup\nInstall it.\n<<<chunk>>>\n# Use\nRun it.\n"
	wantText := "# Setup\nInstall it.\n# Use\nRun it."
	wantChunks := []string{"# Setup\nInstall it.\n", "# Use\nRun it."}

	forms := []struct {
		name   string
		fields string
	}{
		{"text with markers", `"text":` + jsonString(marked)},
		{"chunks alone", `"chunks":["# Setup\nInstall it.\n","# Use\nRun it.\n"]`},
		{"both, as before", `"text":` + jsonString(wantText) + `,"chunks":["# Setup\nInstall it.\n","# Use\nRun it."]`},
	}
	for _, form := range forms {
		t.Run("add: "+form.name, func(t *testing.T) {
			ig := &stubIngester{docID: "doc-1", chunkCount: 2, status: "approved"}
			result := writeCall(t, newTestServerWith(&stubSearcher{}, ig), ingestToolName, form.fields)
			if result["isError"] == true {
				t.Fatalf("refused: %s", textOf(result))
			}
			if ig.gotArgs.text != wantText || !reflect.DeepEqual(ig.gotArgs.chunks, wantChunks) {
				t.Errorf("got text %q, chunks %q; want %q, %q", ig.gotArgs.text, ig.gotArgs.chunks, wantText, wantChunks)
			}
		})
		t.Run("update: "+form.name, func(t *testing.T) {
			up := &stubUpdater{chunkCount: 2, status: "approved"}
			result := writeCall(t, newTestServerWithUpdater(up), updateToolName, form.fields)
			if result["isError"] == true {
				t.Fatalf("refused: %s", textOf(result))
			}
			if up.gotArgs.text != wantText || !reflect.DeepEqual(up.gotArgs.chunks, wantChunks) {
				t.Errorf("got text %q, chunks %q; want %q, %q", up.gotArgs.text, up.gotArgs.chunks, wantText, wantChunks)
			}
		})
	}

	// Both forms keep today's exact check: the text is passed on untouched for it.
	t.Run("both: the text is passed on as sent", func(t *testing.T) {
		ig := &stubIngester{docID: "doc-1"}
		writeCall(t, newTestServerWith(&stubSearcher{}, ig), ingestToolName, `"text":"a\n","chunks":["a"]`)
		if ig.gotArgs.text != "a\n" || !reflect.DeepEqual(ig.gotArgs.chunks, []string{"a"}) {
			t.Errorf("got %q, %q", ig.gotArgs.text, ig.gotArgs.chunks)
		}
	})
}

// TestWriteFormErrors: what is refused before the write, and the hint a refused
// split gets in the form the caller used.
func TestWriteFormErrors(t *testing.T) {
	refused := []struct {
		name, fields, want string
	}{
		{"neither text nor chunks", ``, "text is required"},
		{"text without a marker", `"text":"one long text"`, "no chunk split"},
		{"marker at the start", `"text":"<<<chunk>>>\nbody"`, "chunk 1 is empty"},
		{"two markers in a row", `"text":"a\n<<<chunk>>>\n\n<<<chunk>>>\nb"`, "chunk 2 is empty"},
		{"marker at the end", `"text":"a\n<<<chunk>>>\n"`, "chunk 2 is empty"},
		{"empty chunks", `"chunks":[]`, "both empty"},
		{"blank chunks", `"chunks":["  ","\n"]`, "both empty"},
	}
	for _, c := range refused {
		for _, tool := range []string{ingestToolName, updateToolName} {
			t.Run(tool+": "+c.name, func(t *testing.T) {
				ig := &stubIngester{docID: "doc-1"}
				up := &stubUpdater{}
				srv := newTestServerWith(&stubSearcher{}, ig)
				if tool == updateToolName {
					srv = newTestServerWithUpdater(up)
				}
				result := writeCall(t, srv, tool, c.fields)
				if result["isError"] != true || !strings.Contains(textOf(result), c.want) {
					t.Errorf("want an error containing %q, got %v", c.want, result)
				}
				if ig.gotArgs.title != "" || up.gotArgs.title != "" {
					t.Error("the write was called anyway")
				}
			})
		}
	}

	t.Run("a refused split in marker form says what a chunk is there", func(t *testing.T) {
		ig := &stubIngester{err: errors.New("invalid chunks: chunk 1 has 900 characters, exceeding the 800-character limit")}
		result := writeCall(t, newTestServerWith(&stubSearcher{}, ig), ingestToolName, `"text":"a\n<<<chunk>>>\nb"`)
		if text := textOf(result); !strings.Contains(text, "900 characters") || !strings.Contains(text, "between two lines consisting solely of <<<chunk>>>") {
			t.Errorf("text = %q", text)
		}
	})
	t.Run("markers in text next to chunks are named", func(t *testing.T) {
		up := &stubUpdater{err: errors.New("invalid chunks: chunks do not reconstruct the original text exactly")}
		result := writeCall(t, newTestServerWithUpdater(up), updateToolName, `"text":"a\n<<<chunk>>>\nb","chunks":["a\n","b"]`)
		if text := textOf(result); !strings.Contains(text, "not both") {
			t.Errorf("text = %q", text)
		}
	})
	t.Run("other errors pass unchanged", func(t *testing.T) {
		ig := &stubIngester{err: errors.New("a department is required")}
		result := writeCall(t, newTestServerWith(&stubSearcher{}, ig), ingestToolName, `"text":"a\n<<<chunk>>>\nb"`)
		if text := textOf(result); text != "a department is required" {
			t.Errorf("text = %q", text)
		}
	})
}

// TestWriteToolSchemasRecommendTheShortForm: text and chunks are no longer both
// required, and the descriptions steer to sending the document once.
func TestWriteToolSchemasRecommendTheShortForm(t *testing.T) {
	for _, def := range []map[string]any{ingestToolDefinition(), updateToolDefinition()} {
		schema := def["inputSchema"].(map[string]any)
		for _, r := range schema["required"].([]string) {
			if r == "text" || r == "chunks" {
				t.Errorf("%s still requires %s", def["name"], r)
			}
		}
		props := schema["properties"].(map[string]any)
		text := props["text"].(map[string]any)["description"].(string)
		chunks := props["chunks"].(map[string]any)["description"].(string)
		if !strings.Contains(text, "<<<chunk>>>") || !strings.Contains(chunks, "ONCE") || !strings.Contains(def["description"].(string), "<<<chunk>>>") {
			t.Errorf("%s does not recommend the marker form", def["name"])
		}
	}
}
