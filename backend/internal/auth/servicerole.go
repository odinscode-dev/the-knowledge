package auth

import (
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// serviceRoleAudience mirrors GoTrue's own claim shape for the internal
// roles; a receiving service (storage-api, GoTrue's own admin API) only
// checks the signature and the "role" claim, not who minted it.
const serviceRoleAudience = "service_role"

// MintServiceRoleToken signs a long-lived internal token asserting
// role=service_role, for any internal client that must authenticate to a
// Supabase-family service (storage-api, GoTrue's admin API) — see
// internal/storage and internal/gotrue's admin calls. It never leaves this
// process (never sent to a browser), so a short TTL buys no security here,
// only a rotation problem this single-process deployment doesn't have.
func MintServiceRoleToken(secret, issuer string) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{
		"role": serviceRoleAudience,
		"iss":  issuer,
		"iat":  now.Unix(),
		"exp":  now.AddDate(10, 0, 0).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}
