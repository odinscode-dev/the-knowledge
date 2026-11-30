// Self-service PAT management: every signed-in person (not just admins) may
// list, create, revoke (soft — the row stays, marked unusable) and delete
// (hard — the row is gone) their OWN tokens — a PAT is how an AI agent acts
// AS them, so they own its lifecycle. auth_admin.mcp_tokens has no RLS
// policy at all (deny-all to `authenticated`), so every query here runs on
// the privileged pool, explicitly scoped to the caller's own user id in the
// WHERE clause — the same pattern auth.Authenticator.Authenticate already
// uses to look up a presented PAT.
//
// Scope: v1 is strictly self-service. There is no admin endpoint to list or
// revoke another user's tokens here — that is a materially different,
// more sensitive capability (closer to impersonation/oversight than account
// management) and was left out rather than half-built. An admin who needs to
// kill a compromised PAT can reach the database directly until that is
// explicitly asked for.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// tokenSummary is one PAT's metadata — never the hash, never the plaintext
// (which only ever exists in the creation response, once).
type tokenSummary struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	// Scopes is always an explicit list: ["read","write"] for an unrestricted
	// token (stored as NULL), otherwise the restricted subset.
	Scopes []string `json:"scopes"`
	// TrustedWrite: the agent using this token may store knowledge without asking
	// the user first.
	TrustedWrite bool `json:"trusted_write"`
	// UseSecrets: the token's agent may send requests with the owner's stored
	// secrets through TK.
	UseSecrets bool `json:"use_secrets"`
}

// tokenColumns is what every token query returns, in tokenSummary's scan order.
const tokenColumns = `id::text, coalesce(label, ''), created_at, expires_at, last_used_at, revoked_at, scopes, trusted_write, use_secrets`

// tokensListHandler lists the caller's own tokens, newest first.
func tokensListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		rows, err := database.Pool().Query(r.Context(), `
			select `+tokenColumns+`
			from auth_admin.mcp_tokens
			where supabase_user_id = $1::uuid
			order by created_at desc
		`, principal.UserID)
		if err != nil {
			logger.Error("tokens query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer rows.Close()

		tokens := []tokenSummary{}
		for rows.Next() {
			var t tokenSummary
			var stored []string
			if err := rows.Scan(&t.ID, &t.Label, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt, &stored, &t.TrustedWrite, &t.UseSecrets); err != nil {
				logger.Error("tokens scan failed", "err", err)
				writeError(w, http.StatusInternalServerError, errInternal)
				return
			}
			t.Scopes = effectiveScopes(stored)
			tokens = append(tokens, t)
		}
		if err := rows.Err(); err != nil {
			logger.Error("tokens query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
	}
}

// tokenCreateBody is the JSON body for POST /api/v1/tokens.
type tokenCreateBody struct {
	Label string `json:"label"`
	// ExpiresInDays, when > 0, sets expires_at that many days out. Zero/absent
	// means no expiry — the token is valid until explicitly revoked.
	ExpiresInDays int `json:"expires_in_days"`
	// Scopes optionally restricts the token to read and/or write. Absent means
	// unrestricted. Setting a restriction is admin/supervisor only.
	Scopes []string `json:"scopes"`
	// TrustedWrite lets the token's agent store knowledge without asking.
	// Only from a web session: an agent must not mint itself such a token.
	TrustedWrite bool `json:"trusted_write"`
	// UseSecrets lets the token's agent use the owner's secrets. Only from a
	// web session, like TrustedWrite.
	UseSecrets bool `json:"use_secrets"`
}

// tokenCreateResponse carries the plaintext token — the ONLY time it is ever
// shown; only its hash is stored (internal/auth.HashToken).
type tokenCreateResponse struct {
	tokenSummary
	Token string `json:"token"`
}

// tokenCreateHandler mints a new PAT for the caller.
func tokenCreateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var body tokenCreateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}

		// A restricted token must not be able to mint a fresh, wider one.
		if principal.Scopes != nil {
			writeError(w, http.StatusForbidden, errTokenRestrictedCreate)
			return
		}
		if (body.TrustedWrite || body.UseSecrets) && principal.TokenID != "" {
			writeError(w, http.StatusForbidden, errTokenTrustedNeedsWeb)
			return
		}
		var storedScopes []string // nil = unrestricted
		if body.Scopes != nil {
			var scopeErr error
			storedScopes, scopeErr = normalizeScopes(body.Scopes)
			if scopeErr != nil {
				writeFailure(w, http.StatusBadRequest, scopeErr)
				return
			}
			if storedScopes != nil {
				mayRestrict, err := canManageTokenScopes(r.Context(), database, principal.ClaimsJSON)
				if err != nil {
					logger.Error("scope permission check failed", "err", err)
					writeError(w, http.StatusInternalServerError, errInternal)
					return
				}
				if !mayRestrict {
					writeError(w, http.StatusForbidden, errTokenRestrictForbidden)
					return
				}
			}
		}

		plaintext, hash, err := auth.GenerateToken()
		if err != nil {
			logger.Error("token generation failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		var expiresAt *time.Time
		if body.ExpiresInDays > 0 {
			t := time.Now().AddDate(0, 0, body.ExpiresInDays)
			expiresAt = &t
		}

		var t tokenSummary
		var stored []string
		err = poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			if err := tx.QueryRow(r.Context(), `
				insert into auth_admin.mcp_tokens (token_hash, supabase_user_id, label, expires_at, scopes, trusted_write, use_secrets)
				values ($1, $2::uuid, $3, $4, $5, $6, $7)
				returning `+tokenColumns+`
			`, hash, principal.UserID, body.Label, expiresAt, storedScopes, body.TrustedWrite, body.UseSecrets,
			).Scan(&t.ID, &t.Label, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt, &stored, &t.TrustedWrite, &t.UseSecrets); err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "token", t.ID, "create", tokenAuditDetail(t.Label, effectiveScopes(stored), t.ExpiresAt, t.TrustedWrite, t.UseSecrets))
		})
		if err != nil {
			logger.Error("token insert failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		t.Scopes = effectiveScopes(stored)
		writeJSON(w, http.StatusCreated, tokenCreateResponse{tokenSummary: t, Token: plaintext})
	}
}

// tokenUpdateBody is the JSON body for PATCH /api/v1/tokens/{id}. Either field may
// be left out; at least one must be sent.
type tokenUpdateBody struct {
	Scopes       []string `json:"scopes"`
	TrustedWrite *bool    `json:"trusted_write"`
	UseSecrets   *bool    `json:"use_secrets"`
}

// tokenUpdateHandler changes one of the caller's OWN active tokens. Scopes:
// admin/supervisor only, and never from a restricted token (it could otherwise
// re-grant itself write). trusted_write: any account for its own tokens, but
// only from a web session — a token must not be able to let itself save without
// asking. Same self-only WHERE clause as revoke, so another person's token id
// answers 404.
func tokenUpdateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		id := r.PathValue("id")

		var body tokenUpdateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		if body.Scopes == nil && body.TrustedWrite == nil && body.UseSecrets == nil {
			writeError(w, http.StatusBadRequest, errTokenUpdateEmpty)
			return
		}

		var stored []string
		if body.Scopes != nil {
			if principal.Scopes != nil {
				writeError(w, http.StatusForbidden, errTokenRestrictedScopes)
				return
			}
			var scopeErr error
			stored, scopeErr = normalizeScopes(body.Scopes)
			if scopeErr != nil {
				writeFailure(w, http.StatusBadRequest, scopeErr)
				return
			}
			mayManage, err := canManageTokenScopes(r.Context(), database, principal.ClaimsJSON)
			if err != nil {
				logger.Error("scope permission check failed", "err", err)
				writeError(w, http.StatusInternalServerError, errInternal)
				return
			}
			if !mayManage {
				writeError(w, http.StatusForbidden, errTokenScopeForbidden)
				return
			}
		}
		if (body.TrustedWrite != nil || body.UseSecrets != nil) && principal.TokenID != "" {
			writeError(w, http.StatusForbidden, errTokenTrustedNeedsWeb)
			return
		}

		var t tokenSummary
		var returned []string
		err := poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			if err := tx.QueryRow(r.Context(), `
				update auth_admin.mcp_tokens
				set scopes = case when $3 then $4 else scopes end,
				    trusted_write = coalesce($5, trusted_write),
				    use_secrets = coalesce($6, use_secrets)
				where id = $1::uuid and supabase_user_id = $2::uuid and revoked_at is null
				returning `+tokenColumns+`
			`, id, principal.UserID, body.Scopes != nil, stored, body.TrustedWrite, body.UseSecrets,
			).Scan(&t.ID, &t.Label, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt, &returned, &t.TrustedWrite, &t.UseSecrets); err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "token", t.ID, "update", tokenAuditDetail(t.Label, effectiveScopes(returned), t.ExpiresAt, t.TrustedWrite, t.UseSecrets))
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, errTokenNotFound)
			return
		}
		if err != nil {
			logger.Error("token update failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		t.Scopes = effectiveScopes(returned)
		writeJSON(w, http.StatusOK, t)
	}
}

// tokenDeleteHandler permanently removes one of the caller's OWN tokens — a
// harder, less reversible action than tokenRevokeHandler's soft revoke
// (which only sets revoked_at and keeps the row for the person's own record).
// Works regardless of the token's current status: active, expired or already
// revoked. Same self-only WHERE-clause pattern as revoke.
func tokenDeleteHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		id := r.PathValue("id")

		err := poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			var label string
			if err := tx.QueryRow(r.Context(), `
				delete from auth_admin.mcp_tokens where id = $1::uuid and supabase_user_id = $2::uuid
				returning coalesce(label, '')
			`, id, principal.UserID).Scan(&label); err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "token", id, "delete", map[string]any{"name": label})
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, errTokenNotFound)
			return
		}
		if err != nil {
			logger.Error("token delete failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// tokenRevokeHandler revokes one of the caller's OWN tokens — the WHERE
// clause's supabase_user_id check is what makes this self-only; a revoke
// naming another user's token id matches zero rows and answers 404, same as
// naming a token that doesn't exist at all (no confirmation either way of
// whose tokens exist).
func tokenRevokeHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		id := r.PathValue("id")

		err := poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			var label string
			if err := tx.QueryRow(r.Context(), `
				update auth_admin.mcp_tokens set revoked_at = now()
				where id = $1::uuid and supabase_user_id = $2::uuid and revoked_at is null
				returning coalesce(label, '')
			`, id, principal.UserID).Scan(&label); err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "token", id, "revoke", map[string]any{"name": label})
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, errTokenNotFound)
			return
		}
		if err != nil {
			logger.Error("token revoke failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// tokenAuditDetail is what the audit log keeps about a token: its label, what
// it may do and when it lapses — never the token itself.
func tokenAuditDetail(label string, scopes []string, expiresAt *time.Time, trustedWrite, useSecrets bool) map[string]any {
	d := map[string]any{"name": label, "scopes": scopes, "trusted_write": trustedWrite, "use_secrets": useSecrets}
	if expiresAt != nil {
		d["expires_at"] = expiresAt.UTC().Format(time.RFC3339)
	}
	return d
}
