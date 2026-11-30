package rlstest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// the read-only operator views (audit log, statistics, security alerts,
// system overview, backup status) are open to admin and supervisor; the two
// user roles get 403. What changes accounts, settings or backups stays admin-only.
func TestOperatorReads_AdminAndSupervisor(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	reads := []string{
		"/api/v1/admin/audit",
		"/api/v1/admin/audit-stats",
		"/api/v1/admin/search-stats",
		"/api/v1/security-alerts",
		"/api/v1/admin/system",
		"/api/v1/admin/backups",
		"/api/v1/admin/curator",
		"/api/v1/admin/curator/gaps",
	}
	for role, want := range map[string]int{"admin": http.StatusOK, "supervisor": http.StatusOK, "user1": http.StatusForbidden, "user2": http.StatusForbidden} {
		id := newUser(t, role)
		for _, path := range reads {
			if got := call(id, http.MethodGet, path, "").Code; got != want {
				t.Errorf("%s GET %s = %d, want %d", role, path, got, want)
			}
		}
	}
}

func TestAdminOnly_StaysAdminOnly(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	sup := newUser(t, "supervisor")
	for _, c := range [][3]string{
		{http.MethodGet, "/api/v1/admin/backup-target", ""},
		{http.MethodPost, "/api/v1/users", `{"login":"x-probe","role":"user2","password":"a-long-enough-password-1","group_ids":["00000000-0000-0000-0000-000000000001"]}`},
		{http.MethodPatch, "/api/v1/settings", `{"approval_required":false}`},
	} {
		if got := call(sup, c[0], c[1], c[2]).Code; got != http.StatusForbidden {
			t.Errorf("supervisor %s %s = %d, want 403", c[0], c[1], got)
		}
	}
}

// the operator views over MCP obey the same gate as the REST endpoints.
func TestOperatorTools_OverMCP(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	tool := func(userID, name string) (bool, string) {
		rec := call(userID, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":{}}}`)
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
			t.Fatalf("%s as %s: %d %s", name, userID, rec.Code, rec.Body)
		}
		return out.Result.IsError, out.Result.Content[0].Text
	}
	staff, plain := newUser(t, "supervisor"), newUser(t, "user2")
	for _, name := range []string{"system_overview", "security_alerts", "backup_status", "curator_findings", "curator_gaps"} {
		if isErr, text := tool(staff, name); isErr {
			t.Errorf("supervisor %s: %s", name, text)
		}
		if isErr, text := tool(plain, name); !isErr || !strings.Contains(text, "administrator or supervisor") {
			t.Errorf("user2 %s must be refused, got error=%v %s", name, isErr, text)
		}
	}
	if isErr, text := tool(plain, "read_settings"); isErr || !strings.Contains(text, "approval_required") {
		t.Errorf("settings are readable by everyone: %v %s", isErr, text)
	}
}
