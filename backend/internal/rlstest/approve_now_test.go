package rlstest

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// approvalSwitch sets the global approval switch for one test and restores it.
func approvalSwitch(t *testing.T, on bool) {
	t.Helper()
	var before bool
	if err := adminDB.Pool().QueryRow(ctx(), `select approval_required from public.app_settings where id`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	set := func(v bool) {
		if _, err := adminDB.Pool().Exec(ctx(), `update public.app_settings set approval_required = $1 where id`, v); err != nil {
			t.Fatal(err)
		}
	}
	set(on)
	t.Cleanup(func() { set(before) })
}

// create files a JSON document as userID under dept and returns the HTTP code
// and the decoded response.
func createDoc(t *testing.T, call func(userID, method, path, body string) *httptest.ResponseRecorder, userID, dept, extra string) (int, struct{ DocumentID, Status string }) {
	t.Helper()
	body := `{"title":"Freigabe-Test","text":"Ein Satz.","departments":["` + dept + `"]` + extra + `}`
	rec := call(userID, http.MethodPost, "/api/v1/documents", body)
	var out struct{ DocumentID, Status string }
	_ = json.Unmarshal(rec.Body.Bytes(), &struct {
		DocumentID *string `json:"document_id"`
		Status     *string `json:"status"`
	}{&out.DocumentID, &out.Status})
	return rec.Code, out
}

// admin and supervisor choose whether their document is approved at once
// (the default, whatever the switch says) or waits; user1/user2 follow the
// switch and may not ask for approve_now=true; the database refuses a creator
// who writes the approval columns directly.
func TestApproveNow_Choice(t *testing.T) {
	requireDB(t)
	approvalSwitch(t, true)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	supervisor := newUser(t, "supervisor")
	person := newUser(t, "user1")
	dept := newDepartment(t, "approve-now", "approved", admin)
	group := newGroup(t, "approve-now-group")
	addMember(t, person, group)
	attachGroup(t, dept, group)

	for _, who := range []string{admin, supervisor} {
		if code, out := createDoc(t, call, who, dept, ``); code != http.StatusCreated || out.Status != "approved" {
			t.Errorf("staff default: %d %q, want 201 approved", code, out.Status)
		}
		if code, out := createDoc(t, call, who, dept, `,"approve_now":false`); code != http.StatusCreated || out.Status != "pending" {
			t.Errorf("staff approve_now=false: %d %q, want 201 pending", code, out.Status)
		}
		if code, out := createDoc(t, call, who, dept, `,"approve_now":true`); code != http.StatusCreated || out.Status != "approved" {
			t.Errorf("staff approve_now=true: %d %q, want 201 approved", code, out.Status)
		}
	}

	if code, out := createDoc(t, call, person, dept, ``); code != http.StatusCreated || out.Status != "pending" {
		t.Errorf("user with the switch on: %d %q, want 201 pending", code, out.Status)
	}
	if code, _ := createDoc(t, call, person, dept, `,"approve_now":true`); code != http.StatusForbidden {
		t.Errorf("user asking approve_now=true = %d, want 403", code)
	}
	if code, out := createDoc(t, call, person, dept, `,"approve_now":false`); code != http.StatusCreated || out.Status != "pending" {
		t.Errorf("user asking for review: %d %q, want 201 pending", code, out.Status)
	}

	approvalSwitch(t, false)
	if code, out := createDoc(t, call, person, dept, ``); code != http.StatusCreated || out.Status != "approved" {
		t.Errorf("user with the switch off: %d %q, want 201 approved", code, out.Status)
	}
	if code, out := createDoc(t, call, admin, dept, `,"approve_now":false`); code != http.StatusCreated || out.Status != "pending" {
		t.Errorf("staff deliberate draft with the switch off: %d %q, want 201 pending", code, out.Status)
	}

	// The create event says how the document started.
	rows := auditRows(t, "document", "")
	found := false
	for _, r := range rows {
		found = found || (strings.HasPrefix(r, "create ") && strings.Contains(r, `"approved_immediately": true`))
	}
	if !found {
		t.Errorf("no create event with approved_immediately: %v", rows)
	}
}

func TestApprovalGuard_CreatorCannotWriteApprovalColumns(t *testing.T) {
	requireDB(t)
	approvalSwitch(t, true)
	creator := newUser(t, "user2")
	admin := newUser(t, "admin")
	dept := reservedDeptID(t, "public")
	doc := newDocument(t, "Guard", creator, false, dept)

	try := func(userID, sql string) error {
		return testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(), sql, doc)
			return err
		})
	}
	for _, sql := range []string{
		`update public.documents set approved_at = now(), approved_by_name = 'me' where id = $1::uuid`,
		`update public.documents set rejected_at = now(), rejected_by_name = 'me', rejected_reason = 'x' where id = $1::uuid`,
	} {
		if err := try(creator, sql); !isPermissionDenied(err) {
			t.Errorf("creator %q: err = %v, want permission denied", sql, err)
		}
	}
	// An ordinary edit by the creator still works, and admin/supervisor approve.
	if err := try(creator, `update public.documents set title = 'Guard 2' where id = $1::uuid`); err != nil {
		t.Errorf("creator edit: %v", err)
	}
	if err := try(admin, `update public.documents set approved_at = now(), approved_by_name = 'admin' where id = $1::uuid`); err != nil {
		t.Errorf("admin approval: %v", err)
	}
}

func isPermissionDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
}
