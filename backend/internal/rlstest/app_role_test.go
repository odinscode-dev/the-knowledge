package rlstest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/migrate"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// The whole suite runs as ks_app (main_test.go); these tests pin down the role
// itself: what it is, what it must not be able to do even from a
// compromised statement, and that the real HTTP surface works under it.

func TestAppRole_IsRestricted(t *testing.T) {
	requireDB(t)
	var (
		user                                          string
		super, bypass, createRole, createDB, inherits bool
	)
	if err := testDB.Pool().QueryRow(ctx(), `
		select current_user, r.rolsuper, r.rolbypassrls, r.rolcreaterole, r.rolcreatedb, r.rolinherit
		from pg_roles r where r.rolname = current_user`,
	).Scan(&user, &super, &bypass, &createRole, &createDB, &inherits); err != nil {
		t.Fatalf("read role: %v", err)
	}
	if user != migrate.AppRole {
		t.Fatalf("suite connects as %q, want %q", user, migrate.AppRole)
	}
	if super || createRole || createDB || inherits {
		t.Errorf("ks_app must be a plain login: super=%v createrole=%v createdb=%v inherit=%v", super, createRole, createDB, inherits)
	}
	if !bypass {
		t.Error("ks_app needs BYPASSRLS for the statements that run outside a user's context")
	}
}

// Everything below is something the role must be refused, each as a privilege
// error (SQLSTATE 42501, not merely "no such column"), including from inside a user's RLS
// transaction where a bug could have injected SQL.
func TestAppRole_CannotReachBeyondItsGrants(t *testing.T) {
	requireDB(t)
	uid := newUser(t, "admin")

	denied := []struct{ name, sql string }{
		{"DDL", `create table public.ks_app_probe (id int)`},
		{"alter a policy owner's table", `alter table public.documents disable row level security`},
		{"create a role", `create role ks_probe_role`},
		{"password hashes", `select id from auth.users`},
		{"document text", `select text from public.documents`},
		{"chunk text", `select content from public.document_chunks`},
		{"files table of storage", `select 1 from storage.objects`},
		{"become the table owner", `set role postgres`},
		{"become service_role", `set role service_role`},
		{"write the audit log directly", `insert into audit.event (action) values ('x')`},
		{"rewrite the migration history", `delete from public.schema_migrations`},
	}
	for _, c := range denied {
		t.Run("pool: "+c.name, func(t *testing.T) {
			if _, err := testDB.Pool().Exec(ctx(), c.sql); !isDenied(err) {
				t.Errorf("want insufficient_privilege (42501), got %v", err)
			}
		})
		t.Run("in a user transaction: "+c.name, func(t *testing.T) {
			// RESET ROLE first: what an injected statement would try to shed.
			err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx(), `reset role`); err != nil {
					return err
				}
				_, err := tx.Exec(ctx(), c.sql)
				return err
			})
			if !isDenied(err) {
				t.Errorf("want insufficient_privilege (42501) after RESET ROLE, got %v", err)
			}
		})
	}
}

func TestAppRole_ResetRoleDoesNotEscalate(t *testing.T) {
	requireDB(t)
	uid := newUser(t, "user2")
	var who string
	if err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx(), `reset role`); err != nil {
			return err
		}
		return tx.QueryRow(ctx(), `select current_user`).Scan(&who)
	}); err != nil {
		t.Fatalf("reset role: %v", err)
	}
	if who != migrate.AppRole {
		t.Errorf("after RESET ROLE the session is %q, want %q", who, migrate.AppRole)
	}
}

func TestSetAppRolePassword(t *testing.T) {
	requireDB(t)
	base := adminConnString(t)

	// The suite itself logged in with appPassword, so a correct password works;
	// a wrong one and a rotated one must behave.
	if err := connectAs(t, base, appPassword); err != nil {
		t.Fatalf("correct password: %v", err)
	}
	if err := connectAs(t, base, appPassword+"x"); err == nil {
		t.Error("a wrong password must be refused")
	}

	rotated := "rotated-password-0123456789abcdef"
	if err := migrate.SetAppRolePassword(ctx(), adminDB.Pool(), rotated); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	t.Cleanup(func() {
		_ = migrate.SetAppRolePassword(context.Background(), adminDB.Pool(), appPassword)
	})
	if err := connectAs(t, base, rotated); err != nil {
		t.Errorf("new password: %v", err)
	}
	if err := connectAs(t, base, appPassword); err == nil {
		t.Error("the old password must stop working after a rotation")
	}

	for _, weak := range []string{"", "short", "has space in the password 123456", "quote'in-the-password-0123456789", "slash/in-the-password-0123456789", "percent%in-the-password-0123456789"} {
		if err := migrate.SetAppRolePassword(ctx(), adminDB.Pool(), weak); err == nil {
			t.Errorf("password %q must be rejected", weak)
		}
	}
}

func TestPending(t *testing.T) {
	requireDB(t)
	pending, err := migrate.Pending(ctx(), testDB.Pool())
	if err != nil || len(pending) != 0 {
		t.Fatalf("after migrate, pending = %v, err = %v", pending, err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `delete from public.schema_migrations where version = '0034_app_role.sql'`); err != nil {
		t.Fatalf("forget a migration: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminDB.Pool().Exec(context.Background(), `insert into public.schema_migrations (version) values ('0034_app_role.sql') on conflict do nothing`)
	})
	pending, err = migrate.Pending(ctx(), testDB.Pool())
	if err != nil || len(pending) != 1 || pending[0] != "0034_app_role.sql" {
		t.Errorf("pending = %v, err = %v, want [0034_app_role.sql]", pending, err)
	}
}

// The search shadow query and the security event it writes run on the
// privileged pool; without their grants a probe for hidden documents would go
// unrecorded (the detector only logs its own failure).
func TestAppRole_SearchShadowQueryRecordsHiddenHits(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	reader := newUser(t, "user2")
	hidden := newDepartment(t, "geschlossen", "approved", admin)
	doc := newDocument(t, "Geheim", admin, true, hidden)
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_chunks (document_id, chunk_index, content) values ($1::uuid, 0, 'zebrafinkenprojekt vertraulich')`, doc,
	); err != nil {
		t.Fatalf("seed chunk: %v", err)
	}

	svc := search.New(testDB, stubEmbeddingServer(t), slog.Default(), 4, 50)
	results, _, err := svc.Search(ctx(), claims(reader), "search", "zebrafinkenprojekt", 10, nil, nil, docfilter.Filter{})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("reader must not see the hidden document, got %d results", len(results))
	}
	// The detector runs in the background.
	svc.Wait()
	var events int
	if err := adminDB.Pool().QueryRow(ctx(),
		`select count(*) from audit.security_event where supabase_user_id = $1::uuid`, reader).Scan(&events); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if events != 1 {
		t.Errorf("security events for the probing user = %d, want 1", events)
	}
}

// The real HTTP handlers, on the restricted role: every route whose statements
// run on the privileged pool, so a missing grant surfaces as a 500 here.
func TestAppRole_HTTPSurface(t *testing.T) {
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
	sessionToken, _, err := signer.MintWithClaims(admin, nil)
	if err != nil {
		t.Fatalf("mint session: %v", err)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: sessionToken})
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for _, path := range []string{
		"/api/v1/me", "/api/v1/tokens", "/api/v1/search-history", "/api/v1/security-alerts",
		"/api/v1/admin/system", "/api/v1/admin/audit", "/api/v1/admin/audit-stats", "/api/v1/admin/search-stats",
		"/api/v1/admin/backups", "/api/v1/admin/backup-target", "/api/v1/settings", "/api/v1/groups",
		"/api/v1/departments", "/api/v1/users",
	} {
		if rec := do("GET", path, ""); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, body %s", path, rec.Code, rec.Body.String())
		}
	}

	// Token life cycle: insert, scope change, revoke, delete (auth_admin.mcp_tokens).
	rec := do("POST", "/api/v1/tokens", `{"label":"app role test"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token = %d, body %s", rec.Code, rec.Body.String())
	}
	id := jsonField(t, rec.Body.String(), "id")
	if rec := do("PATCH", "/api/v1/tokens/"+neturl.PathEscape(id), `{"scopes":["read"]}`); rec.Code != http.StatusOK {
		t.Errorf("change scopes = %d, body %s", rec.Code, rec.Body.String())
	}
	if rec := do("POST", "/api/v1/tokens/"+neturl.PathEscape(id)+"/revoke", ""); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Errorf("revoke = %d, body %s", rec.Code, rec.Body.String())
	}
	if rec := do("DELETE", "/api/v1/tokens/"+neturl.PathEscape(id), ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete token = %d, body %s", rec.Code, rec.Body.String())
	}

	// A session for an account without a profile is refused.
	var stranger string
	if err := adminDB.Pool().QueryRow(ctx(),
		`insert into auth.users (id, email) values (gen_random_uuid(), $1) returning id::text`,
		"stranger-"+randSuffix()+"@test.local").Scan(&stranger); err != nil {
		t.Fatalf("create stranger: %v", err)
	}
	strangerToken, _, _ := signer.MintWithClaims(stranger, nil)
	req := httptest.NewRequest("GET", "/api/v1/me", nil)
	req.AddCookie(&http.Cookie{Name: "ks_session", Value: strangerToken})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("session without profile = %d, want 401", rec.Code)
	}
}

// adminConnString returns the container's connection string with the login
// swapped out, for connectAs.
func adminConnString(t *testing.T) string {
	t.Helper()
	cfg := adminDB.Pool().Config().ConnConfig
	u := neturl.URL{Scheme: "postgres", Host: cfg.Host + ":" + itoa(cfg.Port), Path: "/" + cfg.Database, RawQuery: "sslmode=disable"}
	return u.String()
}

// connectAs opens and pings a connection to base as ks_app with the password.
func connectAs(t *testing.T, base, password string) error {
	t.Helper()
	u, err := neturl.Parse(base)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	u.User = neturl.UserPassword(migrate.AppRole, password)
	c, cancel := context.WithTimeout(ctx(), 10*time.Second)
	defer cancel()
	d, err := db.Open(c, u.String())
	if err != nil {
		return err
	}
	d.Close()
	return nil
}

func itoa(n uint16) string { return strconv.Itoa(int(n)) }

// jsonField reads one top-level string field of a JSON object.
func jsonField(t *testing.T, body, field string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	s, _ := m[field].(string)
	if s == "" {
		t.Fatalf("no %q in %s", field, body)
	}
	return s
}

// isDenied reports whether err is PostgreSQL's insufficient_privilege (42501),
// which is what a missing grant or a role switch it may not make answers.
func isDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
}
