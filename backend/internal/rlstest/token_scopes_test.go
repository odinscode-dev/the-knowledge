package rlstest

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
)

// insertToken stores a PAT row for the user with the given scopes (nil =
// unrestricted) and returns the plaintext.
func insertToken(t *testing.T, userID string, scopes []string) (string, error) {
	t.Helper()
	plaintext, hash, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	_, err = adminDB.Pool().Exec(ctx(),
		`insert into auth_admin.mcp_tokens (token_hash, supabase_user_id, label, scopes)
		 values ($1, $2::uuid, 'test', $3)`, hash, userID, scopes)
	return plaintext, err
}

// TestTokenScopes_Constraint: NULL and non-empty subsets of {read, write} are
// storable; an empty array and unknown values are refused by the check
// constraint (migration 0025).
func TestTokenScopes_Constraint(t *testing.T) {
	requireDB(t)
	u := newUser(t, "user2")
	for _, ok := range [][]string{nil, {"read"}, {"write"}, {"read", "write"}} {
		if _, err := insertToken(t, u, ok); err != nil {
			t.Errorf("scopes %v must be accepted: %v", ok, err)
		}
	}
	for _, bad := range [][]string{{}, {"admin"}, {"read", "delete"}} {
		if _, err := insertToken(t, u, bad); err == nil {
			t.Errorf("scopes %v must be rejected", bad)
		}
	}
}

// TestAuthenticate_LoadsScopes: the authenticator hands a token's scopes to the
// principal — nil for an unrestricted token, the stored subset otherwise.
func TestAuthenticate_LoadsScopes(t *testing.T) {
	requireDB(t)
	authr := auth.NewAuthenticator(testDB, auth.NewSigner("test-secret-test-secret-test-secret", "test", time.Minute))
	u := newUser(t, "supervisor")

	open, err := insertToken(t, u, nil)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	p, err := authr.Authenticate(ctx(), open)
	if err != nil {
		t.Fatalf("authenticate unrestricted: %v", err)
	}
	if p.Scopes != nil || !p.HasScope(auth.ScopeRead) || !p.HasScope(auth.ScopeWrite) {
		t.Errorf("unrestricted token must have every scope, got %v", p.Scopes)
	}

	readOnly, err := insertToken(t, u, []string{"read"})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	p, err = authr.Authenticate(ctx(), readOnly)
	if err != nil {
		t.Fatalf("authenticate read-only: %v", err)
	}
	if !slices.Equal(p.Scopes, []string{"read"}) || !p.HasScope(auth.ScopeRead) || p.HasScope(auth.ScopeWrite) {
		t.Errorf("read-only token scopes wrong: %v", p.Scopes)
	}
}

// TestCanSeeAll_ByRole: only admin/supervisor may manage token scopes — the
// same knowledge.can_see_all() the handlers ask for.
func TestCanSeeAll_ByRole(t *testing.T) {
	requireDB(t)
	for role, want := range map[string]bool{"admin": true, "supervisor": true, "user1": false, "user2": false} {
		u := newUser(t, role)
		var got bool
		if err := testDB.WithUser(ctx(), claims(u), func(tx pgx.Tx) error {
			return tx.QueryRow(ctx(), `select knowledge.can_see_all()`).Scan(&got)
		}); err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if got != want {
			t.Errorf("%s: can_see_all = %v, want %v", role, got, want)
		}
	}
}
