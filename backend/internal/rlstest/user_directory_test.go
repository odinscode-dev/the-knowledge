package rlstest

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

// the account directory is for admin, supervisor and user1 — the roles
// that put people into groups — and empty for user2; profiles itself stays
// readable by its owner and admin only.
func TestUserDirectory_ByRole(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	supervisor := newUser(t, "supervisor")
	manager := newUser(t, "user1")
	plain := newUser(t, "user2")

	count := func(userID, query string) int {
		var n int
		err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
			return tx.QueryRow(ctx(), query).Scan(&n)
		})
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	var total int
	if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from public.profiles`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"admin": admin, "supervisor": supervisor, "user1": manager} {
		if got := count(id, `select count(*) from knowledge.user_directory()`); got != total {
			t.Errorf("%s sees %d of %d accounts in the directory", name, got, total)
		}
	}
	if got := count(plain, `select count(*) from knowledge.user_directory()`); got != 0 {
		t.Errorf("user2 sees %d accounts in the directory, want 0", got)
	}
	if got := count(supervisor, `select count(*) from public.profiles`); got != 1 {
		t.Errorf("supervisor reads %d profile rows directly, want only their own", got)
	}
}
