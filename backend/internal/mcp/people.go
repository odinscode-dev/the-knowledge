package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	listUsersToolName        = "list_users"
	listGroupMembersToolName = "list_group_members"
)

// UserInfo is one account as list_users reports it: how the person signs in,
// what they are called, their role and the groups they belong to. Nothing else
// about the account — no e-mail address, no ids that are not needed to act.
type UserInfo struct {
	Login       string   `json:"login"`
	DisplayName string   `json:"display_name"`
	Role        string   `json:"role"`
	Groups      []string `json:"groups"`
}

// GroupMember is one member of a group as list_group_members reports it.
type GroupMember struct {
	Login       string    `json:"login"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	Since       time.Time `json:"since"`
}

func listUsersToolDefinition() map[string]any {
	return map[string]any{
		"name":  listUsersToolName,
		"title": "List users",
		"description": "Lists the accounts: login (what add_group_member and remove_group_member take as user), display name, role (admin, supervisor, user1, user2) and the groups each belongs to. " +
			"For admin, supervisor and user1; a user2 account gets no list. Use it to find the right person before adding them to a group, or to see who has access through which group. " +
			"Optionally narrow by query (part of the login or display name) or role. It never shows e-mail addresses, passwords or tokens.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Optional. Keeps accounts whose login or display name contains this text, ignoring case."},
				"role":  map[string]any{"type": "string", "enum": []string{"admin", "supervisor", "user1", "user2"}, "description": "Optional. Only accounts with this role."},
			},
		},
	}
}

func listGroupMembersToolDefinition() map[string]any {
	return map[string]any{
		"name":  listGroupMembersToolName,
		"title": "List group members",
		"description": "Lists who belongs to a group, with each person's login, display name, role and since when. The group is a group id or name (list_groups). " +
			"You see the members of every group as admin or supervisor, otherwise of the groups you belong to yourself.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"group": map[string]any{"type": "string", "description": "The group id or name."},
			},
			"required": []string{"group"},
		},
	}
}

func (s *Server) callListUsers(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.groups == nil {
		return toolError("group management is not available on this server"), nil
	}
	var a struct {
		Query string `json:"query"`
		Role  string `json:"role"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	users, err := s.groups.ListUsers(ctx, claimsJSON)
	if err != nil {
		return toolError(err.Error()), nil
	}
	users = filterUsers(users, a.Query, a.Role)
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatUsers(users)}},
		"structuredContent": map[string]any{"users": users},
		"isError":           false,
	}, nil
}

func filterUsers(users []UserInfo, query, role string) []UserInfo {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]UserInfo, 0, len(users))
	for _, u := range users {
		if role != "" && u.Role != role {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(u.Login), query) && !strings.Contains(strings.ToLower(u.DisplayName), query) {
			continue
		}
		out = append(out, u)
	}
	return out
}

func formatUsers(users []UserInfo) string {
	if len(users) == 0 {
		return "No accounts (either none match, or your role may not list accounts)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d account(s):\n", len(users))
	for i, u := range users {
		groups := "no group"
		if len(u.Groups) > 0 {
			groups = "groups: " + strings.Join(u.Groups, ", ")
		}
		fmt.Fprintf(&b, "\n%d. %s (login=%s, %s) — %s\n", i+1, u.DisplayName, u.Login, u.Role, groups)
	}
	return b.String()
}

func (s *Server) callListGroupMembers(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.groups == nil {
		return toolError("group management is not available on this server"), nil
	}
	var a struct {
		Group string `json:"group"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Group) == "" {
		return toolError("group is required"), nil
	}
	members, err := s.groups.ListGroupMembers(ctx, claimsJSON, a.Group)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatMembers(a.Group, members)}},
		"structuredContent": map[string]any{"group": a.Group, "members": members},
		"isError":           false,
	}, nil
}

func formatMembers(group string, members []GroupMember) string {
	if len(members) == 0 {
		return fmt.Sprintf("Group %q has no members you can see.", group)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Group %q, %d member(s):\n", group, len(members))
	for i, m := range members {
		fmt.Fprintf(&b, "\n%d. %s (login=%s, %s) — since %s\n", i+1, m.DisplayName, m.Login, m.Role, m.Since.Format("2006-01-02"))
	}
	return b.String()
}
