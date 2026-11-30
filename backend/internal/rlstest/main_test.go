// Package rlstest is an integration test suite for the Row-Level-Security and
// role rules. Until now every RLS change was verified
// by hand in a psql rollback transaction and the proof lived only in a ticket
// comment — a policy could silently regress and nothing would catch it. These
// tests run the REAL migrations against a REAL Postgres (a throwaway container)
// and exercise the policies through the SAME entry point the app uses,
// db.WithUser, so what they assert is exactly what a signed-in user would get.
//
// The container is a plain pgvector image, not the full Supabase stack: the
// migrations only need a handful of Supabase-provided objects (the auth schema
// and auth.uid(), the authenticated/service_role roles, the vector extension, a
// storage.buckets table for the 0002 bucket insert), so bootstrapSQL below
// creates just those. Everything else is the project's own migrations, applied
// by migrate.Apply — the production code path.
//
// The whole suite self-skips when Docker is unavailable (e.g. a CI runner
// without a socket), so `go test ./...` and `just check` stay green there; run
// it explicitly with `just test-rls`.
package rlstest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	neturl "net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/migrate"
)

// testDB is the connection the code under test uses, opened as ks_app: the
// restricted role the running server logs in with (migration 0034). Its raw
// Pool() is what the privileged statements (tokens, audit, seeds) run on, and
// WithUser() drops into `authenticated` so RLS applies — the production
// arrangement (see internal/db/db.go). Running the suite as ks_app means a
// statement without its grant fails a test here instead of in production.
var testDB *db.DB

// adminDB is the owner/superuser connection. Only fixtures use it — creating
// users, groups and documents directly, the way an operator with database
// access could; nothing under test goes through it.
var adminDB *db.DB

// appPassword is ks_app's login password inside the throwaway container.
const appPassword = "test-app-role-password-0123456789"

// skipReason is set when the container could not be started; every test then
// skips with this message instead of failing.
var skipReason string

// bootstrapSQL creates the Supabase-provided objects the migrations assume
// already exist. Kept deliberately minimal: only what the migrations actually
// reference (verified against backend/migrations/*.sql), nothing more.
const bootstrapSQL = `
-- Roles the migrations grant to and that WithUser switches into. service_role
-- carries BYPASSRLS in the Supabase image; anon exists for parity though the
-- migrations do not grant to it.
create role anon nologin;
create role authenticated nologin;
create role service_role nologin bypassrls;

-- pgvector: 0001 does "create extension if not exists vector"; the image ships it.
create extension if not exists vector;

-- auth schema + the two claim readers RLS depends on. auth.uid()/auth.role()
-- read the request.jwt.claims GUC that db.WithUser sets per transaction. Kept
-- byte-compatible with Supabase's own definitions.
create schema auth;
create table auth.users (
  id    uuid primary key,
  email text unique
);
create or replace function auth.uid() returns uuid language sql stable as $$
  select (nullif(current_setting('request.jwt.claims', true), '')::json ->> 'sub')::uuid;
$$;
create or replace function auth.role() returns text language sql stable as $$
  select nullif(current_setting('request.jwt.claims', true), '')::json ->> 'role';
$$;
-- Supabase lets signed-in users call these directly (the search reads
-- auth.uid() as the caller); the test database mirrors it.
grant usage on schema auth to authenticated;
grant execute on all functions in schema auth to authenticated;

-- storage schema: migration 0002 inserts the "documents" bucket. The real
-- storage.buckets has more columns, all with defaults; these three are the ones
-- 0002 writes.
create schema storage;
create table storage.buckets (
  id     text primary key,
  name   text,
  public boolean not null default false
);
-- storage.objects: knowledge.storage_usage() (0034) sums metadata->>'size'.
create table storage.objects (
  id        uuid primary key default gen_random_uuid(),
  bucket_id text,
  name      text,
  metadata  jsonb
);
`

func TestMain(m *testing.M) {
	if err := setup(context.Background()); err != nil {
		// With KS_RLS_REQUIRED=1 (CI, `just check`) a failed setup — Docker missing,
		// a broken migration — fails the run: otherwise every permission test would
		// silently not run and the result would still look green.
		if os.Getenv("KS_RLS_REQUIRED") == "1" {
			fmt.Fprintf(os.Stderr, "rls integration suite could not start (KS_RLS_REQUIRED=1): %v\n", err)
			os.Exit(1)
		}
		// Without it, Docker missing or unreachable is a skip, not a failure, so
		// `go test ./...` works on a machine without Docker; every test prints
		// skipReason.
		skipReason = fmt.Sprintf("rls integration suite skipped: %v", err)
		fmt.Fprintln(os.Stderr, skipReason)
		os.Exit(0)
	}
	code := m.Run()
	if testDB != nil {
		testDB.Close()
	}
	if adminDB != nil {
		adminDB.Close()
	}
	os.Exit(code)
}

// setup starts a throwaway Postgres, bootstraps the Supabase objects, applies
// every migration, and leaves testDB connected as the superuser role.
func setup(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	container, err := postgres.Run(ctx,
		"pgvector/pgvector:pg17",
		postgres.WithDatabase("knowledge"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(90*time.Second),
		),
	)
	if err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	// The container is owned by the test process for its whole life; Ryuk (the
	// testcontainers reaper) removes it when the process exits, so no explicit
	// Terminate is needed and none is wired to a t.Cleanup that might run early.

	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return fmt.Errorf("connection string: %w", err)
	}

	adminDB, err = db.Open(ctx, url)
	if err != nil {
		return fmt.Errorf("open admin db: %w", err)
	}

	if err := execScript(ctx, adminDB.Pool(), bootstrapSQL); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}

	// The same two steps `knowledge-server migrate` runs.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := migrate.Apply(ctx, adminDB.Pool(), logger); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	if err := migrate.SetAppRolePassword(ctx, adminDB.Pool(), appPassword); err != nil {
		return fmt.Errorf("set app role password: %w", err)
	}

	appURL, err := url2app(url)
	if err != nil {
		return err
	}
	testDB, err = db.Open(ctx, appURL)
	if err != nil {
		return fmt.Errorf("open db as %s: %w", migrate.AppRole, err)
	}
	return nil
}

// url2app rewrites the container's superuser connection string to log in as
// ks_app.
func url2app(adminURL string) (string, error) {
	u, err := neturl.Parse(adminURL)
	if err != nil {
		return "", fmt.Errorf("parse connection string: %w", err)
	}
	u.User = neturl.UserPassword(migrate.AppRole, appPassword)
	return u.String(), nil
}

// execScript runs a multi-statement SQL string over the simple query protocol —
// the same mechanism migrate.Apply uses, needed because the extended protocol
// (pool.Exec) rejects multiple statements and dollar-quoted function bodies in
// one call.
func execScript(ctx context.Context, pool *pgxpool.Pool, sql string) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	return conn.Conn().PgConn().Exec(ctx, sql).Close()
}

// requireDB skips the calling test when the container could not be started.
func requireDB(t *testing.T) {
	t.Helper()
	if testDB == nil {
		t.Skip(skipReason)
	}
}
