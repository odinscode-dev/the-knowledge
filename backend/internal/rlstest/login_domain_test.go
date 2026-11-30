package rlstest

import (
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/seed"
)

// Without KS_LOGIN_DOMAIN the server keeps using the domain the existing accounts
// were created with, so an installation from before the setting keeps signing in.
func TestDetectLoginDomain_UsesTheExistingAccounts(t *testing.T) {
	requireDB(t)
	for i := 0; i < 3; i++ {
		u := newUser(t, "user2")
		if _, err := adminDB.Pool().Exec(ctx(), `update public.profiles set email = $2 where user_id = $1::uuid`, u, "old"+randSuffix()+"@legacy.local"); err != nil {
			t.Fatal(err)
		}
	}
	d, err := seed.DetectLoginDomain(ctx(), testDB)
	if err != nil {
		t.Fatal(err)
	}
	if d == "" {
		t.Fatal("no domain detected although accounts exist")
	}
	var n int
	if err := adminDB.Pool().QueryRow(ctx(), `select count(*)::int from public.profiles where email like '%@' || $1`, d).Scan(&n); err != nil || n < 3 {
		t.Errorf("detected %q, which only %d accounts use: %v", d, n, err)
	}
}
