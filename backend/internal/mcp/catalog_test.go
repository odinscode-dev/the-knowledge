package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type fixedRole string

func (r fixedRole) Role(context.Context, string) (string, error) { return string(r), nil }

func TestEveryToolHasACategoryAndNoStaleEntries(t *testing.T) {
	registered := map[string]bool{}
	for _, tool := range registry {
		registered[tool.name] = true
		if catalog[tool.name].category == "" {
			t.Errorf("%s has no category", tool.name)
		}
	}
	for name := range catalog {
		if !registered[name] {
			t.Errorf("catalog names %s, which is not a registered tool", name)
		}
	}
}

func TestToolDescriptionsStartWithTheirCategory(t *testing.T) {
	for _, def := range toolDefinitions() {
		m := def.(map[string]any)
		name := m["name"].(string)
		want := "[" + catalog[name].category + "] "
		if !strings.HasPrefix(m["description"].(string), want) {
			t.Errorf("%s: description does not start with %q", name, want)
		}
	}
}

func TestInstructionsNameEveryTool(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	instructions := rpc(t, srv, "initialize", `{}`).Result.(map[string]any)["instructions"].(string)
	for _, tool := range registry {
		if !strings.Contains(instructions, tool.name) {
			t.Errorf("the instructions do not name %s", tool.name)
		}
	}
	for _, c := range toolCategories {
		if !strings.Contains(instructions, "- "+c.name+": ") {
			t.Errorf("the instructions do not list the category %s", c.name)
		}
	}
}

func listTools(t *testing.T, srv *Server, ctx context.Context, args string) (string, map[string]any) {
	t.Helper()
	resp, _, err := srv.Handle(ctx, `{"sub":"alice"}`,
		[]byte(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_tools","arguments":`+args+`}}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Structured map[string]any `json:"structuredContent"`
			IsError    bool           `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(resp, &out); err != nil {
		t.Fatal(err)
	}
	if out.Result.IsError {
		return "ERROR " + out.Result.Content[0].Text, nil
	}
	return out.Result.Content[0].Text, out.Result.Structured
}

func TestListToolsFollowsRoleScopeAndSecrets(t *testing.T) {
	srv := newTestServer(&stubSearcher{})

	srv.SetRoleReader(fixedRole("admin"))
	all, structured := listTools(t, srv, WithSecretsAccess(context.Background()), `{}`)
	if structured["hidden"].(float64) != 0 {
		t.Errorf("an admin with secrets and full scope should see everything, hidden=%v", structured["hidden"])
	}
	for _, tool := range registry {
		if !strings.Contains(all, "- "+tool.name+": ") {
			t.Errorf("admin list lacks %s", tool.name)
		}
	}

	srv.SetRoleReader(fixedRole("user2"))
	text, _ := listTools(t, srv, context.Background(), `{}`)
	for _, hidden := range []string{"create_user", "read_audit_log", "approve_knowledge", "list_users", "call_with_secret"} {
		if strings.Contains(text, "- "+hidden+":") {
			t.Errorf("user2 without secrets sees %s", hidden)
		}
	}
	for _, shown := range []string{"search_knowledge", "create_task_list", "read_handbook", "list_tools"} {
		if !strings.Contains(text, "- "+shown+":") {
			t.Errorf("user2 does not see %s", shown)
		}
	}

	readOnly := WithToolFilter(context.Background(), func(tool string) bool {
		for _, r := range registry {
			if r.name == tool {
				return r.hint.readOnly
			}
		}
		return false
	})
	srv.SetRoleReader(fixedRole("admin"))
	text, _ = listTools(t, srv, readOnly, `{}`)
	for _, write := range []string{"add_knowledge", "next_task", "delete_knowledge", "create_user"} {
		if strings.Contains(text, "- "+write+":") {
			t.Errorf("a read-only token sees %s", write)
		}
	}
	if !strings.Contains(text, "more tool(s) exist that this token may not use") {
		t.Errorf("hidden tools are not counted:\n%s", text)
	}
}

func TestListToolsOneCategory(t *testing.T) {
	srv := newTestServer(&stubSearcher{})
	srv.SetRoleReader(fixedRole("user2"))
	text, structured := listTools(t, srv, context.Background(), `{"category":"task lists"}`)
	cats := structured["categories"].([]any)
	if len(cats) != 1 || cats[0].(map[string]any)["name"] != "Task lists" {
		t.Fatalf("want only Task lists, got %v", cats)
	}
	if !strings.Contains(text, "- next_task: ") {
		t.Errorf("task list tools missing:\n%s", text)
	}
	if text, _ := listTools(t, srv, context.Background(), `{"category":"nonsense"}`); !strings.HasPrefix(text, "ERROR") {
		t.Errorf("an unknown category must be an error, got %s", text)
	}
}

func TestSummarySkipsAllCapitalsLead(t *testing.T) {
	for in, want := range map[string]string{
		"ADMIN ONLY. Creates an account. More text.":               "Creates an account.",
		"Lists the books. Use it first.":                           "Lists the books.",
		"One sentence without a stop":                              "One sentence without a stop",
		"Attaches a file (e.g. a scan. Or a PDF) here. Then more.": "Attaches a file (e.g. a scan. Or a PDF) here.",
		"Creates a list, e.g. tickets. Rest.":                      "Creates a list, e.g. tickets.",
	} {
		if got := summary(in); got != want {
			t.Errorf("summary(%q) = %q, want %q", in, got, want)
		}
	}
}
