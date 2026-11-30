package rlstest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The installing agent checks the instance with a token from first-admin.sh and
// then deletes that token with itself (AGENT-INSTALL.md, step 4). Afterwards the
// token no longer authenticates.
func TestInstallerToken_DeletesItself(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	handler, _, _ := apiHandler(t)
	admin := newUser(t, "admin")

	rec := call(admin, http.MethodPost, "/api/v1/tokens", `{"label":"installing agent"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("token create = %d %s", rec.Code, rec.Body)
	}
	var created struct{ ID, Token string }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" || created.Token == "" {
		t.Fatalf("token response: %v %s", err, rec.Body)
	}

	bearer := func(method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+created.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := bearer(http.MethodGet, "/api/v1/me"); code != http.StatusOK {
		t.Fatalf("me with the token = %d", code)
	}
	if code := bearer(http.MethodDelete, "/api/v1/tokens/"+created.ID); code != http.StatusNoContent {
		t.Fatalf("delete with the token itself = %d", code)
	}
	if code := bearer(http.MethodGet, "/api/v1/me"); code != http.StatusUnauthorized {
		t.Fatalf("me after the delete = %d, want 401", code)
	}
}
