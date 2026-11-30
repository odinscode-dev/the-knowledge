package rlstest

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// An id in a request body goes into a `$1::uuid` cast like a path wildcard. One that is no UUID is a
// caller's typo and answers 400; it used to end in a database error and a 500. A NUL
// character, which PostgreSQL text cannot hold, answers 400 as well.
func TestRequestBodies_BadInputIs400(t *testing.T) {
	requireDB(t)
	const secret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(secret, "test", time.Hour)
	authr := auth.NewAuthenticator(testDB, signer)
	cfg := config.Load()
	cfg.JWTSecret = secret
	cfg.JWTIssuer = "test"
	cfg.BackupDir = t.TempDir()
	stub := stubEmbeddingServer(t)
	ingestSvc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	searchSvc := search.New(testDB, stub, slog.Default(), 4, 50)
	handler := httpapi.New(cfg, slog.Default(), testDB, authr, ingestSvc, searchSvc, nil, nil, nil, qualityRecorder(t)).Handler

	admin := newUser(t, "admin")
	token, _, err := signer.MintWithClaims(admin, nil)
	if err != nil {
		t.Fatalf("mint session: %v", err)
	}
	group := newGroup(t, "body-ids")
	dept := newDepartment(t, "body-ids", "approved", "")
	doc := newDocument(t, "body-ids", admin, true, dept)

	for _, c := range []struct{ name, method, path, body string }{
		{"attach a group", "POST", "/api/v1/departments/" + dept + "/groups", `{"group_id":"x"}`},
		{"file a document", "POST", "/api/v1/documents/" + doc + "/departments", `{"department_id":"x"}`},
		{"add a member", "POST", "/api/v1/memberships", `{"user_id":"x","group_id":"` + group + `"}`},
		{"add a member to a group that is no id", "POST", "/api/v1/memberships", `{"user_id":"` + admin + `","group_id":"x"}`},
		{"create an account in a group that is no id", "POST", "/api/v1/users", `{"login":"x-bad-id","password":"a-long-enough-password-1","role":"user2","group_ids":["x"]}`},
		{"change the groups of an account to one that is no id", "PATCH", "/api/v1/users/" + admin, `{"group_ids":["x"]}`},
		{"search with a NUL", "POST", "/api/v1/search", `{"query":"a\u0000b"}`},
		{"list with a NUL", "GET", "/api/v1/documents?title=%00", ``},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
			if c.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			var e struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &e)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("got %d (%s), want 400", rec.Code, rec.Body.String())
			}
			if e.Code == "internal_error" || e.Code == "" {
				t.Errorf("code %q is no specific refusal", e.Code)
			}
		})
	}
}
