package rlstest

import (
	"strings"
	"testing"
)

// TestProjects_OverMCP: a project registered with set_project is listed for
// everyone, changed only by its creator or an admin, audited, and project_brief returns
// its registration, the caller's own working memory for the key and the recently
// changed documents of its departments in one answer.
func TestProjects_OverMCP(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	writer, dept := queueWriter(t)
	other := newUser(t, "user1")
	admin := newUser(t, "admin")
	key := "P" + randSuffix()

	text, sc, isErr := mcpTool(t, call, writer, "set_project", map[string]any{
		"key": key, "name": "Testprojekt", "repository": "ssh://git@git.example.com:2222/org/x.git", "ticket_project": "PX",
		"departments": []string{dept},
	})
	if isErr || !strings.Contains(text, "Testprojekt") || !strings.Contains(text, "tickets PX") {
		t.Fatalf("set_project: %v %q %v", isErr, text, sc)
	}
	if text, _, isErr := mcpTool(t, call, writer, "set_project", map[string]any{"key": key, "departments": []string{"no such department"}}); !isErr || !strings.Contains(text, "unknown department") {
		t.Errorf("unknown department: %v %q", isErr, text)
	}

	// Everyone sees it; only creator and admin change it.
	if text, _, _ := mcpTool(t, call, other, "list_projects", map[string]any{}); !strings.Contains(text, key) {
		t.Errorf("list for another account: %q", text)
	}
	if text, _, isErr := mcpTool(t, call, other, "set_project", map[string]any{"key": strings.ToLower(key), "name": "Übernommen"}); !isErr || !strings.Contains(text, "creator or an admin") {
		t.Errorf("another account changed it: %v %q", isErr, text)
	}
	if text, _, isErr := mcpTool(t, call, other, "delete_project", map[string]any{"key": key}); !isErr {
		t.Errorf("another account deleted it: %q", text)
	}
	if text, _, isErr := mcpTool(t, call, admin, "set_project", map[string]any{"key": key, "description": "Vom Admin ergänzt."}); isErr {
		t.Errorf("admin change refused: %q", text)
	}

	// The brief: registration, own memory, documents.
	preflight := map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true}
	if text, _, isErr := mcpTool(t, call, writer, "add_knowledge", map[string]any{
		"title": "Entscheidung im Testprojekt", "departments": []string{dept}, "entities": []any{}, "relations": []any{},
		"chunks": []string{"Wir nehmen Postgres."}, "preflight": preflight,
	}); isErr {
		t.Fatalf("add_knowledge: %q", text)
	}
	if text, _, isErr := mcpTool(t, call, writer, "remember", map[string]any{"project": key, "text": "Offener Faden: Backup prüfen"}); isErr {
		t.Fatalf("remember: %q", text)
	}
	text, _, isErr = mcpTool(t, call, writer, "project_brief", map[string]any{"key": key})
	if isErr {
		t.Fatalf("project_brief: %q", text)
	}
	for _, want := range []string{"Testprojekt", "Vom Admin ergänzt.", "Offener Faden: Backup prüfen", "Entscheidung im Testprojekt"} {
		if !strings.Contains(text, want) {
			t.Errorf("brief lacks %q: %q", want, text)
		}
	}
	// Another account gets the registration but not the writer's memory.
	text, _, _ = mcpTool(t, call, other, "project_brief", map[string]any{"key": key})
	if strings.Contains(text, "Backup prüfen") || !strings.Contains(text, "Testprojekt") {
		t.Errorf("another account's brief: %q", text)
	}

	var audited int
	if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from audit.event where target_type = 'project' and detail->>'key' = $1`, key).Scan(&audited); err != nil || audited < 2 {
		t.Errorf("audit rows: %d %v", audited, err)
	}
	if text, _, isErr := mcpTool(t, call, writer, "delete_project", map[string]any{"key": key}); isErr {
		t.Errorf("creator delete: %q", text)
	}
	if text, _, _ := mcpTool(t, call, writer, "project_brief", map[string]any{"key": key}); !strings.Contains(text, "not registered") || !strings.Contains(text, "Backup prüfen") {
		t.Errorf("brief after delete keeps the memory: %q", text)
	}
}
