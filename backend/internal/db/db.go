// Package db owns the Postgres connection pool and the RLS entry point. Every
// data access on behalf of a user goes through WithUser, which enters a
// transaction as the `authenticated` role with the user's JWT claims set, so the
// RLS policies from migration 0001 decide what the query can see. The pool's own
// connection role (postgres/superuser in self-hosted Supabase) is used only for
// token management and audit writes — never for user data reads.
package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrCommitUncertain marks a failure of the commit itself: the transaction may have
// been applied even though the caller got an error (the connection broke on the way
// back). A caller that undoes side effects of a failed write must not do so then.
var ErrCommitUncertain = errors.New("commit outcome unknown")

// DB wraps the connection pool.
type DB struct {
	pool *pgxpool.Pool
}

// Open creates the pool and verifies connectivity.
func Open(ctx context.Context, url string) (*DB, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &DB{pool: pool}, nil
}

// Close releases the pool.
func (d *DB) Close() { d.pool.Close() }

// Pool exposes the raw pool for privileged, non-user operations (token
// management, audit writes). These run as the connection role and bypass RLS —
// use WithUser for anything that must respect a user's permissions.
func (d *DB) Pool() *pgxpool.Pool { return d.pool }

// WithUser runs fn inside a transaction scoped to one authenticated user. It
// sets the role to `authenticated` and injects the user's JWT claims, both as
// transaction-local settings (SET LOCAL semantics via set_config(..., true)), so
// they vanish when the transaction ends and the pooled connection carries no
// user state afterwards. RLS then filters every statement fn issues.
func (d *DB) WithUser(ctx context.Context, claimsJSON string, fn func(tx pgx.Tx) error) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	// Roll back on any early return; a no-op after a successful commit.
	defer func() { _ = tx.Rollback(ctx) }()

	// Become the authenticated role for this transaction only.
	if _, err := tx.Exec(ctx, "select set_config('role', 'authenticated', true)"); err != nil {
		return fmt.Errorf("set role: %w", err)
	}
	// Provide the claims that auth.uid()/auth.role() read. Parameterized, so the
	// claims JSON is never interpolated into SQL text.
	if _, err := tx.Exec(ctx, "select set_config('request.jwt.claims', $1, true)", claimsJSON); err != nil {
		return fmt.Errorf("set claims: %w", err)
	}

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return commitError(err)
	}
	return nil
}

// commitError wraps a failed commit. The server answering with an error, or the
// commit turning into a rollback, means nothing was applied: the caller may undo
// its side effects (uploaded files). Anything else (the connection broke on the
// way back) leaves the outcome open and is marked ErrCommitUncertain.
func commitError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) || errors.Is(err, pgx.ErrTxCommitRollback) {
		return fmt.Errorf("commit tx: %w", err)
	}
	return fmt.Errorf("commit tx: %w: %w", ErrCommitUncertain, err)
}
