package auth

import (
	"encoding/json"
	"testing"
	"time"
)

func claimsOf(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("claims are not JSON: %v", err)
	}
	return m
}

func TestMint_HasNoOriginClaims(t *testing.T) {
	s := NewSigner("test-secret-test-secret-test-secret", "iss", time.Minute)
	_, raw, err := s.Mint("user-1")
	if err != nil {
		t.Fatal(err)
	}
	m := claimsOf(t, raw)
	if _, ok := m[ClaimTokenID]; ok {
		t.Error("a plain Mint must not carry a token id")
	}
	if m["sub"] != "user-1" {
		t.Errorf("sub = %v", m["sub"])
	}
}

func TestMintWithClaims_AddsOriginButNeverOverridesStandardClaims(t *testing.T) {
	s := NewSigner("test-secret-test-secret-test-secret", "iss", time.Minute)
	_, raw, err := s.MintWithClaims("user-1", map[string]any{ClaimTokenID: "tok-1", "sub": "attacker", "role": "service_role"})
	if err != nil {
		t.Fatal(err)
	}
	m := claimsOf(t, raw)
	if m[ClaimTokenID] != "tok-1" {
		t.Errorf("token id claim missing: %v", m)
	}
	if m["sub"] != "user-1" || m["role"] != "authenticated" {
		t.Errorf("standard claims must win over extras: sub=%v role=%v", m["sub"], m["role"])
	}
}
