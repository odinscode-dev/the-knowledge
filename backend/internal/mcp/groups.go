package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Groups and their members.

func listGroupsToolDefinition() map[string]any {
	return map[string]any{
		"name":        listGroupsToolName,
		"title":       "List groups",
		"description": "Lists the groups the calling user may manage members of, or attach to a department (admin/supervisor: every group; everyone else: only groups they belong to). Check this before create_group, to avoid creating a duplicate of one that already exists.",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func createGroupToolDefinition() map[string]any {
	return map[string]any{
		"name":        createGroupToolName,
		"title":       "Create group",
		"description": "Creates a people group (a set of users). Groups attach to departments to grant their members access; departments themselves are managed separately. Names must be unique. The calling user becomes its first member unless they are admin/supervisor.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "The group's name. Must not already exist.",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "Optional free-text description.",
				},
			},
			"required": []string{"name"},
		},
	}
}

func renameGroupToolDefinition() map[string]any {
	return map[string]any{
		"name":        renameGroupToolName,
		"title":       "Rename group",
		"description": "Renames a group/department and/or changes its description (a full replace of both fields, not a partial patch — pass the current description again if it should not change). Only a group the calling user belongs to (admin/supervisor: any).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"group": map[string]any{
					"type":        "string",
					"description": "The group's current name or id.",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "The group's new name.",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "The group's new description (optional; empty clears it).",
				},
			},
			"required": []string{"group", "name"},
		},
	}
}

func deleteGroupToolDefinition() map[string]any {
	return map[string]any{
		"name":        deleteGroupToolName,
		"title":       "Delete group",
		"description": "Permanently deletes a group. Its memberships go with it, and it is detached from every department it could access (department_groups) — the departments and their documents are not affected, they just lose this group's members as viewers. There is no undo. Only a group the calling user belongs to (admin/supervisor: any). Ask the user to confirm before calling this, unless they already gave an explicit, specific instruction to delete it.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"group": map[string]any{
					"type":        "string",
					"description": "The group's name or id.",
				},
			},
			"required": []string{"group"},
		},
	}
}

func addGroupMemberToolDefinition() map[string]any {
	return map[string]any{
		"name":        addGroupMemberToolName,
		"title":       "Add group member",
		"description": "Adds a user to a group — this grants them access to every department that group is attached to (and thus the documents filed under those departments). Only for a group the calling user belongs to, and (unless the caller is admin/supervisor) only for a user with a basic role, not another admin/supervisor.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"group": map[string]any{
					"type":        "string",
					"description": "The group's name or id.",
				},
				"user": map[string]any{
					"type":        "string",
					"description": "The user's login name or id (not their display name — it is not guaranteed unique).",
				},
			},
			"required": []string{"group", "user"},
		},
	}
}

func removeGroupMemberToolDefinition() map[string]any {
	return map[string]any{
		"name":        removeGroupMemberToolName,
		"title":       "Remove group member",
		"description": "Removes a user from a group/department. Only for a group the calling user belongs to (admin/supervisor: any).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"group": map[string]any{
					"type":        "string",
					"description": "The group's name or id.",
				},
				"user": map[string]any{
					"type":        "string",
					"description": "The user's login name or id.",
				},
			},
			"required": []string{"group", "user"},
		},
	}
}

func (s *Server) callListGroups(ctx context.Context, claimsJSON string) (map[string]any, *rpcError) {
	if s.groups == nil {
		return toolError("group management is not available on this server"), nil
	}
	groups, err := s.groups.ListGroups(ctx, claimsJSON)
	if err != nil {
		s.logger.Error("mcp list groups failed", "err", err)
		return toolError("internal error while listing groups"), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatGroups(groups)}},
		"structuredContent": map[string]any{"groups": groups},
		"isError":           false,
	}, nil
}

func (s *Server) callCreateGroup(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.groups == nil {
		return toolError("group management is not available on this server"), nil
	}
	var a struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Name) == "" {
		return toolError("name is required"), nil
	}

	g, err := s.groups.CreateGroup(ctx, claimsJSON, a.Name, a.Description)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Group created (id=%s, name=%q).", g.ID, g.Name)}},
		"structuredContent": map[string]any{"group": g},
		"isError":           false,
	}, nil
}

func (s *Server) callRenameGroup(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.groups == nil {
		return toolError("group management is not available on this server"), nil
	}
	var a struct {
		Group       string `json:"group"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Group) == "" || strings.TrimSpace(a.Name) == "" {
		return toolError("group and name are required"), nil
	}

	g, err := s.groups.RenameGroup(ctx, claimsJSON, a.Group, a.Name, a.Description)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Group renamed (id=%s, name=%q).", g.ID, g.Name)}},
		"structuredContent": map[string]any{"group": g},
		"isError":           false,
	}, nil
}

func (s *Server) callDeleteGroup(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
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

	if err := s.groups.DeleteGroup(ctx, claimsJSON, a.Group); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Group deleted."}},
		"structuredContent": map[string]any{"deleted": true},
		"isError":           false,
	}, nil
}

func (s *Server) callAddGroupMember(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.groups == nil {
		return toolError("group management is not available on this server"), nil
	}
	var a struct {
		Group string `json:"group"`
		User  string `json:"user"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Group) == "" || strings.TrimSpace(a.User) == "" {
		return toolError("group and user are required"), nil
	}

	if err := s.groups.AddGroupMember(ctx, claimsJSON, a.Group, a.User); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Member added."}},
		"structuredContent": map[string]any{"added": true},
		"isError":           false,
	}, nil
}

func (s *Server) callRemoveGroupMember(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.groups == nil {
		return toolError("group management is not available on this server"), nil
	}
	var a struct {
		Group string `json:"group"`
		User  string `json:"user"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Group) == "" || strings.TrimSpace(a.User) == "" {
		return toolError("group and user are required"), nil
	}

	if err := s.groups.RemoveGroupMember(ctx, claimsJSON, a.Group, a.User); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Member removed."}},
		"structuredContent": map[string]any{"removed": true},
		"isError":           false,
	}, nil
}

// formatGroups renders list_groups's result as readable text.
func formatGroups(groups []Group) string {
	if len(groups) == 0 {
		return "No groups (either none exist yet, or you are not a member of any)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d group(s):\n", len(groups))
	for i, g := range groups {
		fmt.Fprintf(&b, "\n%d. %s (%d member(s), id=%s)\n", i+1, g.Name, g.MemberCount, g.ID)
		if g.Description != "" {
			fmt.Fprintf(&b, "   %s\n", g.Description)
		}
	}
	return b.String()
}
