// Package migrate applies the SQL files embedded in github.com/odinscode-dev/the-knowledge/migrations
// against the database, in filename order, tracking which ones already ran in
// public.schema_migrations — so the backend brings its own schema up to date on
// startup instead of requiring a manual `just migrate` step beforehand.
//
// Each migration file already wraps itself in begin/commit (see
// backend/migrations/*.sql), so a file is sent to Postgres as one multi-statement
// script via the simple query protocol (the same thing `psql < file` does) — the
// extended protocol pgx uses for Exec/Query cannot run more than one statement,
// and cannot run explicit transaction-control statements, in a single call.
package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/odinscode-dev/the-knowledge/migrations"
)

// migrateLockKey is the advisory lock that serializes Apply (an arbitrary constant).
const migrateLockKey int64 = 0x6b73_6d69_6772 // "ksmigr"

// createTracking is run once, outside any migration file, before anything else
// — it must be safe to run against both a brand-new database and one that
// already has 0001..000N applied from a prior manual `just migrate`, which is
// why it uses IF NOT EXISTS rather than being migration 0001 itself.
const createTracking = `
create table if not exists public.schema_migrations (
  version     text primary key,
  applied_at  timestamptz not null default now()
)
`

// Apply runs every embedded *.sql file not yet recorded in
// public.schema_migrations, in filename order (the existing 0001_, 0002_, ...
// numbering). It returns the versions it newly applied.
func Apply(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) ([]string, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	// One migrator at a time. Two servers starting together (an update while the
	// old container is still stopping, the migrate step next to a server) would
	// both find the same migration pending and the second one would fail in the
	// middle of it. The lock is held by this connection; it is released with it.
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", migrateLockKey); err != nil {
		return nil, fmt.Errorf("lock migrations: %w", err)
	}
	defer func() {
		// A fresh context: ctx may be what ended the run.
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, "select pg_advisory_unlock($1)", migrateLockKey)
	}()

	if _, err := conn.Exec(ctx, createTracking); err != nil {
		return nil, fmt.Errorf("create schema_migrations: %w", err)
	}

	applied := make(map[string]bool)
	rows, err := conn.Query(ctx, "select version from public.schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan schema_migrations row: %w", err)
		}
		applied[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}

	entries, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("list embedded migrations: %w", err)
	}
	sort.Strings(entries)

	var newlyApplied []string
	for _, name := range entries {
		if applied[name] {
			continue
		}

		sqlBytes, err := migrations.FS.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}

		logger.Info("applying migration", "version", name)
		// Simple query protocol via the underlying PgConn: the only way with pgx
		// to send a script containing several statements (including the file's
		// own begin/commit) in one round trip, exactly like `psql < file` does.
		if _, err := conn.Conn().PgConn().Exec(ctx, string(sqlBytes)).ReadAll(); err != nil {
			return nil, fmt.Errorf("apply migration %s: %w", name, err)
		}

		if _, err := conn.Exec(ctx,
			"insert into public.schema_migrations (version) values ($1)", name,
		); err != nil {
			return nil, fmt.Errorf("record migration %s: %w", name, err)
		}
		newlyApplied = append(newlyApplied, name)
	}

	return newlyApplied, nil
}
