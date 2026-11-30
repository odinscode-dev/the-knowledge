package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// ErrUnauthenticated means the presented PAT is missing, unknown, revoked or
// expired. Callers map it to HTTP 401 and reveal nothing more specific.
var ErrUnauthenticated = errors.New("unauthenticated")

// Principal is the result of a successful authentication (PAT exchange or a
// verified web session): who the caller is, plus the material to enter their
// RLS context.
type Principal struct {
	// UserID is the Supabase auth.users id the token belongs to.
	UserID string
	// TokenID is the auth_admin.mcp_tokens row id (PAT only; for audit correlation).
	TokenID string
	// Email is the user's email (web session only; empty for PAT callers).
	Email string
	// ClaimsJSON is the JWT claims to SET LOCAL into request.jwt.claims.
	ClaimsJSON string
	// Token is the JWT: the minted one (PAT path) or the session token (web).
	Token string
	// Scopes restricts what a PAT may do (auth_admin.mcp_tokens.scopes).
	// nil means unrestricted — always the case for a web session and for any
	// token without an explicit restriction.
	Scopes []string
	// TrustedWrite means the agent using this PAT may store knowledge without
	// asking the user first (auth_admin.mcp_tokens.trusted_write). Always
	// false for a web session: a person there decides for themselves.
	TrustedWrite bool
	// UseSecrets means the agent using this PAT may send requests with its owner's
	// stored secrets (auth_admin.mcp_tokens.use_secrets).
	UseSecrets bool
}

// Token scopes. A restricted token holds a non-empty subset of these.
const (
	ScopeRead  = "read"
	ScopeWrite = "write"
)

// HasScope reports whether the caller may use the given scope. An
// unrestricted principal (nil Scopes) may use every scope.
func (p *Principal) HasScope(scope string) bool {
	if p.Scopes == nil {
		return true
	}
	return slices.Contains(p.Scopes, scope)
}

// Authenticator validates PATs and mints per-request credentials.
type Authenticator struct {
	db     *db.DB
	signer *Signer
}

// NewAuthenticator wires the token store (via the privileged pool) and the JWT signer.
func NewAuthenticator(database *db.DB, signer *Signer) *Authenticator {
	return &Authenticator{db: database, signer: signer}
}

// Authenticate exchanges a bearer PAT for a Principal. The lookup runs on the
// privileged pool connection (auth_admin is not visible to `authenticated`), but
// it only reads the token row — the actual user data access happens later under
// RLS via db.WithUser(principal.ClaimsJSON, ...).
func (a *Authenticator) Authenticate(ctx context.Context, bearer string) (*Principal, error) {
	if bearer == "" {
		return nil, ErrUnauthenticated
	}
	hash := HashToken(bearer)

	var (
		tokenID   string
		userID    string
		storedHsh string
		scopes    []string
		trusted   bool
		secrets   bool
	)
	err := a.db.Pool().QueryRow(ctx, `
		select id::text, supabase_user_id::text, token_hash, scopes, trusted_write, use_secrets
		from auth_admin.mcp_tokens
		where token_hash = $1
		  and revoked_at is null
		  and (expires_at is null or expires_at > now())
		  and exists (select 1 from public.profiles p where p.user_id = supabase_user_id)
	`, hash).Scan(&tokenID, &userID, &storedHsh, &scopes, &trusted, &secrets)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, fmt.Errorf("token lookup: %w", err)
	}
	// Defense in depth: constant-time confirm the row we matched really equals
	// the presented hash (the unique index already guarantees this, but the
	// comparison keeps the code honest against future query changes).
	if !constantTimeEqual(hash, storedHsh) {
		return nil, ErrUnauthenticated
	}

	// Best-effort usage timestamp; a failure here must not deny a valid caller.
	_, _ = a.db.Pool().Exec(ctx,
		`update auth_admin.mcp_tokens set last_used_at = now() where id = $1`, tokenID)

	token, claimsJSON, err := a.signer.MintWithClaims(userID, map[string]any{ClaimTokenID: tokenID})
	if err != nil {
		return nil, fmt.Errorf("mint jwt: %w", err)
	}
	return &Principal{
		UserID:       userID,
		TokenID:      tokenID,
		ClaimsJSON:   claimsJSON,
		Token:        token,
		Scopes:       scopes,
		TrustedWrite: trusted,
		UseSecrets:   secrets,
	}, nil
}

// AuthenticateSession validates a web session token (a Supabase JWT from GoTrue,
// carried in the session cookie) and returns a Principal. The signature is
// checked against the shared secret; the profile row decides whether the person
// is a user here and whether the token was ended early (logout, password reset).
// An invalid, expired or ended token yields ErrUnauthenticated.
func (a *Authenticator) AuthenticateSession(ctx context.Context, token string) (*Principal, error) {
	if token == "" {
		return nil, ErrUnauthenticated
	}
	verified, err := a.signer.Verify(token)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	// A valid signature only proves GoTrue issued the token, and GoTrue's own
	// endpoints (signup) can mint accounts this application never provisioned.
	// Only a person with a profile row — created by an admin — is a user here.
	// This also ends the session of a deleted account at once instead of when
	// the token expires.
	//
	// Logout and a password reset set sessions_valid_after (migration 0069): an
	// access token issued at or before it no longer counts, though its signature
	// is still good. A token without iat counts as issued then too.
	var validAfter *time.Time
	err = a.db.Pool().QueryRow(ctx,
		`select sessions_valid_after from public.profiles where user_id = $1::uuid`, verified.Subject,
	).Scan(&validAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, fmt.Errorf("profile lookup: %w", err)
	}
	if validAfter != nil && !verified.IssuedAt.After(validAfter.Truncate(time.Second)) {
		return nil, ErrUnauthenticated
	}
	return &Principal{
		UserID:     verified.Subject,
		Email:      verified.Email,
		ClaimsJSON: verified.ClaimsJSON,
		Token:      token,
	}, nil
}

// EndSessions makes every web session token of userID issued until now invalid at
// once (migration 0069). GoTrue's logout only revokes refresh tokens; without this
// an access token already handed out would keep working until it expires.
func (a *Authenticator) EndSessions(ctx context.Context, userID string) error {
	_, err := a.db.Pool().Exec(ctx,
		`update public.profiles set sessions_valid_after = now() where user_id = $1::uuid`, userID)
	if err != nil {
		return fmt.Errorf("end sessions: %w", err)
	}
	return nil
}
