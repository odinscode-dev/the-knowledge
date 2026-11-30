package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
)

// mustChangePasswordExempt holds the one /api/v1 route reachable through a
// session whose must_change_password flag is still set — the route that
// clears it (session.go's changePasswordHandler). Without this a person
// forced into the change flow could never call the endpoint that gets them
// out of it. PAT/bearer callers (agents) never hit this gate at all — see
// requireAuth — so nothing else needs listing here.
var mustChangePasswordExempt = map[string]bool{
	"/api/auth/change-password": true,
}

type ctxKey int

const principalKey ctxKey = iota

// sessionCookieName is the httpOnly cookie holding a human's web session
// (a Supabase access token JWT from GoTrue) — short-lived (session.ExpiresIn,
// typically 1h). refreshCookieName holds the paired refresh token, used to
// silently obtain a new access token once this one expires, without asking
// for the password again.
const (
	sessionCookieName = "ks_session"
	refreshCookieName = "ks_refresh"
)

// requireAuth wraps a handler so it only runs for an authenticated caller.
// Two credentials are accepted: a Bearer PAT (agents/MCP) or the session
// cookie (the web frontend, transparently rotated via the refresh cookie on
// expiry). Both resolve to a Principal placed in the request context.
//
// A pending must_change_password (migration 0012) additionally blocks every
// session-cookie caller except mustChangePasswordExempt — "SOFORT
// aufgefordert das Passwort zu ändern" is enforced here, not just in the
// frontend, so the gate holds even against a direct API call. It deliberately
// does NOT apply to a Bearer PAT: an agent acting on a person's behalf via a
// token they already issued should not be broken by an admin resetting that
// person's own web login.
func requireAuth(database *db.DB, a *auth.Authenticator, gt *gotrue.Client, secureCookie bool, logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, isBearer := bearerToken(r)
		principal, err := authenticate(w, r, a, gt, secureCookie)
		if errors.Is(err, auth.ErrUnauthenticated) {
			unauthorized(w)
			return
		}
		if err != nil {
			logger.Error("authentication failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !isBearer && !mustChangePasswordExempt[r.URL.Path] {
			pending, err := mustChangePassword(r.Context(), database, principal.UserID)
			if err != nil {
				logger.Error("must_change_password lookup failed", "err", err)
				writeError(w, http.StatusInternalServerError, errInternal)
				return
			}
			if pending {
				writeError(w, http.StatusForbidden, errPasswordChangeRequired)
				return
			}
		}
		ctx := context.WithValue(r.Context(), principalKey, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authenticate resolves the caller from a Bearer PAT or, failing that, the
// session cookie (with refresh-on-expiry). It returns ErrUnauthenticated when
// neither yields a valid session.
func authenticate(w http.ResponseWriter, r *http.Request, a *auth.Authenticator, gt *gotrue.Client, secureCookie bool) (*auth.Principal, error) {
	if bearer, ok := bearerToken(r); ok {
		return a.Authenticate(r.Context(), bearer)
	}
	return authenticateSession(w, r, a, gt, secureCookie)
}

// authenticateSession validates the session cookie. If it is missing, invalid,
// or expired, it falls back to the refresh cookie: GoTrue rotates refresh
// tokens on every use (the presented one is invalidated, a new access+refresh
// pair is issued), so a stolen, already-used refresh token cannot silently
// extend a session, and rotation happens on every actual use rather than on a
// fixed schedule. A failed refresh clears both cookies so the browser stops
// sending stale ones.
func authenticateSession(w http.ResponseWriter, r *http.Request, a *auth.Authenticator, gt *gotrue.Client, secureCookie bool) (*auth.Principal, error) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		principal, err := a.AuthenticateSession(r.Context(), cookie.Value)
		if err == nil {
			return principal, nil
		}
		// Only an invalid token may fall through to the refresh cookie; a
		// failed lookup must not look like a logout.
		if !errors.Is(err, auth.ErrUnauthenticated) {
			return nil, err
		}
	}

	refreshCookie, err := r.Cookie(refreshCookieName)
	if err != nil || refreshCookie.Value == "" {
		return nil, auth.ErrUnauthenticated
	}

	session, err := gt.RefreshToken(r.Context(), refreshCookie.Value)
	if err != nil {
		clearSessionCookie(w, secureCookie)
		clearRefreshCookie(w, secureCookie)
		return nil, auth.ErrUnauthenticated
	}

	principal, err := a.AuthenticateSession(r.Context(), session.AccessToken)
	if err != nil && !errors.Is(err, auth.ErrUnauthenticated) {
		return nil, err
	}
	if err != nil {
		clearSessionCookie(w, secureCookie)
		clearRefreshCookie(w, secureCookie)
		return nil, auth.ErrUnauthenticated
	}

	setSessionCookie(w, session.AccessToken, session.ExpiresIn, secureCookie)
	setRefreshCookie(w, session.RefreshToken, secureCookie)
	return principal, nil
}

// principalFrom returns the authenticated Principal from a request context.
func principalFrom(ctx context.Context) (*auth.Principal, bool) {
	p, ok := ctx.Value(principalKey).(*auth.Principal)
	return p, ok
}

// bearerToken extracts the token from an `Authorization: Bearer <token>` header.
func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(h[len(prefix):]), true
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, errUnauthenticated)
}
