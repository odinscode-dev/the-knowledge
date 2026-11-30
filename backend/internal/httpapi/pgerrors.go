package httpapi

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// isRLSDenied reports whether err is a Postgres insufficient-privilege error
// (42501) — how a violated RLS WITH CHECK policy surfaces. The admin-write
// handlers use this to answer 403 rather than a generic 500 when a
// non-admin's write is rejected by RLS.
func isRLSDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
}

// isUniqueViolation reports whether err is a Postgres unique constraint
// violation (23505) — e.g. a group name or PAT hash collision.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// isForeignKeyViolation reports whether err is a Postgres foreign key
// violation (23503) — e.g. deleting a group that still owns documents.
func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}
