package rlstest

import (
	"net/http"
	"strings"
	"testing"
)

// TestPromptLibrary_OverMCP: a "Prompt: ..." document stored like any other
// appears in prompts/list for an account that can see it, not for one that cannot,
// and prompts/get fills its placeholders.
func TestPromptLibrary_OverMCP(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	writer, dept := queueWriter(t)
	outsider := newUser(t, "user1")
	title := "Prompt: Release bauen " + randSuffix()

	if text, _, isErr := mcpTool(t, call, writer, "add_knowledge", map[string]any{
		"title": title, "departments": []string{dept}, "entities": []any{}, "relations": []any{},
		"chunks":    []string{"> Baut ein Release.\n\nBaue Version {{version}} und schreibe {{notes|keine Notizen}}."},
		"preflight": map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true},
	}); isErr {
		t.Fatalf("add_knowledge: %q", text)
	}
	name := "release-bauen-" + strings.ToLower(title[len("Prompt: Release bauen "):])

	list := func(user string) string {
		return call(user, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`).Body.String()
	}
	if body := list(writer); !strings.Contains(body, `"name":"`+name+`"`) || !strings.Contains(body, "Baut ein Release.") || !strings.Contains(body, `"name":"version"`) {
		t.Errorf("writer's prompt list: %s", body)
	}
	if body := list(outsider); strings.Contains(body, name) {
		t.Errorf("an account outside the department must not get the prompt: %s", body)
	}
	body := call(writer, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"`+name+`","arguments":{"version":"1.4.0"}}}`).Body.String()
	if !strings.Contains(body, "Baue Version 1.4.0 und schreibe keine Notizen.") {
		t.Errorf("prompts/get: %s", body)
	}
}
