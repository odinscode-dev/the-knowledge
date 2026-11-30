package mcp

import (
	"context"
	"strings"
	"testing"
)

// memoryViews is ToolViews in memory, for one account.
type memoryViews struct {
	tools []string
	known bool
}

func (m *memoryViews) Seen(_ context.Context, _ string, current []string, _ string) ([]string, bool, error) {
	before, known := m.tools, m.known
	m.tools, m.known = append([]string(nil), current...), true
	return before, known, nil
}

func briefText(t *testing.T, srv *Server, ctx context.Context) string {
	t.Helper()
	resp, _, err := srv.Handle(ctx, `{"sub":"alice"}`,
		[]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"project_brief","arguments":{"key":"TK"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return string(resp)
}

func TestProjectBriefNamesNewToolsOnce(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	srv.SetRoleReader(fixedRole("user2"))
	views := &memoryViews{}
	srv.SetToolViews(views)

	first := briefText(t, srv, context.Background())
	if !strings.Contains(first, "TK version ") || strings.Contains(first, "New tools since") {
		t.Fatalf("the first brief names the version and no news:\n%s", first)
	}

	// An update added list_tools and create_user since the last brief.
	var without []string
	for _, n := range views.tools {
		if n != "list_tools" && n != "create_user" {
			without = append(without, n)
		}
	}
	views.tools = without

	second := briefText(t, srv, context.Background())
	if !strings.Contains(second, "New tools since your last brief") || !strings.Contains(second, "- list_tools [Help]: ") {
		t.Fatalf("the brief after the update must name list_tools:\n%s", second)
	}
	if strings.Contains(second, "create_user") {
		t.Errorf("a user2 account must not be told about create_user:\n%s", second)
	}

	if third := briefText(t, srv, context.Background()); strings.Contains(third, "New tools since") {
		t.Errorf("new tools are named once, not again:\n%s", third)
	}
}
