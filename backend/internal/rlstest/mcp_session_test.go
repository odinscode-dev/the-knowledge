package rlstest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The session id handed out at initialize carries a fingerprint of the tools; after an
// update that changes them, a request of the old session gets 404 so the client
// initializes again and fetches the new list.
func TestMCPSession_OutdatedSessionGets404(t *testing.T) {
	requireDB(t)
	handler, signer, _ := apiHandler(t)
	user := newUser(t, "user2")
	post := func(body, session string) *httptest.ResponseRecorder {
		t.Helper()
		token, _, err := signer.MintWithClaims(user, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	const list = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`

	rec := post(initialize, "")
	session := rec.Header().Get("Mcp-Session-Id")
	if rec.Code != http.StatusOK || session == "" {
		t.Fatalf("initialize: %d, session %q", rec.Code, session)
	}
	if rec := post(list, session); rec.Code != http.StatusOK {
		t.Fatalf("the current session must work: %d %s", rec.Code, rec.Body)
	}
	if rec := post(list, ""); rec.Code != http.StatusOK {
		t.Fatalf("a request without a session must work: %d", rec.Code)
	}

	old := "0000000000000000-" + strings.Repeat("a", 32)
	rec = post(list, old)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "initialize again") {
		t.Fatalf("an outdated session must get 404 with the reason: %d %s", rec.Code, rec.Body)
	}
	rec = post(initialize, old)
	if rec.Code != http.StatusOK || rec.Header().Get("Mcp-Session-Id") == "" || rec.Header().Get("Mcp-Session-Id") == old {
		t.Fatalf("initialize with an old session starts a new one: %d %q", rec.Code, rec.Header().Get("Mcp-Session-Id"))
	}
}
