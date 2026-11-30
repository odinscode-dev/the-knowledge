package auth

import (
	"encoding/json"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// supabaseAudience is the audience Supabase uses for logged-in users; the
// `authenticated` Postgres role and the RLS policies are tied to it.
const supabaseAudience = "authenticated"

// Signer mints short-lived Supabase-compatible JWTs (HS256) for a user. The
// same claim set is also exposed as JSON so the db layer can put it into the
// `request.jwt.claims` GUC that auth.uid()/auth.role() read.
type Signer struct {
	secret []byte
	issuer string
	ttl    time.Duration
}

// NewSigner builds a Signer. The secret is the Supabase JWT secret (JWT_SECRET).
func NewSigner(secret, issuer string, ttl time.Duration) *Signer {
	return &Signer{secret: []byte(secret), issuer: issuer, ttl: ttl}
}

// Mint returns a signed JWT string and the identical claims serialized as JSON.
// The signed string is ready for a future PostgREST hop; the JSON is what the
// backend SET LOCALs into request.jwt.claims for direct DB access.
func (s *Signer) Mint(userID string) (token, claimsJSON string, err error) {
	return s.MintWithClaims(userID, nil)
}

// Claims the backend adds to a minted JWT so audit.log_event (migration 0026)
// can record where a write came from. They are set only here, by us: a GoTrue
// web session token never carries them, which is what makes the origin
// trustworthy.
const (
	ClaimTokenID = "ks_token_id"
	ClaimChannel = "ks_channel"
)

// MintWithClaims is Mint plus extra top-level claims. The standard claims
// always win over an extra with the same name.
func (s *Signer) MintWithClaims(userID string, extra map[string]any) (token, claimsJSON string, err error) {
	now := time.Now()
	claims := jwt.MapClaims{}
	for k, v := range extra {
		claims[k] = v
	}
	claims["sub"] = userID
	claims["role"] = supabaseAudience
	claims["aud"] = supabaseAudience
	claims["iss"] = s.issuer
	claims["iat"] = now.Unix()
	claims["exp"] = now.Add(s.ttl).Unix()

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
	if err != nil {
		return "", "", err
	}

	raw, err := json.Marshal(claims)
	if err != nil {
		return "", "", err
	}
	return signed, string(raw), nil
}

// VerifiedClaims is what Verify extracts from a valid session token.
type VerifiedClaims struct {
	Subject    string
	Email      string
	ClaimsJSON string
	// IssuedAt is the token's iat; zero when the token carries none.
	IssuedAt time.Time
}

// Verify checks an HS256 token against the secret (a Supabase session from
// GoTrue, signed with the same JWT_SECRET) and returns its subject, email and
// the claims serialized as JSON for the RLS context. Signature, expiry and
// method are all validated.
func (s *Signer) Verify(tokenString string) (*VerifiedClaims, error) {
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(tokenString, claims, func(_ *jwt.Token) (any, error) {
		return s.secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil {
		return nil, err
	}

	sub, _ := claims["sub"].(string)
	if sub == "" {
		return nil, jwt.ErrTokenInvalidSubject
	}
	email, _ := claims["email"].(string)

	raw, err := json.Marshal(claims)
	if err != nil {
		return nil, err
	}
	var issued time.Time
	if iat, err := claims.GetIssuedAt(); err == nil && iat != nil {
		issued = iat.Time
	}
	return &VerifiedClaims{Subject: sub, Email: email, ClaimsJSON: string(raw), IssuedAt: issued}, nil
}
