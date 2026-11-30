package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
)

// loginBody is the credentials POSTed by the web frontend. `username` is the
// short login name a person actually types (login.go turns it into GoTrue's
// email-shaped identifier) — never a real email, since this app sends none.
type loginBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// loginHandler exchanges a login name + password for a Supabase session via
// GoTrue and stores the access token in an httpOnly cookie. Public (no prior
// auth). The response also carries must_change_password so the frontend can
// gate straight into the forced change flow (App.tsx) without a second round
// trip — read on the privileged pool, not WithUser: there is no session/claims
// context yet at this point, only the GoTrue user id just returned.
func loginHandler(database *db.DB, gt *gotrue.Client, secureCookie bool, logger *slog.Logger, rl *rateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body loginBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.Username == "" || body.Password == "" {
			writeError(w, http.StatusBadRequest, errLoginFieldsRequired)
			return
		}
		// Throttle brute force / credential stuffing before a password is ever
		// checked, keyed by client IP and by username. Consumed per attempt.
		if ok, retry := rl.allowLogin(clientIP(r, rl.trustProxy), body.Username); !ok {
			tooManyRequests(w, retry)
			return
		}
		login, err := normalizeLogin(body.Username)
		if err != nil {
			writeError(w, http.StatusUnauthorized, errLoginInvalid)
			return
		}

		session, err := gt.PasswordGrant(r.Context(), loginToEmail(login), body.Password)
		if errors.Is(err, gotrue.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, errLoginInvalid)
			return
		}
		if err != nil {
			logger.Error("gotrue login failed", "err", err)
			writeError(w, http.StatusBadGateway, errAuthUnavailable)
			return
		}

		pending, err := mustChangePassword(r.Context(), database, session.User.ID)
		if err != nil {
			logger.Error("must_change_password lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		setSessionCookie(w, session.AccessToken, session.ExpiresIn, secureCookie)
		setRefreshCookie(w, session.RefreshToken, secureCookie)
		writeJSON(w, http.StatusOK, map[string]any{
			"username":             usernameOf(session),
			"must_change_password": pending,
		})
	}
}

// sessionMeHandler returns the current user from a valid session cookie —
// transparently rotating an expired access token via the refresh cookie
// first, the same as any other protected route (authenticateSession) — or 401
// if neither cookie yields a valid session.
func sessionMeHandler(database *db.DB, authr *auth.Authenticator, gt *gotrue.Client, secureCookie bool, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, err := authenticateSession(w, r, authr, gt, secureCookie)
		if err != nil {
			unauthorized(w)
			return
		}
		name := principal.Email
		if name == "" {
			name = principal.UserID
		} else {
			name = emailToLogin(name)
		}
		pending, err := mustChangePassword(r.Context(), database, principal.UserID)
		if err != nil {
			logger.Error("must_change_password lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"username": name, "must_change_password": pending})
	}
}

// changePasswordBody is the JSON body for POST /api/auth/change-password.
type changePasswordBody struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// changePasswordHandler lets the SIGNED-IN caller set their own new password
// — the only way to clear must_change_password (migration 0012), whether
// they were forced into this by an admin reset or are just changing it by
// choice. Runs through requireAuth like any other /api/v1 route (server.go
// registers it via `protected`), which is also why it must stay in
// mustChangePasswordExempt (internal/httpapi/auth.go) — otherwise a person
// mid-forced-change could never reach the one endpoint that clears the flag.
//
// Only a web session may change the password, never a token: a token that could
// set its owner's password could sign in to the web interface and reach what is
// kept from tokens (secrets, trusted tokens). The current password is checked
// first, so a stolen session cookie alone cannot take over the account; wrong
// guesses count against the same limit as sign-in attempts.
func changePasswordHandler(database *db.DB, gt *gotrue.Client, logger *slog.Logger, rl *rateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		if principal.TokenID != "" {
			writeError(w, http.StatusForbidden, errPasswordNeedsWeb)
			return
		}

		var body changePasswordBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.NewPassword == "" {
			writeError(w, http.StatusBadRequest, errNewPasswordRequired)
			return
		}
		if body.CurrentPassword == "" {
			writeError(w, http.StatusBadRequest, errCurrentPasswordRequired)
			return
		}
		if !checkCurrentPassword(w, r, database, gt, logger, rl, principal.UserID, body.CurrentPassword) {
			return
		}

		if err := gt.UpdateOwnPassword(r.Context(), principal.Token, body.NewPassword); err != nil {
			var weak gotrue.ErrWeakPassword
			if errors.As(err, &weak) {
				writeError(w, http.StatusBadRequest, errPasswordWeak, errParams{"detail": weak.Message})
				return
			}
			logger.Error("gotrue own password update failed", "err", err)
			writeError(w, http.StatusBadGateway, errAuthUnavailable)
			return
		}

		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `select knowledge.clear_must_change_password()`)
			return err
		})
		if err != nil {
			// The password is already changed at this point — logged for manual
			// reconciliation; the person can still sign in, just re-gated until
			// this is fixed by hand (or they change it again successfully).
			logger.Error("clear must_change_password failed after gotrue update", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// webOnly admits a web session only, never a token. It guards the backup and
// notification targets with their credentials: a token that could change them
// could send every backup, or every alert, somewhere else. The MCP surface
// leaves them out for the same reason (mcp.Administrator); a token must not
// reach them through the REST routes either. Runs inside `protected`.
func webOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		if principal.TokenID != "" {
			writeError(w, http.StatusForbidden, errAdminNeedsWeb)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// checkCurrentPassword confirms password for userID with a password grant and
// ends the session that grant opened right away. It writes the error response
// itself and reports whether the caller may go on.
func checkCurrentPassword(w http.ResponseWriter, r *http.Request, database *db.DB, gt *gotrue.Client, logger *slog.Logger, rl *rateLimiter, userID, password string) bool {
	var email string
	err := database.Pool().QueryRow(r.Context(),
		`select coalesce(email, '') from public.profiles where user_id = $1::uuid`, userID,
	).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && email == "") {
		writeError(w, http.StatusNotFound, errProfileNotFound)
		return false
	}
	if err != nil {
		logger.Error("profile lookup for password change failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
		return false
	}
	if ok, retry := rl.allowLogin(clientIP(r, rl.trustProxy), emailToLogin(email)); !ok {
		tooManyRequests(w, retry)
		return false
	}
	session, err := gt.PasswordGrant(r.Context(), email, password)
	if errors.Is(err, gotrue.ErrInvalidCredentials) {
		writeError(w, http.StatusForbidden, errCurrentPasswordInvalid)
		return false
	}
	if err != nil {
		logger.Error("gotrue password check failed", "err", err)
		writeError(w, http.StatusBadGateway, errAuthUnavailable)
		return false
	}
	if err := gt.LogoutLocal(r.Context(), session.AccessToken); err != nil {
		logger.Warn("ending the password-check session failed", "err", err)
	}
	return true
}

// mustChangePassword reports whether userID must change their password
// before doing anything else (migration 0012). Read on the privileged pool
// rather than through WithUser: it runs both where no RLS-scoped principal
// exists yet (loginHandler, right after the GoTrue exchange) and inside
// requireAuth's gate (internal/httpapi/auth.go), before the request has been
// allowed to do anything RLS would need to further restrict.
func mustChangePassword(ctx context.Context, database *db.DB, userID string) (bool, error) {
	var pending bool
	err := database.Pool().QueryRow(ctx,
		`select must_change_password from public.profiles where user_id = $1::uuid`, userID,
	).Scan(&pending)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return pending, err
}

// logoutHandler revokes the session at GoTrue (best-effort) and clears both cookies.
//
// GoTrue's logout revokes every refresh token of the person (scope global by
// default); EndSessions makes their access tokens stop counting too, so a copied
// session cookie is worthless once its owner has signed out.
func logoutHandler(authr *auth.Authenticator, gt *gotrue.Client, secureCookie bool, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
			_ = gt.Logout(r.Context(), cookie.Value)
			if principal, err := authr.AuthenticateSession(r.Context(), cookie.Value); err == nil {
				if err := authr.EndSessions(r.Context(), principal.UserID); err != nil {
					logger.Error("ending web sessions at logout failed", "err", err)
				}
			}
		}
		clearSessionCookie(w, secureCookie)
		clearRefreshCookie(w, secureCookie)
		w.WriteHeader(http.StatusNoContent)
	}
}

func usernameOf(session *gotrue.Session) string {
	if session.User.Email != "" {
		return emailToLogin(session.User.Email)
	}
	return session.User.ID
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge int, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// refreshCookieMaxAge is a client-side backstop, not GoTrue's own refresh
// token lifetime (GoTrue refresh tokens don't expire by a fixed TTL — they
// are single-use and rotated on every exchange, invalidated at logout, or
// otherwise valid indefinitely). 30 days matches a typical "stay signed in"
// window and bounds how long an unused browser can auto-resume a session.
const refreshCookieMaxAge = 30 * 24 * 60 * 60

func setRefreshCookie(w http.ResponseWriter, value string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   refreshCookieMaxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearRefreshCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}
