// Admin user management: list every profile, provision a new person (a
// GoTrue account + a public.profiles row), edit an existing one's role/name,
// and delete one (ticket #7 — detaches their documents, never deletes them;
// see migrations/0010_user_deletion.sql). A person's access flows through their
// group memberships (a group is attached to the departments it may see);
// a new user must be given at least one group.
// Attaching groups to departments is a separate
// screen, not part of user creation.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
)

// adminUser is one row of the user list. Login is derived from the GoTrue
// email (login.go's emailToLogin) — the email itself, with its fixed
// pseudo-domain, is an implementation detail nobody but GoTrue needs to see.
// GroupIDs/Names is every group this person belongs to — a person may belong
// to more than one, and their access flows through those groups.
type adminUser struct {
	UserID             string   `json:"user_id"`
	Login              string   `json:"login"`
	DisplayName        string   `json:"display_name"`
	FirstName          string   `json:"first_name"`
	LastName           string   `json:"last_name"`
	Role               string   `json:"role"`
	GroupIDs           []string `json:"group_ids"`
	GroupNames         []string `json:"group_names"`
	MustChangePassword bool     `json:"must_change_password"`
}

// errUnknownGroup is returned when a group_id does not reference an existing
// group.
var errUnknownGroup = errors.New("every group_id must reference an existing group")

// errOwnRoleChange is returned when a caller tries to change their own role.
var errOwnRoleChange = errors.New("a user cannot change their own role")

// hasNonEmpty reports whether ids holds at least one non-blank entry — used to
// enforce the "a new user needs at least one group" rule without tripping on a
// list that is technically non-empty but holds only "".
func hasNonEmpty(ids []string) bool {
	for _, id := range ids {
		if strings.TrimSpace(id) != "" {
			return true
		}
	}
	return false
}

// setGroups makes userID's group memberships match exactly groupIDs: the ones
// not listed are removed and the missing ones added, and a membership that stays
// is left alone — it keeps its date ("member since") and no audit event is
// written for it. A person may belong to any number of groups. Runs inside the
// caller's tx; admin RLS allows the writes. The "at least one group" rule is
// enforced by the create handler, not here, so this stays reusable for edits
// (which may legitimately set any number).
func setGroups(ctx context.Context, tx pgx.Tx, userID string, groupIDs []string) error {
	seen := make(map[string]bool, len(groupIDs))
	unique := make([]string, 0, len(groupIDs))
	for _, id := range groupIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}

	if len(unique) > 0 {
		var validCount int
		if err := tx.QueryRow(ctx,
			`select count(*) from public.groups where id = any($1::uuid[])`,
			unique,
		).Scan(&validCount); err != nil {
			return err
		}
		if validCount != len(unique) {
			return errUnknownGroup
		}
	}

	if _, err := tx.Exec(ctx, `
		delete from public.memberships where user_id = $1::uuid and not (group_id = any($2::uuid[]))
	`, userID, unique); err != nil {
		return err
	}
	for _, id := range unique {
		if _, err := tx.Exec(ctx, `
			insert into public.memberships (user_id, group_id) values ($1::uuid, $2::uuid)
			on conflict (user_id, group_id) do nothing
		`, userID, id); err != nil {
			return err
		}
	}
	return nil
}

// userSelect selects a profile row plus every group membership, aggregated
// into two parallel arrays, shared by the list, create and update handlers so
// their JSON shape stays identical.
const userSelect = `
	select p.user_id::text, coalesce(p.email, ''), coalesce(p.display_name, ''),
	       coalesce(p.first_name, ''), coalesce(p.last_name, ''), p.role,
	       coalesce(gm.ids, '{}'::text[]), coalesce(gm.names, '{}'::text[]), p.must_change_password
	from public.profiles p
	left join lateral (
	  select array_agg(g.id::text order by g.name) as ids, array_agg(g.name order by g.name) as names
	  from public.memberships m
	  join public.groups g on g.id = m.group_id
	  where m.user_id = p.user_id
	) gm on true
`

// scanUser reads one userSelect row, deriving Login from the raw email.
func scanUser(row pgx.Row) (adminUser, error) {
	var u adminUser
	var email string
	err := row.Scan(&u.UserID, &email, &u.DisplayName, &u.FirstName, &u.LastName, &u.Role,
		&u.GroupIDs, &u.GroupNames, &u.MustChangePassword)
	u.Login = emailToLogin(email)
	return u, err
}

// usersListHandler lists every profile — visible to admins only
// (profiles_read_self_or_admin already restricts a non-admin to their own
// row, so this naturally degrades to "just me" rather than erroring for
// them; the frontend only offers this screen to admins in the first place).
func usersListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		// []adminUser{}, not `var users []adminUser` — a nil slice marshals to
		// JSON `null`, and zero users is an ordinary result, not a case to
		// special-case away (see admin_memberships.go for where this bit).
		users := []adminUser{}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			rows, err := tx.Query(r.Context(), userSelect+` order by coalesce(p.email, '')`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				u, err := scanUser(rows)
				if err != nil {
					return err
				}
				users = append(users, u)
			}
			return rows.Err()
		})
		if err != nil {
			logger.Error("users query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": users})
	}
}

// userCreateBody is the JSON body for POST /api/v1/users. Login is the short
// name the person will actually type to sign in (login.go turns it into the
// GoTrue email); GroupIDs must name at least one group
// and may name more than one.
type userCreateBody struct {
	Login       string   `json:"login"`
	Password    string   `json:"password"`
	DisplayName string   `json:"display_name"`
	FirstName   string   `json:"first_name"`
	LastName    string   `json:"last_name"`
	Role        string   `json:"role"`
	GroupIDs    []string `json:"group_ids"`
}

// usersCreateHandler provisions a new person over userService.Create: the admin
// check and every refusal come before the GoTrue account exists.
func usersCreateHandler(svc userService, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var body userCreateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		if !validIDs(body.GroupIDs...) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}
		u, err := svc.Create(r.Context(), principal.ClaimsJSON, userDraft{
			Login: body.Login, Password: body.Password, DisplayName: body.DisplayName,
			FirstName: body.FirstName, LastName: body.LastName, Role: body.Role, GroupIDs: body.GroupIDs,
			// The admin chose and knows this password: the person replaces it at the first
			// sign-in, as after a reset, a bootstrap and an MCP create_user.
			MustChangePassword: true,
		})
		var orphan *orphanedAccountError
		switch {
		case errors.Is(err, errUserLoginInvalid):
			writeError(w, http.StatusBadRequest, errLoginNameInvalid)
		case errors.Is(err, errUserPasswordMissing):
			writeError(w, http.StatusBadRequest, errPasswordRequired)
		case errors.Is(err, errUserRoleInvalid):
			writeError(w, http.StatusBadRequest, errRoleInvalid)
		case errors.Is(err, errUserGroupMissing):
			writeError(w, http.StatusBadRequest, errGroupRequired)
		case errors.Is(err, errUserGroupsNotAllowed):
			writeError(w, http.StatusBadRequest, errGroupsNotAllowed)
		case errors.Is(err, errUnknownGroup):
			writeError(w, http.StatusBadRequest, errGroupUnknown)
		case errors.Is(err, errUserNotAdmin):
			writeError(w, http.StatusForbidden, errAdminOnly)
		case errors.Is(err, gotrue.ErrUserExists):
			writeError(w, http.StatusConflict, errUserExists)
		case errors.As(err, &orphan):
			logger.Error("profile insert failed after gotrue user was created", "user_id", u.UserID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		case err != nil:
			logger.Error("user create failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			writeJSON(w, http.StatusCreated, u)
		}
	}
}

// userUpdateBody is the JSON body for PATCH /api/v1/users/{id}. All fields
// are required (not a partial patch) — simpler than optional-field semantics
// for a form that always submits the whole record. Login/password are not
// editable here — see usersResetPasswordHandler for password changes.
type userUpdateBody struct {
	DisplayName string   `json:"display_name"`
	FirstName   string   `json:"first_name"`
	LastName    string   `json:"last_name"`
	Role        string   `json:"role"`
	GroupIDs    []string `json:"group_ids"`
}

// userUpdateHandler edits an existing user's role/name/groups — admin only
// (profiles_update_admin), over userService.Update.
func userUpdateHandler(svc userService, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		var body userUpdateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		if !validIDs(body.GroupIDs...) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}
		u, err := svc.Update(r.Context(), principal.ClaimsJSON, principal.UserID, r.PathValue("id"), userDraft{
			DisplayName: body.DisplayName, FirstName: body.FirstName, LastName: body.LastName,
			Role: body.Role, GroupIDs: body.GroupIDs,
		})
		switch {
		case errors.Is(err, errUserRoleInvalid):
			writeError(w, http.StatusBadRequest, errRoleInvalid)
		case errors.Is(err, errUserGroupsNotAllowed):
			writeError(w, http.StatusBadRequest, errGroupsNotAllowed)
		case errors.Is(err, errUserMissing):
			writeError(w, http.StatusNotFound, errUserNotFound)
		case errors.Is(err, errUnknownGroup):
			writeError(w, http.StatusBadRequest, errGroupUnknown)
		case errors.Is(err, errOwnRoleChange):
			writeError(w, http.StatusBadRequest, errCannotChangeOwnRole)
		case errors.Is(err, errUserNotAdmin):
			writeError(w, http.StatusForbidden, errAdminOnly)
		case err != nil:
			logger.Error("user update failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			writeJSON(w, http.StatusOK, u)
		}
	}
}

// revokePATs revokes every still-active personal access token of userID and
// records it in the audit log. It runs on the privileged pool because
// auth_admin.mcp_tokens admits no other role; the caller has already been
// checked as admin.
func revokePATs(ctx context.Context, database *db.DB, adminClaimsJSON, userID string) error {
	return poolTx(ctx, database.Pool(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`update auth_admin.mcp_tokens set revoked_at = now() where supabase_user_id = $1::uuid and revoked_at is null`, userID)
		if err != nil {
			return err
		}
		return auditEventAs(ctx, tx, adminClaimsJSON, "user", userID, "revoke", map[string]any{"tokens": tag.RowsAffected(), "reason": "password_reset"})
	})
}

// revokeSessions ends every GoTrue session of userID. GoTrue has no admin route
// for it, so a short-lived token for the account (signed with the shared JWT
// secret, no session id) is presented to its global logout.
func revokeSessions(ctx context.Context, gt *gotrue.Client, jwtSecret, jwtIssuer, userID string) error {
	token, _, err := auth.NewSigner(jwtSecret, jwtIssuer, time.Minute).Mint(userID)
	if err != nil {
		return err
	}
	return gt.RevokeAllSessions(ctx, token)
}

// usersResetPasswordHandler generates a new password for userID and sets
// must_change_password so they are forced to replace it on their very next
// login (App.tsx's gate, cleared by knowledge.clear_must_change_password —
// migration 0012). There is no "forgot password" email flow in this
// slice — the app sends no mail — so the generated password is returned
// once, for the admin to hand over directly, the same "shown once" contract
// as tokenCreateHandler's plaintext PAT. Admin-only; unlike delete, an admin
// resetting their OWN password is allowed (merely inconvenient, not unsafe).
func usersResetPasswordHandler(database *db.DB, authr *auth.Authenticator, gt *gotrue.Client, jwtSecret, jwtIssuer string, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		userID := r.PathValue("id")

		isAdmin, err := callerIsAdmin(r.Context(), database, principal.ClaimsJSON)
		if err != nil {
			logger.Error("admin check failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !isAdmin {
			writeError(w, http.StatusForbidden, errAdminOnly)
			return
		}

		newPassword, err := auth.GeneratePassword()
		if err != nil {
			logger.Error("password generation failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		serviceToken, err := auth.MintServiceRoleToken(jwtSecret, jwtIssuer)
		if err != nil {
			logger.Error("service_role mint failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if err := gt.AdminSetPassword(r.Context(), serviceToken, userID, newPassword); err != nil {
			if errors.Is(err, gotrue.ErrUserNotFound) {
				writeError(w, http.StatusNotFound, errUserNotFound)
				return
			}
			logger.Error("gotrue admin set password failed", "user_id", userID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		err = database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			var name string
			if err := tx.QueryRow(r.Context(),
				`update public.profiles set must_change_password = true where user_id = $1::uuid returning coalesce(display_name, '')`, userID).Scan(&name); err != nil {
				return err
			}
			return auditEvent(r.Context(), tx, "user", userID, "password_reset", map[string]any{"name": name})
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			writeError(w, http.StatusNotFound, errUserNotFound)
			return
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errAdminOnly)
			return
		case err != nil:
			// The GoTrue password is already changed at this point — a real but
			// rare inconsistency (logged for manual reconciliation; the person
			// can still sign in with the new password, just without the forced
			// change flag set).
			logger.Error("must_change_password flag update failed after gotrue reset", "user_id", userID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		// The old password may have been known to someone else: whatever it opened
		// (agent tokens, signed-in browsers) must stop working with it. The password
		// is already changed, so a failure here is reported to the admin in the
		// response instead of withholding the new password.
		tokensRevoked, sessionsRevoked := true, true
		if err := revokePATs(r.Context(), database, principal.ClaimsJSON, userID); err != nil {
			logger.Error("revoking tokens after password reset failed", "user_id", userID, "err", err)
			tokensRevoked = false
		}
		if err := revokeSessions(r.Context(), gt, jwtSecret, jwtIssuer, userID); err != nil {
			logger.Error("revoking sessions after password reset failed", "user_id", userID, "err", err)
			sessionsRevoked = false
		}
		if err := authr.EndSessions(r.Context(), userID); err != nil {
			logger.Error("ending web sessions after password reset failed", "user_id", userID, "err", err)
			sessionsRevoked = false
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"password":         newPassword,
			"tokens_revoked":   tokensRevoked,
			"sessions_revoked": sessionsRevoked,
		})
	}
}

// usersDeleteHandler removes a person entirely over userService.Delete.
// Admin-only, and an admin may not delete themselves.
func usersDeleteHandler(svc userService, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		userID := r.PathValue("id")
		_, err := svc.Delete(r.Context(), principal.ClaimsJSON, principal.UserID, userID)
		var lost *auditLostError
		switch {
		case errors.Is(err, errUserSelfDelete):
			writeError(w, http.StatusBadRequest, errCannotDeleteSelf)
		case errors.Is(err, errUserNotAdmin):
			writeError(w, http.StatusForbidden, errAdminOnly)
		case errors.Is(err, errUserMissing):
			writeError(w, http.StatusNotFound, errUserNotFound)
		case errors.As(err, &lost):
			logger.Error("audit write for deleted user failed", "user_id", userID, "err", err)
			w.WriteHeader(http.StatusNoContent)
		case err != nil:
			logger.Error("user delete failed", "user_id", userID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// deriveDisplayName falls back to "First Last" when no explicit display name was
// given, so a caller (e.g. an agent) that only sends first/last still gets a
// sensible display name.
func deriveDisplayName(displayName, first, last string) string {
	if d := strings.TrimSpace(displayName); d != "" {
		return d
	}
	return strings.TrimSpace(strings.TrimSpace(first) + " " + strings.TrimSpace(last))
}

// validRole reports whether s is one of the four account roles. An empty string
// is accepted at creation time (it defaults to user2 there) but not on update.
func validRole(s string) bool {
	switch s {
	case "", "admin", "supervisor", "user1", "user2":
		return true
	default:
		return false
	}
}

// callerIsAdmin reads knowledge.is_admin() under the caller's own RLS
// context — used where a check is needed BEFORE a non-transactional side
// effect (here, creating the GoTrue account) that RLS itself cannot gate.
func callerIsAdmin(ctx context.Context, database *db.DB, claimsJSON string) (bool, error) {
	var isAdmin bool
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select knowledge.is_admin()`).Scan(&isAdmin)
	})
	return isAdmin, err
}

// callerCanSeeAll reads knowledge.can_see_all() (admin and supervisor) under
// the caller's own RLS context. It gates the read-only operator views — audit
// log, statistics, security alerts, system overview, backup status — that
// migration 0007 promised the supervisor; everything that changes accounts,
// settings or backups stays behind callerIsAdmin.
func callerCanSeeAll(ctx context.Context, database *db.DB, claimsJSON string) (bool, error) {
	var ok bool
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select knowledge.can_see_all()`).Scan(&ok)
	})
	return ok, err
}

// userAuditDetail is what the audit log keeps about an account: who it is and
// what it may do — never a password.
func userAuditDetail(u adminUser) map[string]any {
	d := map[string]any{"name": u.DisplayName, "login": u.Login, "role": u.Role}
	if len(u.GroupNames) > 0 {
		d["groups"] = u.GroupNames
	}
	return d
}
