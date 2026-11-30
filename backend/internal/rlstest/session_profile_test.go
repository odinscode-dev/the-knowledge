package rlstest

import (
	"errors"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
)

// TestAuthenticateSession_RequiresProfile: a token GoTrue signed for an account
// this application never provisioned (self-signup through the gateway) has no
// profile row and must not be a user; the same account with a profile is.
func TestAuthenticateSession_RequiresProfile(t *testing.T) {
	requireDB(t)
	signer := auth.NewSigner("test-secret-test-secret-test-secret", "test", time.Minute)
	authr := auth.NewAuthenticator(testDB, signer)

	var stranger string
	if err := adminDB.Pool().QueryRow(ctx(),
		`insert into auth.users (id, email) values (gen_random_uuid(), $1) returning id::text`,
		"stranger-"+randSuffix()+"@test.local",
	).Scan(&stranger); err != nil {
		t.Fatalf("create auth.user: %v", err)
	}
	token, _, err := signer.MintWithClaims(stranger, nil)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, err := authr.AuthenticateSession(ctx(), token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("token of an account without profile: err = %v, want ErrUnauthenticated", err)
	}

	member := newUser(t, "user2")
	token, _, err = signer.MintWithClaims(member, nil)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, err := authr.AuthenticateSession(ctx(), token); err != nil {
		t.Fatalf("token of an account with profile must authenticate: %v", err)
	}

	// Deleting the profile ends the session immediately, not at token expiry.
	if _, err := adminDB.Pool().Exec(ctx(), `delete from public.profiles where user_id = $1::uuid`, member); err != nil {
		t.Fatalf("delete profile: %v", err)
	}
	if _, err := authr.AuthenticateSession(ctx(), token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("token after profile deletion: err = %v, want ErrUnauthenticated", err)
	}
}

// TestAuthenticateSession_EndSessions: after logout or a password reset
// (EndSessions) an access token handed out before no longer authenticates,
// though its signature is still good; a token issued afterwards does.
func TestAuthenticateSession_EndSessions(t *testing.T) {
	requireDB(t)
	signer := auth.NewSigner("test-secret-test-secret-test-secret", "test", time.Hour)
	authr := auth.NewAuthenticator(testDB, signer)
	member := newUser(t, "user2")
	old, _, err := signer.MintWithClaims(member, nil)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, err := authr.AuthenticateSession(ctx(), old); err != nil {
		t.Fatalf("token before EndSessions must authenticate: %v", err)
	}
	if err := authr.EndSessions(ctx(), member); err != nil {
		t.Fatalf("end sessions: %v", err)
	}
	if _, err := authr.AuthenticateSession(ctx(), old); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("token issued before EndSessions: err = %v, want ErrUnauthenticated", err)
	}
	time.Sleep(1100 * time.Millisecond) // iat has whole seconds
	fresh, _, err := signer.MintWithClaims(member, nil)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, err := authr.AuthenticateSession(ctx(), fresh); err != nil {
		t.Fatalf("token issued after EndSessions must authenticate: %v", err)
	}
}
