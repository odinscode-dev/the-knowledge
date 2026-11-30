package rlstest

import (
	"encoding/json"
	"net/http"
	neturl "net/url"
	"strings"
	"testing"
)

// auditRows returns "action detail-json" per event of a target, oldest first.
func auditRows(t *testing.T, targetType, targetID string) []string {
	t.Helper()
	rows, err := adminDB.Pool().Query(ctx(), `
		select action || ' ' || detail::text from audit.event
		where target_type = $1 and ($2 = '' or target_id = $2::uuid) order by occurred_at, id`, targetType, targetID)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// changes to accounts, roles, settings and tokens leave an audit trail,
// without ever recording a password or a token value.
func TestAudit_AccountsSettingsTokens(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	person := newUser(t, "user2")
	group := newGroup(t, "audit-account-group")

	// Role change through the user form.
	body := `{"display_name":"Erika","first_name":"Erika","last_name":"M","role":"user1","group_ids":["` + group + `"]}`
	if rec := call(admin, http.MethodPatch, "/api/v1/users/"+person, body); rec.Code != http.StatusOK {
		t.Fatalf("update user = %d %s", rec.Code, rec.Body)
	}
	// Same role again: a plain update.
	if rec := call(admin, http.MethodPatch, "/api/v1/users/"+person, strings.Replace(body, `"Erika","first`, `"Erika M","first`, 1)); rec.Code != http.StatusOK {
		t.Fatalf("second update = %d %s", rec.Code, rec.Body)
	}
	rows := auditRows(t, "user", person)
	if len(rows) != 2 || !strings.HasPrefix(rows[0], "role_change ") || !strings.HasPrefix(rows[1], "update ") {
		t.Fatalf("user audit = %v", rows)
	}
	if !strings.Contains(rows[0], `"from_role": "user2"`) || !strings.Contains(rows[0], `"to_role": "user1"`) {
		t.Errorf("role change detail = %s", rows[0])
	}

	// Settings: only real changes are recorded.
	if rec := call(admin, http.MethodPatch, "/api/v1/settings", `{"company_name":"Acme Audit"}`); rec.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", rec.Code, rec.Body)
	}
	if rec := call(admin, http.MethodPatch, "/api/v1/settings", `{"company_name":"Acme Audit"}`); rec.Code != http.StatusOK {
		t.Fatalf("settings again = %d", rec.Code)
	}
	if rows := auditRows(t, "settings", ""); len(rows) == 0 || !strings.Contains(rows[len(rows)-1], "Acme Audit") {
		t.Errorf("settings audit = %v", rows)
	} else {
		n := len(rows)
		call(admin, http.MethodPatch, "/api/v1/settings", `{"company_name":"Acme Audit"}`)
		if got := len(auditRows(t, "settings", "")); got != n {
			t.Errorf("an unchanged settings update was logged (%d → %d)", n, got)
		}
	}

	// Tokens: create, revoke, delete — the value never appears.
	rec := call(admin, http.MethodPost, "/api/v1/tokens", `{"label":"agent-1"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("token create = %d %s", rec.Code, rec.Body)
	}
	var created struct{ ID, Token string }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" || created.Token == "" {
		t.Fatalf("token response: %v %s", err, rec.Body)
	}
	if rec := call(admin, http.MethodPost, "/api/v1/tokens/"+created.ID+"/revoke", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := call(admin, http.MethodDelete, "/api/v1/tokens/"+created.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	rows = auditRows(t, "token", created.ID)
	if len(rows) != 3 || !strings.HasPrefix(rows[0], "create ") || !strings.HasPrefix(rows[1], "revoke ") || !strings.HasPrefix(rows[2], "delete ") {
		t.Fatalf("token audit = %v", rows)
	}
	for _, r := range rows {
		if strings.Contains(r, created.Token) || !strings.Contains(r, "agent-1") {
			t.Errorf("token audit row leaks the value or lacks the label: %s", r)
		}
	}
}

// account and settings management over MCP: admin only, audited, and
// nobody changes their own role.
func TestAccountTools_OverMCP(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	supervisor := newUser(t, "supervisor")
	person := newUser(t, "user2")
	group := newGroup(t, "mcp-account-group")
	addMember(t, person, group)

	var login string
	if err := adminDB.Pool().QueryRow(ctx(), `select 'mcp-'||substr($1,1,8)`, person).Scan(&login); err != nil {
		t.Fatal(err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.profiles set email = $2 where user_id = $1::uuid`, person, login+"@knowledge.local"); err != nil {
		t.Fatal(err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.profiles set email = $2 where user_id = $1::uuid`, admin, "adm-"+login+"@knowledge.local"); err != nil {
		t.Fatal(err)
	}

	tool := func(userID, name, args string) (bool, string) {
		rec := call(userID, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		return out.Result.IsError, out.Result.Content[0].Text
	}

	if isErr, text := tool(supervisor, "update_user", `{"user":"`+login+`","role":"user1"}`); !isErr || !strings.Contains(text, "administrator") {
		t.Errorf("a supervisor must be refused: %v %s", isErr, text)
	}
	if isErr, text := tool(admin, "update_user", `{"user":"`+login+`","role":"user1"}`); isErr {
		t.Fatalf("admin update_user: %s", text)
	}
	if rows := auditRows(t, "user", person); len(rows) == 0 || !strings.HasPrefix(rows[len(rows)-1], "role_change ") {
		t.Errorf("update_user must leave a role_change event: %v", rows)
	}
	if isErr, text := tool(admin, "update_user", `{"user":"adm-`+login+`","role":"user2"}`); !isErr || !strings.Contains(text, "own role") {
		t.Errorf("nobody changes their own role: %v %s", isErr, text)
	}
	if isErr, text := tool(admin, "delete_user", `{"user":"`+login+`"}`); !isErr || !strings.Contains(text, "confirm") {
		t.Errorf("delete without confirm: %v %s", isErr, text)
	}
	if isErr, text := tool(admin, "update_settings", `{"company_name":"MCP GmbH"}`); isErr || !strings.Contains(text, "MCP GmbH") {
		t.Errorf("update_settings: %v %s", isErr, text)
	}
	if isErr, _ := tool(supervisor, "update_settings", `{"company_name":"Nope"}`); !isErr {
		t.Error("a supervisor must not change settings")
	}
}

// the audit log is searched by free text over who, what, the target's
// name and the details; every word must occur, case does not matter, and % or _
// are just characters.
func TestAuditSearch_FindsByContent(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	_ = call
	marker := "Zebrastreifen" + randSuffix()
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into audit.event (actor_name, actor_role, target_type, target_id, action, detail, channel)
		values ('Anna Weber', 'admin', 'document', gen_random_uuid(), 'reject', jsonb_build_object('title', $1::text, 'reason', 'Quelle 100% fehlt'), 'web'),
		       ('Bert Kunz', 'user1', 'document', gen_random_uuid(), 'create', jsonb_build_object('title', $1::text), 'api')`, marker); err != nil {
		t.Fatal(err)
	}
	find := func(q string) int {
		rec := call(admin, http.MethodGet, "/api/v1/admin/audit?limit=100&q="+urlQueryEscape(q), "")
		if rec.Code != http.StatusOK {
			t.Fatalf("q=%q: %d %s", q, rec.Code, rec.Body)
		}
		var out struct{ Events []json.RawMessage }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return len(out.Events)
	}
	if n := find(marker); n != 2 {
		t.Errorf("by title: %d events, want 2", n)
	}
	if n := find(strings.ToLower(marker) + " ABGELEHNT"); n != 0 {
		t.Errorf("a word that occurs nowhere must narrow to 0, got %d", n)
	}
	if n := find(strings.ToUpper(marker) + " reject"); n != 1 {
		t.Errorf("title + action, any case: %d events, want 1", n)
	}
	if n := find(marker + " kunz"); n != 1 {
		t.Errorf("title + person: %d events, want 1", n)
	}
	if n := find(marker + " 100%"); n != 1 {
		t.Errorf("a percent sign in the search is a character: %d events, want 1", n)
	}
	if n := find(marker + " %"); n != 1 {
		t.Errorf("a lone percent sign must not match everything, only events that contain one: %d, want 1", n)
	}
	if n := find("   "); n == 0 {
		t.Error("a blank search must not filter")
	}
}

func urlQueryEscape(s string) string { return neturl.QueryEscape(s) }
