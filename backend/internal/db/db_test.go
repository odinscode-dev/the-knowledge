package db

import (
	"errors"
	"io"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// A commit the server refused or rolled back is a certain failure; only a broken
// connection leaves the outcome open.
func TestCommitError(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		uncertain bool
	}{
		{"deferred constraint", &pgconn.PgError{Code: "23514"}, false},
		{"rolled back", pgx.ErrTxCommitRollback, false},
		{"connection lost", io.ErrUnexpectedEOF, true},
	}
	for _, c := range cases {
		got := commitError(c.err)
		if errors.Is(got, ErrCommitUncertain) != c.uncertain {
			t.Errorf("%s: uncertain = %v, want %v (%v)", c.name, !c.uncertain, c.uncertain, got)
		}
		if !errors.Is(got, c.err) {
			t.Errorf("%s: the cause is lost: %v", c.name, got)
		}
	}
}
