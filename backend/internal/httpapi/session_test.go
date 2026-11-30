package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
)

func changePasswordRequest(t *testing.T, principal *auth.Principal, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/auth/change-password", strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), principalKey, principal))
	w := httptest.NewRecorder()
	// No database and no GoTrue client: both cases below must be decided before
	// either is touched.
	changePasswordHandler(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil).ServeHTTP(w, r)
	return w
}

func TestChangePassword_rejectsTokens(t *testing.T) {
	w := changePasswordRequest(t, &auth.Principal{UserID: "u", TokenID: "tok"},
		`{"current_password":"old","new_password":"new-password"}`)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "password_needs_session") {
		t.Fatalf("token caller: got %d %s, want 403 password_needs_session", w.Code, w.Body.String())
	}
}

func TestChangePassword_requiresTheCurrentPassword(t *testing.T) {
	w := changePasswordRequest(t, &auth.Principal{UserID: "u"}, `{"new_password":"new-password"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "current_password_required") {
		t.Fatalf("without current password: got %d %s, want 400 current_password_required", w.Code, w.Body.String())
	}
}

func TestWebOnly_admitsSessionsAndRefusesTokens(t *testing.T) {
	reached := false
	h := webOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	}))
	serve := func(p *auth.Principal) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/users/x/reset-password", nil)
		r = r.WithContext(context.WithValue(r.Context(), principalKey, p))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := serve(&auth.Principal{UserID: "u", TokenID: "tok"}); w.Code != http.StatusForbidden || reached ||
		!strings.Contains(w.Body.String(), "admin_needs_session") {
		t.Fatalf("token: got %d %s reached=%v, want 403 admin_needs_session without reaching the handler", w.Code, w.Body.String(), reached)
	}
	if w := serve(&auth.Principal{UserID: "u"}); w.Code != http.StatusNoContent || !reached {
		t.Fatalf("web session: got %d reached=%v, want the handler to run", w.Code, reached)
	}
}
