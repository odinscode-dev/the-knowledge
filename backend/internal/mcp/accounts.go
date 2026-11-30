package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	createUserToolName     = "create_user"
	updateUserToolName     = "update_user"
	deleteUserToolName     = "delete_user"
	updateSettingsToolName = "update_settings"
)

// ErrAdministratorForbidden is what an Administrator returns for a caller who is
// not an admin — surfaced verbatim.
var ErrAdministratorForbidden = errors.New("only an administrator may do this")

// NewUser is what create_user collects. There is no password: an account made
// here cannot be signed into until an admin sets its first password in the web
// interface.
type NewUser struct {
	Login       string
	DisplayName string
	FirstName   string
	LastName    string
	Role        string
	Groups      []string
}

// UserChange is what update_user changes; a nil field stays as it is.
type UserChange struct {
	DisplayName *string
	FirstName   *string
	LastName    *string
	Role        *string
	Groups      *[]string
}

// SettingsChange is what update_settings changes; a nil field stays as it is.
type SettingsChange struct {
	ApprovalRequired     *bool
	CompanyName          *string
	DefaultLanguage      *string
	TrashRetentionDays   *int
	BackupAt             *string
	BackupTimezone       *string
	CuratorEnabled       *bool
	CuratorIntervalHours *int
}

// Administrator is the admin-only account and settings management the web
// interface gives an admin — deliberately without everything that could
// hand out lasting access or leak a secret: no password is ever set, read or
// reset, no token is created or given a scope, backup credentials stay out, and
// nobody changes their own role. Every method is audited by the operation itself.
type Administrator interface {
	CreateUser(ctx context.Context, claimsJSON string, in NewUser) (UserInfo, error)
	UpdateUser(ctx context.Context, claimsJSON, userRef string, in UserChange) (UserInfo, error)
	DeleteUser(ctx context.Context, claimsJSON, userRef string) (UserInfo, error)
	UpdateSettings(ctx context.Context, claimsJSON string, in SettingsChange) (any, error)
}

// SetAdministrator adds the account and settings tools to the server.
func (s *Server) SetAdministrator(a Administrator) { s.admin = a }

var roleEnum = []string{"admin", "supervisor", "user1", "user2"}

func adminToolDefinitions() []any {
	stringArr := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	return []any{
		map[string]any{
			"name":  createUserToolName,
			"title": "Create a user",
			"description": "ADMIN ONLY. Creates an account. user1 and user2 are put into at least one group (their access flows only through groups; group names or ids from list_groups); admin and supervisor see everything and take NO group. " +
				"You cannot set a password, and nobody can sign in with this account yet: an admin gives it its first password in the web interface (Users → reset password), the person then chooses their own. Tell the user that. " +
				"Roles: admin (everything), supervisor (all knowledge and groups, no account management), user1 (can propose departments and manage groups they belong to), user2 (reads and writes within their groups). Default user2 — give a higher role only when the user asked for it. " +
				"Ask the user to confirm login, name, role and groups before creating. Written to the audit log.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"login"},
				"properties": map[string]any{
					"login":        map[string]any{"type": "string", "description": "The short name the person signs in with: no @ and no spaces."},
					"display_name": map[string]any{"type": "string", "description": "Optional. How the person is shown; default first and last name."},
					"first_name":   map[string]any{"type": "string"},
					"last_name":    map[string]any{"type": "string"},
					"role":         map[string]any{"type": "string", "enum": roleEnum, "description": "Optional, default user2."},
					"groups":       withDescription(stringArr, "user1/user2: at least one group, each a group name or id. admin/supervisor: leave out."),
				},
			},
		},
		map[string]any{
			"name":  updateUserToolName,
			"title": "Change a user",
			"description": "ADMIN ONLY. Changes an account's names, role or groups; only what you give changes. groups, when given, REPLACES the person's group list (so the person loses access through groups you leave out): read list_users first and pass the complete list. admin and supervisor take no group: promoting someone to either clears their groups. " +
				"Nobody changes their own role. Ask the user to confirm a change of role or of groups unless they gave an explicit instruction. Written to the audit log.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"user"},
				"properties": map[string]any{
					"user":         map[string]any{"type": "string", "description": "The account's login (from list_users)."},
					"display_name": map[string]any{"type": "string"},
					"first_name":   map[string]any{"type": "string"},
					"last_name":    map[string]any{"type": "string"},
					"role":         map[string]any{"type": "string", "enum": roleEnum},
					"groups":       withDescription(stringArr, "The complete new list of groups (names or ids); replaces the current one."),
				},
			},
		},
		map[string]any{
			"name":  deleteUserToolName,
			"title": "Delete a user",
			"description": "ADMIN ONLY. Deletes an account for good: the person can no longer sign in and leaves every group. The documents they created stay. No undo, and you cannot delete your own account. " +
				"Ask the user to confirm this exact account first, unless they already gave an explicit, specific instruction; then pass confirm=true. Written to the audit log.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"user", "confirm"},
				"properties": map[string]any{
					"user":    map[string]any{"type": "string", "description": "The account's login (from list_users)."},
					"confirm": map[string]any{"type": "boolean", "description": "Must be true: the user has confirmed the deletion."},
				},
			},
		},
		map[string]any{
			"name":  updateSettingsToolName,
			"title": "Change settings",
			"description": "ADMIN ONLY. Changes installation settings; only what you give changes. approval_required: whether documents of user1/user2 accounts wait for approval before they are visible (admin and supervisor choose per document with approve_now, whatever this says). " +
				"company_name: shown in the header (empty removes it). default_language: de, en or es, what a new account starts with. trash_retention_days: how many days a deleted document stays in the trash before it is removed for good (0 = at once, no way back; default 30). backup_at: the time of the daily backup as HH:MM (24 hours), backup_timezone: the time zone it is read in, an IANA name such as Europe/Berlin (empty for either goes back to the installation's .env value, default 03:00 UTC). The backup service takes a change over within seconds; backup_status shows the next run. curator_enabled: whether the curator checks the corpus and shows its findings (off = no runs, no findings anywhere); curator_interval_hours: how often it runs, 1 to 168 (default 24). Ask the user before turning approval off or shortening the trash. Written to the audit log with before and after.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"approval_required":      map[string]any{"type": "boolean"},
					"company_name":           map[string]any{"type": "string"},
					"default_language":       map[string]any{"type": "string", "enum": []string{"de", "en", "es"}},
					"trash_retention_days":   map[string]any{"type": "integer", "minimum": 0, "maximum": 3650},
					"backup_at":              map[string]any{"type": "string", "description": "HH:MM, 24 hours; empty = the .env value"},
					"backup_timezone":        map[string]any{"type": "string", "description": "IANA name, e.g. Europe/Berlin; empty = the .env value"},
					"curator_enabled":        map[string]any{"type": "boolean"},
					"curator_interval_hours": map[string]any{"type": "integer", "minimum": 1, "maximum": 168},
				},
			},
		},
	}
}

func withDescription(schema map[string]any, description string) map[string]any {
	out := make(map[string]any, len(schema)+1)
	for k, v := range schema {
		out[k] = v
	}
	out["description"] = description
	return out
}

func (s *Server) callAdmin(ctx context.Context, claimsJSON, tool string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.admin == nil {
		return toolError("account management is not available on this server"), nil
	}
	fail := func(err error) (map[string]any, *rpcError) { return toolError(err.Error()), nil }
	ok := func(text string, structured any) (map[string]any, *rpcError) {
		return map[string]any{
			"content":           []any{map[string]any{"type": "text", "text": text}},
			"structuredContent": structured,
			"isError":           false,
		}, nil
	}
	invalid := &rpcError{Code: codeInvalidParams, Message: "invalid params"}

	switch tool {
	case createUserToolName:
		var a struct {
			Login       string   `json:"login"`
			DisplayName string   `json:"display_name"`
			FirstName   string   `json:"first_name"`
			LastName    string   `json:"last_name"`
			Role        string   `json:"role"`
			Groups      []string `json:"groups"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, invalid
		}
		if strings.TrimSpace(a.Login) == "" {
			return toolError("login is required"), nil
		}
		u, err := s.admin.CreateUser(ctx, claimsJSON, NewUser{Login: a.Login, DisplayName: a.DisplayName, FirstName: a.FirstName, LastName: a.LastName, Role: a.Role, Groups: a.Groups})
		if err != nil {
			return fail(err)
		}
		return ok(fmt.Sprintf("Account %q created (login=%s, %s, groups: %s). Nobody can sign in with it yet: an admin must set its first password in the web interface (Users → reset password).",
			u.DisplayName, u.Login, u.Role, strings.Join(u.Groups, ", ")), map[string]any{"user": u})

	case updateUserToolName:
		var a struct {
			User        string    `json:"user"`
			DisplayName *string   `json:"display_name"`
			FirstName   *string   `json:"first_name"`
			LastName    *string   `json:"last_name"`
			Role        *string   `json:"role"`
			Groups      *[]string `json:"groups"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, invalid
		}
		if strings.TrimSpace(a.User) == "" {
			return toolError("user is required"), nil
		}
		if a.DisplayName == nil && a.FirstName == nil && a.LastName == nil && a.Role == nil && a.Groups == nil {
			return toolError("nothing to change: give display_name, first_name, last_name, role or groups"), nil
		}
		u, err := s.admin.UpdateUser(ctx, claimsJSON, a.User, UserChange{DisplayName: a.DisplayName, FirstName: a.FirstName, LastName: a.LastName, Role: a.Role, Groups: a.Groups})
		if err != nil {
			return fail(err)
		}
		return ok(fmt.Sprintf("Account %q changed (login=%s, %s, groups: %s).", u.DisplayName, u.Login, u.Role, strings.Join(u.Groups, ", ")), map[string]any{"user": u})

	case deleteUserToolName:
		var a struct {
			User    string `json:"user"`
			Confirm bool   `json:"confirm"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, invalid
		}
		if strings.TrimSpace(a.User) == "" {
			return toolError("user is required"), nil
		}
		if !a.Confirm {
			return toolError("not deleted: ask the user to confirm deleting this account, then call again with confirm=true"), nil
		}
		u, err := s.admin.DeleteUser(ctx, claimsJSON, a.User)
		if err != nil {
			return fail(err)
		}
		return ok(fmt.Sprintf("Account %q deleted (login=%s). Their documents stay.", u.DisplayName, u.Login), map[string]any{"deleted": u})

	default: // updateSettingsToolName
		var a struct {
			ApprovalRequired     *bool   `json:"approval_required"`
			CompanyName          *string `json:"company_name"`
			DefaultLanguage      *string `json:"default_language"`
			TrashRetentionDays   *int    `json:"trash_retention_days"`
			BackupAt             *string `json:"backup_at"`
			BackupTimezone       *string `json:"backup_timezone"`
			CuratorEnabled       *bool   `json:"curator_enabled"`
			CuratorIntervalHours *int    `json:"curator_interval_hours"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, invalid
		}
		if a.ApprovalRequired == nil && a.CompanyName == nil && a.DefaultLanguage == nil && a.TrashRetentionDays == nil && a.BackupAt == nil && a.BackupTimezone == nil &&
			a.CuratorEnabled == nil && a.CuratorIntervalHours == nil {
			return toolError("nothing to change: give approval_required, company_name, default_language, trash_retention_days, backup_at, backup_timezone, curator_enabled or curator_interval_hours"), nil
		}
		out, err := s.admin.UpdateSettings(ctx, claimsJSON, SettingsChange{ApprovalRequired: a.ApprovalRequired, CompanyName: a.CompanyName, DefaultLanguage: a.DefaultLanguage, TrashRetentionDays: a.TrashRetentionDays, BackupAt: a.BackupAt, BackupTimezone: a.BackupTimezone, CuratorEnabled: a.CuratorEnabled, CuratorIntervalHours: a.CuratorIntervalHours})
		if err != nil {
			return fail(err)
		}
		pretty, _ := json.MarshalIndent(out, "", "  ")
		return ok("Settings now:\n"+string(pretty), out)
	}
}
