package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func callTool(t *testing.T, up *stubUpdater, name, arguments string) map[string]any {
	t.Helper()
	srv := newTestServerWithUpdater(up)
	resp, _, err := srv.Handle(context.Background(), `{"sub":"bob"}`,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+arguments+`}}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	return decode(t, resp).Result.(map[string]any)
}

func TestApprovalToolsListed(t *testing.T) {
	srv := newTestServerWithUpdater(&stubUpdater{})
	resp, _, err := srv.Handle(context.Background(), `{}`, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, tl := range decode(t, resp).Result.(map[string]any)["tools"].([]any) {
		listed[tl.(map[string]any)["name"].(string)] = true
	}
	for _, name := range []string{"approve_knowledge", "reject_knowledge"} {
		if !listed[name] {
			t.Errorf("%s is not listed", name)
		}
	}
}

func TestApproveKnowledge(t *testing.T) {
	up := &stubUpdater{}
	result := callTool(t, up, "approve_knowledge", `{"document_id":"doc-1"}`)
	if result["isError"] != false || len(up.approval.approved) != 1 || up.approval.approved[0] != "doc-1" {
		t.Fatalf("approve: %v %+v", result, up.approval)
	}
	if !strings.Contains(resultText(t, result), "approved") && !strings.Contains(resultText(t, result), "Approved") {
		t.Errorf("text = %s", resultText(t, result))
	}

	up = &stubUpdater{}
	up.approval.err = errors.New("only an admin or supervisor may approve or reject documents")
	result = callTool(t, up, "approve_knowledge", `{"document_id":"doc-1"}`)
	if result["isError"] != true || !strings.Contains(resultText(t, result), "only an admin or supervisor") {
		t.Errorf("a refusal must reach the model: %v", result)
	}
	if callTool(t, &stubUpdater{}, "approve_knowledge", `{}`)["isError"] != true {
		t.Error("document_id is required")
	}
}

func TestRejectKnowledge(t *testing.T) {
	up := &stubUpdater{}
	result := callTool(t, up, "reject_knowledge", `{"document_id":"doc-1","reason":"Quelle fehlt"}`)
	if result["isError"] != false || len(up.approval.rejected) != 1 || up.approval.rejected[0] != "doc-1: Quelle fehlt" {
		t.Fatalf("reject: %v %+v", result, up.approval)
	}
	sc := result["structuredContent"].(map[string]any)
	if sc["status"] != "rejected" || sc["rejected_reason"] != "Quelle fehlt" {
		t.Errorf("structured = %v", sc)
	}
	for _, args := range []string{`{"document_id":"doc-1"}`, `{"document_id":"doc-1","reason":"   "}`} {
		up := &stubUpdater{}
		if r := callTool(t, up, "reject_knowledge", args); r["isError"] != true || len(up.approval.rejected) != 0 {
			t.Errorf("%s: a reason is mandatory and must stop the call: %v", args, r)
		}
	}
}

func TestListUsersAndMembers(t *testing.T) {
	g := &stubGroups{
		users: []UserInfo{
			{Login: "anna", DisplayName: "Anna Weber", Role: "user1", Groups: []string{"Redaktion"}},
			{Login: "bert", DisplayName: "Bert Kunz", Role: "user2"},
		},
		members: []GroupMember{{Login: "anna", DisplayName: "Anna Weber", Role: "user1"}},
	}
	srv := newTestServerWithGroups(g)
	call := func(name, args string) map[string]any {
		resp, _, err := srv.Handle(context.Background(), `{}`,
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`))
		if err != nil {
			t.Fatal(err)
		}
		return decode(t, resp).Result.(map[string]any)
	}

	r := call("list_users", `{"query":"WEBER"}`)
	text := resultText(t, r)
	if r["isError"] != false || !strings.Contains(text, "login=anna") || strings.Contains(text, "bert") || !strings.Contains(text, "Redaktion") {
		t.Errorf("list_users query: %s", text)
	}
	if text := resultText(t, call("list_users", `{"role":"user2"}`)); !strings.Contains(text, "login=bert") || strings.Contains(text, "anna") {
		t.Errorf("list_users role: %s", text)
	}
	if strings.Contains(resultText(t, call("list_users", `{}`)), "@") {
		t.Error("list_users must not show e-mail addresses")
	}

	if r := call("list_group_members", `{}`); r["isError"] != true {
		t.Error("group is required")
	}
	r = call("list_group_members", `{"group":"Redaktion"}`)
	if g.membersOf != "Redaktion" || !strings.Contains(resultText(t, r), "login=anna") {
		t.Errorf("list_group_members: %s", resultText(t, r))
	}
}

func TestReadAuditLog_PassesTheSearch(t *testing.T) {
	au := &stubAudit{}
	srv := newTestServerWithAudit(au)
	resp, _, err := srv.Handle(context.Background(), `{}`,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_audit_log","arguments":{"query":"  Brandschutz abgelehnt ","target_type":"document"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if r := decode(t, resp).Result.(map[string]any); r["isError"] != false {
		t.Fatalf("read_audit_log: %v", resultText(t, r))
	}
	if au.gotFilter.Query != "Brandschutz abgelehnt" || au.gotFilter.TargetType != "document" {
		t.Errorf("filter = %+v", au.gotFilter)
	}
	list, _, _ := srv.Handle(context.Background(), `{}`, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	found := false
	for _, tl := range decode(t, list).Result.(map[string]any)["tools"].([]any) {
		m := tl.(map[string]any)
		if m["name"] == "read_audit_log" {
			props := m["inputSchema"].(map[string]any)["properties"].(map[string]any)
			_, found = props["query"]
		}
	}
	if !found {
		t.Error("read_audit_log must offer the query parameter")
	}
}
