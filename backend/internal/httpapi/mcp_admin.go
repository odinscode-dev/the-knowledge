package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// mcpAdminAdapter implements mcp.Administrator on the same userService and
// updateSettings the REST endpoints use, so the rules and the audit events are
// identical. It never sets, reads or returns a password.
type mcpAdminAdapter struct {
	db     *db.DB
	users  userService
	logger *slog.Logger
}

// claimsSubject is the acting account's id from the request's JWT claims.
func claimsSubject(claimsJSON string) string {
	var c struct {
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal([]byte(claimsJSON), &c)
	return c.Sub
}

func userInfoOf(u adminUser) mcp.UserInfo {
	groups := u.GroupNames
	if groups == nil {
		groups = []string{}
	}
	return mcp.UserInfo{Login: u.Login, DisplayName: u.DisplayName, Role: u.Role, Groups: groups}
}

// resolveGroupIDs turns group names or ids into ids.
func (a mcpAdminAdapter) resolveGroupIDs(ctx context.Context, claimsJSON string, refs []string) ([]string, error) {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		id, err := resolveGroup(ctx, a.db, claimsJSON, ref)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// userError words the outcomes of the account operations for the model; anything
// unexpected is logged and reported generally.
func (a mcpAdminAdapter) userError(what string, err error) error {
	var orphan *orphanedAccountError
	var lost *auditLostError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errUserNotAdmin):
		return mcp.ErrAdministratorForbidden
	case errors.Is(err, errUserLoginInvalid), errors.Is(err, errUserRoleInvalid), errors.Is(err, errUserGroupMissing), errors.Is(err, errUserGroupsNotAllowed),
		errors.Is(err, errUserMissing), errors.Is(err, errUserSelfDelete):
		return err
	case errors.Is(err, errUnknownGroup):
		return errors.New("every group must be an existing group (list_groups)")
	case errors.Is(err, errOwnRoleChange):
		return errors.New("nobody changes their own role: ask another admin")
	case errors.Is(err, gotrue.ErrUserExists):
		return errors.New("an account with this login already exists")
	case errors.As(err, &orphan):
		a.logger.Error("profile insert failed after gotrue user was created", "err", err)
		return errors.New("the account was created but incompletely: ask an admin to check it in the web interface")
	case errors.As(err, &lost):
		a.logger.Error("audit write failed after "+what, "err", err)
		return nil
	}
	var unknownUser unknownUserError
	var unknownGroup unknownGroupError
	if errors.As(err, &unknownUser) || errors.As(err, &unknownGroup) {
		return err
	}
	a.logger.Error(what+" failed", "err", err)
	return errors.New("internal error while managing the account")
}

func (a mcpAdminAdapter) CreateUser(ctx context.Context, claimsJSON string, in mcp.NewUser) (mcp.UserInfo, error) {
	groupIDs, err := a.resolveGroupIDs(ctx, claimsJSON, in.Groups)
	if err != nil {
		return mcp.UserInfo{}, a.userError("create_user", err)
	}
	// The account gets a random password nobody sees; an admin sets the real
	// first one in the web interface, and it must be changed at first sign-in.
	password, err := auth.GeneratePassword()
	if err != nil {
		return mcp.UserInfo{}, a.userError("create_user", err)
	}
	u, err := a.users.Create(ctx, claimsJSON, userDraft{
		Login: in.Login, Password: password, DisplayName: in.DisplayName,
		FirstName: in.FirstName, LastName: in.LastName, Role: in.Role,
		GroupIDs: groupIDs, MustChangePassword: true,
	})
	if err != nil {
		return mcp.UserInfo{}, a.userError("create_user", err)
	}
	return userInfoOf(u), nil
}

func (a mcpAdminAdapter) UpdateUser(ctx context.Context, claimsJSON, userRef string, in mcp.UserChange) (mcp.UserInfo, error) {
	if err := a.users.requireAdmin(ctx, claimsJSON); err != nil {
		return mcp.UserInfo{}, a.userError("update_user", err)
	}
	userID, err := resolveUser(ctx, a.db, claimsJSON, userRef)
	if err != nil {
		return mcp.UserInfo{}, a.userError("update_user", err)
	}
	// The update writes the whole record, so start from what is there.
	var cur adminUser
	if err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var scanErr error
		cur, scanErr = scanUser(tx.QueryRow(ctx, userSelect+` where p.user_id = $1::uuid`, userID))
		return scanErr
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return mcp.UserInfo{}, a.userError("update_user", errUserMissing)
		}
		return mcp.UserInfo{}, a.userError("update_user", err)
	}
	draft := userDraft{
		DisplayName: cur.DisplayName, FirstName: cur.FirstName, LastName: cur.LastName,
		Role: cur.Role, GroupIDs: cur.GroupIDs,
	}
	if in.DisplayName != nil {
		draft.DisplayName = *in.DisplayName
	}
	if in.FirstName != nil {
		draft.FirstName = *in.FirstName
	}
	if in.LastName != nil {
		draft.LastName = *in.LastName
	}
	if in.Role != nil {
		draft.Role = *in.Role
	}
	if in.Groups != nil {
		if draft.GroupIDs, err = a.resolveGroupIDs(ctx, claimsJSON, *in.Groups); err != nil {
			return mcp.UserInfo{}, a.userError("update_user", err)
		}
	}
	if in.Groups == nil && !roleTakesGroups(draft.Role) {
		// Promoted to admin or supervisor: the groups they had mean nothing now.
		draft.GroupIDs = nil
	}
	u, err := a.users.Update(ctx, claimsJSON, claimsSubject(claimsJSON), userID, draft)
	if err != nil {
		return mcp.UserInfo{}, a.userError("update_user", err)
	}
	return userInfoOf(u), nil
}

func (a mcpAdminAdapter) DeleteUser(ctx context.Context, claimsJSON, userRef string) (mcp.UserInfo, error) {
	if err := a.users.requireAdmin(ctx, claimsJSON); err != nil {
		return mcp.UserInfo{}, a.userError("delete_user", err)
	}
	userID, err := resolveUser(ctx, a.db, claimsJSON, userRef)
	if err != nil {
		return mcp.UserInfo{}, a.userError("delete_user", err)
	}
	u, err := a.users.Delete(ctx, claimsJSON, claimsSubject(claimsJSON), userID)
	if err := a.userError("delete_user", err); err != nil {
		return mcp.UserInfo{}, err
	}
	return userInfoOf(u), nil
}

func (a mcpAdminAdapter) UpdateSettings(ctx context.Context, claimsJSON string, in mcp.SettingsChange) (any, error) {
	s, err := updateSettings(ctx, a.db, claimsJSON, settingsUpdateBody{
		ApprovalRequired: in.ApprovalRequired, CompanyName: in.CompanyName, DefaultLanguage: in.DefaultLanguage, TrashRetentionDays: in.TrashRetentionDays,
		BackupAt: in.BackupAt, BackupTimezone: in.BackupTimezone,
		CuratorEnabled: in.CuratorEnabled, CuratorIntervalHours: in.CuratorIntervalHours,
	})
	var tooLong settingsTooLongError
	switch {
	case errors.Is(err, errSettingsNotAdmin):
		return nil, mcp.ErrAdministratorForbidden
	case errors.As(err, &tooLong):
		return nil, errors.New("the company name is too long")
	case errors.Is(err, errSettingsRetention):
		return nil, errors.New("trash_retention_days must be between 0 and 3650")
	case errors.Is(err, errSettingsBackup):
		return nil, fmt.Errorf("backup time not usable: %w", err)
	case errors.Is(err, errSettingsCuratorInterval):
		return nil, errors.New("curator_interval_hours must be between 1 and 168")
	case errors.Is(err, errSettingsLanguage):
		return nil, errors.New("default_language must be one of de, en, es")
	case err != nil:
		a.logger.Error("update_settings failed", "err", err)
		return nil, errors.New("internal error while changing the settings")
	}
	return s, nil
}
