package httpapi

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
)

// userService performs the account operations the REST endpoints and the MCP
// tools share, so both apply the same rules in the same order and write the same
// audit events. Admin only, decided by knowledge.is_admin() explicitly
// before anything with a side effect outside this database (the GoTrue account).
type userService struct {
	db        *db.DB
	gt        *gotrue.Client
	jwtSecret string
	jwtIssuer string
}

// The outcomes of the account operations, for the callers to word.
var (
	errUserLoginInvalid     = errors.New("login must not be empty and must not contain '@' or whitespace")
	errUserPasswordMissing  = errors.New("a password is required")
	errUserRoleInvalid      = errors.New("role must be admin, supervisor, user1 or user2")
	errUserGroupMissing     = errors.New("at least one group is required")
	errUserGroupsNotAllowed = errors.New("admin and supervisor accounts see every group and take no group assignment")
	errUserNotAdmin         = errors.New("only an admin may manage accounts")
	errUserMissing          = errors.New("no such user")
	errUserSelfDelete       = errors.New("an account cannot delete itself")
)

// userDraft is what create and update take. Update ignores Login and Password.
type userDraft struct {
	Login       string
	Password    string
	DisplayName string
	FirstName   string
	LastName    string
	Role        string
	GroupIDs    []string
	// MustChangePassword forces a new password at the first sign-in.
	MustChangePassword bool
}

// roleTakesGroups reports whether a role's access flows through groups. Admin and
// supervisor read everything (knowledge.can_see_all), so a membership means nothing
// for them and the database refuses one (memberships_insert, migration 0023).
func roleTakesGroups(role string) bool { return role == "user1" || role == "user2" }

// checkGroupsForRole applies that rule to a draft: a person who sees through
// groups needs at least one, an admin or supervisor must not be given any.
func checkGroupsForRole(role string, groupIDs []string) error {
	switch {
	case roleTakesGroups(role) && !hasNonEmpty(groupIDs):
		return errUserGroupMissing
	case !roleTakesGroups(role) && hasNonEmpty(groupIDs):
		return errUserGroupsNotAllowed
	}
	return nil
}

func (s userService) requireAdmin(ctx context.Context, claimsJSON string) error {
	isAdmin, err := callerIsAdmin(ctx, s.db, claimsJSON)
	if err != nil {
		return err
	}
	if !isAdmin {
		return errUserNotAdmin
	}
	return nil
}

// groupsExist reports whether every id names an existing group.
func (s userService) groupsExist(ctx context.Context, claimsJSON string, ids []string) (bool, error) {
	unique := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			unique[id] = true
		}
	}
	var n int
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		keys := make([]string, 0, len(unique))
		for id := range unique {
			keys = append(keys, id)
		}
		return tx.QueryRow(ctx, `select count(*) from public.groups where id = any($1::uuid[])`, keys).Scan(&n)
	})
	return n == len(unique), err
}

// Create provisions a person: a GoTrue account (pre-confirmed) followed by the
// profile row and the group memberships, audited. Two systems, not one
// transaction — auth.users belongs to GoTrue — so everything that can be
// refused is checked before the GoTrue account exists.
func (s userService) Create(ctx context.Context, claimsJSON string, in userDraft) (adminUser, error) {
	login, err := normalizeLogin(in.Login)
	if err != nil {
		return adminUser{}, errUserLoginInvalid
	}
	if in.Password == "" {
		return adminUser{}, errUserPasswordMissing
	}
	if !validRole(in.Role) {
		return adminUser{}, errUserRoleInvalid
	}
	// a user who sees through groups must be given at
	// least one; an admin or supervisor takes none.
	role := in.Role
	if role == "" {
		role = "user2"
	}
	if err := checkGroupsForRole(role, in.GroupIDs); err != nil {
		return adminUser{}, err
	}
	if err := s.requireAdmin(ctx, claimsJSON); err != nil {
		return adminUser{}, err
	}
	if ok, err := s.groupsExist(ctx, claimsJSON, in.GroupIDs); err != nil {
		return adminUser{}, err
	} else if !ok {
		return adminUser{}, errUnknownGroup
	}

	serviceToken, err := auth.MintServiceRoleToken(s.jwtSecret, s.jwtIssuer)
	if err != nil {
		return adminUser{}, err
	}
	email := loginToEmail(login)
	userID, err := s.gt.AdminCreateUser(ctx, serviceToken, email, in.Password)
	if err != nil {
		return adminUser{}, err
	}

	displayName := deriveDisplayName(in.DisplayName, in.FirstName, in.LastName)
	var u adminUser
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			insert into public.profiles (user_id, email, display_name, first_name, last_name, role, must_change_password)
			values ($1::uuid, $2, $3, $4, $5, $6, $7)
		`, userID, email, displayName, in.FirstName, in.LastName, role, in.MustChangePassword); err != nil {
			return err
		}
		if err := setGroups(ctx, tx, userID, in.GroupIDs); err != nil {
			return err
		}
		var scanErr error
		u, scanErr = scanUser(tx.QueryRow(ctx, userSelect+` where p.user_id = $1::uuid`, userID))
		if scanErr != nil {
			return scanErr
		}
		return auditEvent(ctx, tx, "user", userID, "create", userAuditDetail(u))
	})
	if err != nil {
		// The GoTrue account now exists without a profile row. Take it away again:
		// left behind, the login stays taken and every
		// retry answers "already exists". Only when that fails too is the account
		// orphaned for real, and the caller logs it with the id to reconcile by hand.
		if delErr := s.gt.AdminDeleteUser(ctx, serviceToken, userID); delErr != nil && !errors.Is(delErr, gotrue.ErrUserNotFound) {
			return adminUser{UserID: userID}, &orphanedAccountError{err: errors.Join(err, delErr)}
		}
		return adminUser{}, err
	}
	return u, nil
}

// orphanedAccountError says the GoTrue account was created but the profile was
// not; UserID of the returned adminUser names it.
type orphanedAccountError struct{ err error }

func (e *orphanedAccountError) Error() string { return "profile insert failed: " + e.err.Error() }
func (e *orphanedAccountError) Unwrap() error { return e.err }

// Update replaces a user's names, role and groups (the whole record) — audited as
// role_change when the role moved, as update otherwise. Nobody changes their own
// role: the last admin could lock the administration out for good.
func (s userService) Update(ctx context.Context, claimsJSON, callerID, userID string, in userDraft) (adminUser, error) {
	if in.Role == "" || !validRole(in.Role) {
		return adminUser{}, errUserRoleInvalid
	}
	// An admin or supervisor takes no group. Update replaces the whole
	// record, so an empty list also clears the memberships of someone promoted.
	if !roleTakesGroups(in.Role) && hasNonEmpty(in.GroupIDs) {
		return adminUser{}, errUserGroupsNotAllowed
	}
	var u adminUser
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var oldRole string
		if err := tx.QueryRow(ctx,
			`select role from public.profiles where user_id = $1::uuid for update`, userID).Scan(&oldRole); err != nil {
			return err
		}
		if userID == callerID && oldRole != in.Role {
			return errOwnRoleChange
		}
		tag, err := tx.Exec(ctx, `
			update public.profiles
			set display_name = $1, first_name = $2, last_name = $3, role = $4
			where user_id = $5::uuid
		`, deriveDisplayName(in.DisplayName, in.FirstName, in.LastName), in.FirstName, in.LastName, in.Role, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if err := setGroups(ctx, tx, userID, in.GroupIDs); err != nil {
			return err
		}
		var scanErr error
		u, scanErr = scanUser(tx.QueryRow(ctx, userSelect+` where p.user_id = $1::uuid`, userID))
		if scanErr != nil {
			return scanErr
		}
		action, detail := "update", userAuditDetail(u)
		if oldRole != in.Role {
			action = "role_change"
			detail["from_role"], detail["to_role"] = oldRole, in.Role
		}
		return auditEvent(ctx, tx, "user", userID, action, detail)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return adminUser{}, errUserMissing
	case isRLSDenied(err):
		return adminUser{}, errUserNotAdmin
	}
	return u, err
}

// Delete removes a person entirely: the GoTrue account and, by cascade, profile
// and memberships. Documents they created stay (owner_user_id is detached,
// migration 0010): Knowledge holds company knowledge, not a personal store.
// Returns what was known about the person, for the audit trail and the answer.
func (s userService) Delete(ctx context.Context, claimsJSON, callerID, userID string) (adminUser, error) {
	if userID == callerID {
		return adminUser{}, errUserSelfDelete
	}
	if err := s.requireAdmin(ctx, claimsJSON); err != nil {
		return adminUser{}, err
	}
	serviceToken, err := auth.MintServiceRoleToken(s.jwtSecret, s.jwtIssuer)
	if err != nil {
		return adminUser{}, err
	}
	// The profile goes with the account (cascade), so what the log needs to say
	// about the person is read now.
	var gone adminUser
	_ = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var scanErr error
		gone, scanErr = scanUser(tx.QueryRow(ctx, userSelect+` where p.user_id = $1::uuid`, userID))
		return scanErr
	})
	if err := s.gt.AdminDeleteUser(ctx, serviceToken, userID); err != nil {
		if errors.Is(err, gotrue.ErrUserNotFound) {
			return adminUser{}, errUserMissing
		}
		return adminUser{}, err
	}
	// The account is gone; a failed log write cannot undo that, so the caller
	// is told (auditErr) instead of the deletion failing.
	auditErr := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return auditEvent(ctx, tx, "user", userID, "delete", userAuditDetail(gone))
	})
	if auditErr != nil {
		return gone, &auditLostError{err: auditErr}
	}
	return gone, nil
}

// auditLostError: the operation succeeded but its audit row could not be written.
type auditLostError struct{ err error }

func (e *auditLostError) Error() string { return "audit write failed: " + e.err.Error() }
func (e *auditLostError) Unwrap() error { return e.err }
