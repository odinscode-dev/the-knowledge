// Package auth turns an incoming Personal Access Token (PAT) into an RLS-scoped
// database context. The chain is: hash the bearer PAT, look it up in
// auth_admin.mcp_tokens, mint a short-lived Supabase JWT with the user's claims,
// and (in the db layer) enter the transaction as `authenticated` with those
// claims so the RLS from migration 0001 applies.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
)

// tokenPrefix marks tokens issued by Knowledge, so a leaked value is
// recognizable (e.g. by secret scanners) and never confused with other tokens.
const tokenPrefix = "ks_"

// HashToken returns the hex-encoded SHA-256 of a PAT. Only this hash is stored;
// the plaintext exists once, at creation time, and is never persisted.
func HashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// GenerateToken creates a new random PAT and returns its plaintext (shown once)
// and the hash to store. 32 bytes of entropy, URL-safe, prefixed.
func GenerateToken() (plaintext, hash string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	plaintext = tokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	return plaintext, HashToken(plaintext), nil
}

// constantTimeEqual compares two hex hashes without leaking timing information.
func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
