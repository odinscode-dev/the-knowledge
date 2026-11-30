package mcp

import (
	"context"
	"strings"
	"testing"
)

type stubAdmin struct {
	created  NewUser
	changed  UserChange
	deleted  string
	settings SettingsChange
	err      error
}

func (a *stubAdmin) CreateUser(_ context.Context, _ string, in NewUser) (UserInfo, error) {
	a.created = in
	return UserInfo{Login: in.Login, DisplayName: "Anna", Role: "user2", Groups: in.Groups}, a.err
}
func (a *stubAdmin) UpdateUser(_ context.Context, _, ref string, in UserChange) (UserInfo, error) {
	a.changed = in
	return UserInfo{Login: ref, DisplayName: "Anna", Role: "user1"}, a.err
}
func (a *stubAdmin) DeleteUser(_ context.Context, _, ref string) (UserInfo, error) {
	a.deleted = ref
	return UserInfo{Login: ref, DisplayName: "Anna"}, a.err
}
func (a *stubAdmin) UpdateSettings(_ context.Context, _ string, in SettingsChange) (any, error) {
	a.settings = in
	return map[string]any{"approval_required": false}, a.err
}

func TestAccountTools(t *testing.T) {
	adm := &stubAdmin{}
	srv := newTestServer(&stubSearcher{})
	srv.SetAdministrator(adm)
	call := func(name, args string) map[string]any {
		resp, _, err := srv.Handle(context.Background(), `{}`,
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`))
		if err != nil {
			t.Fatal(err)
		}
		return decode(t, resp).Result.(map[string]any)
	}

	r := call("create_user", `{"login":"anna","groups":["Redaktion"]}`)
	if r["isError"] != false || adm.created.Login != "anna" || !strings.Contains(resultText(t, r), "first password") {
		t.Errorf("create_user: %v", resultText(t, r))
	}
	// Groups depend on the role and are checked by the service, not here:
	// a login alone is a valid call for an admin.
	if r := call("create_user", `{"login":"boss","role":"admin"}`); r["isError"] != false || adm.created.Login != "boss" || len(adm.created.Groups) != 0 {
		t.Errorf("create_user without groups must reach the service: %v", resultText(t, r))
	}
	if call("create_user", `{"groups":["x"]}`)["isError"] != true {
		t.Error("create_user without a login must be refused")
	}

	if r := call("update_user", `{"user":"anna","role":"user1"}`); r["isError"] != false || adm.changed.Role == nil || *adm.changed.Role != "user1" || adm.changed.Groups != nil {
		t.Errorf("update_user must pass only what was given: %+v", adm.changed)
	}
	if call("update_user", `{"user":"anna"}`)["isError"] != true {
		t.Error("update_user without anything to change must be refused")
	}
	// An empty list is how an account is taken out of every group.
	if r := call("update_user", `{"user":"anna","groups":[]}`); r["isError"] != false || adm.changed.Groups == nil || len(*adm.changed.Groups) != 0 {
		t.Errorf("update_user with an empty group list must reach the service: %v", resultText(t, r))
	}

	if r := call("delete_user", `{"user":"anna"}`); r["isError"] != true || adm.deleted != "" {
		t.Error("delete_user without confirm must not delete")
	}
	if r := call("delete_user", `{"user":"anna","confirm":true}`); r["isError"] != false || adm.deleted != "anna" {
		t.Errorf("delete_user: %v", r)
	}

	if call("update_settings", `{}`)["isError"] != true {
		t.Error("update_settings without a field must be refused")
	}
	if r := call("update_settings", `{"approval_required":false}`); r["isError"] != false || adm.settings.ApprovalRequired == nil || *adm.settings.ApprovalRequired {
		t.Errorf("update_settings: %v", r)
	}

	adm.err = ErrAdministratorForbidden
	if r := call("delete_user", `{"user":"anna","confirm":true}`); r["isError"] != true || !strings.Contains(resultText(t, r), "only an administrator") {
		t.Errorf("a refusal must reach the model: %v", r)
	}
}
