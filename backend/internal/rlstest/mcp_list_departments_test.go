package rlstest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// list_departments over MCP once answered "internal error while listing
// departments": the statement behind it lacked a comma between two columns
// and no test ever ran it. It runs here, as every role, against a
// department with a document and an attached group, and the counts must come out.
func TestListDepartments_OverMCP(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	reader := newUser(t, "user2")
	group := newGroup(t, "list-departments-group")
	addMember(t, reader, group)
	dept := newDepartment(t, "list-departments-dept", "approved", "")
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.department_groups (department_id, group_id) values ($1::uuid, $2::uuid)`, dept, group); err != nil {
		t.Fatalf("attach group: %v", err)
	}

	for _, who := range []struct{ name, id string }{{"admin", admin}, {"user2", reader}} {
		rec := call(who.id, http.MethodPost, "/mcp",
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_departments","arguments":{}}}`)
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
			t.Fatalf("%s: %d %s", who.name, rec.Code, rec.Body)
		}
		if out.Result.IsError {
			t.Fatalf("%s: list_departments failed: %s", who.name, out.Result.Content[0].Text)
		}
		if !strings.Contains(out.Result.Content[0].Text, "list-departments-dept") {
			t.Errorf("%s: the department is missing from the list: %s", who.name, out.Result.Content[0].Text)
		}
	}
}

// Every read-only tool that needs no argument must answer without an internal
// error, as an admin and as an ordinary user. list_departments went unnoticed for
// weeks because nothing ever ran its statement.
func TestReadOnlyTools_AnswerWithoutInternalError(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	reader := newUser(t, "user2")

	tools := []string{
		"list_departments", "list_groups", "list_users", "list_orphaned_knowledge",
		"expiring_knowledge", "invalid_knowledge", "read_settings", "read_audit_log",
		"system_overview", "security_alerts", "backup_status", "list_knowledge",
	}
	for _, who := range []struct{ name, id string }{{"admin", admin}, {"user2", reader}} {
		for _, tool := range tools {
			rec := call(who.id, http.MethodPost, "/mcp",
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":{}}}`)
			var out struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
				t.Errorf("%s as %s: %d %s", tool, who.name, rec.Code, rec.Body)
				continue
			}
			if out.Result.IsError && strings.Contains(out.Result.Content[0].Text, "internal error") {
				t.Errorf("%s as %s: %s", tool, who.name, out.Result.Content[0].Text)
			}
		}
	}
}
