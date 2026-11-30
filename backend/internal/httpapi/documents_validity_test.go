package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// The checks that need no document run before the service touches the
// database, so a service without one is enough to test them.
func TestDocumentValidityHandlerRejectsBadInput(t *testing.T) {
	svc := ingest.New(nil, nil, nil, nil, nil, slog.Default(), 1000, 100, 800)
	h := documentValidityHandler(svc, slog.Default())

	cases := []struct {
		name, body, code string
		status           int
	}{
		{"not json", `{`, "invalid_json", http.StatusBadRequest},
		{"unknown field", `{"valid":false,"approved":true}`, "invalid_json", http.StatusBadRequest},
		{"date without zone", `{"valid_until":"2027-03-31"}`, "validity_date_invalid", http.StatusBadRequest},
		{"date that is a number", `{"valid_until":42}`, "validity_date_invalid", http.StatusBadRequest},
		{"nothing to change", `{}`, "validity_change_empty", http.StatusBadRequest},
		{"only a reason", `{"reason":"x"}`, "validity_change_empty", http.StatusBadRequest},
		{"reason too long", `{"valid":false,"reason":"` + strings.Repeat("x", 501) + `"}`, "validity_reason_too_long", http.StatusBadRequest},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPut, "/api/v1/documents/d/validity", strings.NewReader(c.body))
		r.SetPathValue("id", "d")
		r = r.WithContext(context.WithValue(r.Context(), principalKey, &auth.Principal{UserID: "u", ClaimsJSON: `{"sub":"u"}`}))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.status || !strings.Contains(w.Body.String(), `"`+c.code+`"`) {
			t.Errorf("%s: got %d %s, want %d %s", c.name, w.Code, w.Body.String(), c.status, c.code)
		}
	}
}

func TestDocumentValidityHandlerNeedsAPrincipal(t *testing.T) {
	svc := ingest.New(nil, nil, nil, nil, nil, slog.Default(), 1000, 100, 800)
	r := httptest.NewRequest(http.MethodPut, "/api/v1/documents/d/validity", strings.NewReader(`{"valid":false}`))
	w := httptest.NewRecorder()
	documentValidityHandler(svc, slog.Default()).ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d", w.Code)
	}
}
