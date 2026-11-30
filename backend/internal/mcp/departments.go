package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Departments: the categories documents are filed under, and which groups see them.

func listDepartmentsToolDefinition() map[string]any {
	return map[string]any{
		"name":        listDepartmentsToolName,
		"title":       "List departments",
		"description": "Lists the departments (project/topic categories) the calling user may see, with each department's description, how many documents it holds, and how many groups grant access to it. Use a department's name or id to scope search_knowledge, or to assign a document. Read the descriptions — they say what each department is for.",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func createDepartmentToolDefinition() map[string]any {
	return map[string]any{
		"name":        createDepartmentToolName,
		"title":       "Create department",
		"description": "Creates a department (a project/topic category documents are filed under). Names must be unique. An admin/supervisor's department is immediately usable; anyone else's starts as a pending draft only they can see, until an admin/supervisor approves it and attaches access groups. Give it a clear description — agents and people rely on it to know what belongs there.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":        map[string]any{"type": "string", "description": "The department's name. Must not already exist."},
				"description": map[string]any{"type": "string", "description": "What this department is for — one or two sentences."},
			},
			"required": []string{"name"},
		},
	}
}

func updateDepartmentToolDefinition() map[string]any {
	return map[string]any{
		"name":        updateDepartmentToolName,
		"title":       "Update department",
		"description": "Renames a department and/or changes its description; an admin/supervisor may also approve a pending department here (approve=true). name and description are each optional — omit one to leave it unchanged. Reserved departments (public, unassigned) cannot be edited. Only the creator of a still-pending department, or an admin/supervisor.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"department":  map[string]any{"type": "string", "description": "The department's current name or id."},
				"name":        map[string]any{"type": "string", "description": "New name (optional; omit to keep)."},
				"description": map[string]any{"type": "string", "description": "New description (optional; omit to keep, empty string to clear)."},
				"approve":     map[string]any{"type": "boolean", "description": "admin/supervisor only: approve a pending department, making it usable."},
			},
			"required": []string{"department"},
		},
	}
}

func deleteDepartmentToolDefinition() map[string]any {
	return map[string]any{
		"name":        deleteDepartmentToolName,
		"title":       "Delete department",
		"description": "Permanently deletes a department. Any document whose ONLY department was this one is moved to the reserved 'unassigned' (orphan) department — it is NOT deleted and NOT made public; an admin/supervisor reassigns it later (see list_orphaned_knowledge). Documents that also belong to other departments simply lose this one. Reserved departments cannot be deleted. Only the creator of a still-pending department, or an admin/supervisor. No undo — ask the user to confirm unless they gave an explicit instruction.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"department": map[string]any{"type": "string", "description": "The department's name or id."},
			},
			"required": []string{"department"},
		},
	}
}

func attachGroupToolDefinition() map[string]any {
	return map[string]any{
		"name":        attachGroupToolName,
		"title":       "Attach group to department",
		"description": "Grants a group access to a department: every member of the group can then see the department's documents. admin/supervisor only.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"department": map[string]any{"type": "string", "description": "The department's name or id."},
				"group":      map[string]any{"type": "string", "description": "The group's name or id."},
			},
			"required": []string{"department", "group"},
		},
	}
}

func detachGroupToolDefinition() map[string]any {
	return map[string]any{
		"name":        detachGroupToolName,
		"title":       "Detach group from department",
		"description": "Revokes a group's access to a department. Its members lose sight of that department's documents (unless another of their groups still grants it). admin/supervisor only.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"department": map[string]any{"type": "string", "description": "The department's name or id."},
				"group":      map[string]any{"type": "string", "description": "The group's name or id."},
			},
			"required": []string{"department", "group"},
		},
	}
}

func assignDocumentToolDefinition() map[string]any {
	return map[string]any{
		"name":        assignDocumentToolName,
		"title":       "Assign document to department",
		"description": "Files a document under a department (a document may belong to several). You must be able to write the document and use the target department. Assigning to a real department automatically removes it from 'unassigned' if it was orphaned.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{"type": "string", "description": "The document's id."},
				"department":  map[string]any{"type": "string", "description": "The department's name or id."},
			},
			"required": []string{"document_id", "department"},
		},
	}
}

func unassignDocumentToolDefinition() map[string]any {
	return map[string]any{
		"name":        unassignDocumentToolName,
		"title":       "Remove document from department",
		"description": "Removes a document from a department. If it was its last department, the document moves to 'unassigned' (orphan) rather than becoming invisible. To move a document, assign the new department FIRST, then remove the old one.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{"type": "string", "description": "The document's id."},
				"department":  map[string]any{"type": "string", "description": "The department's name or id."},
			},
			"required": []string{"document_id", "department"},
		},
	}
}

func listOrphanedToolDefinition() map[string]any {
	return map[string]any{
		"name":        listOrphanedToolName,
		"title":       "List orphaned knowledge",
		"description": "Lists documents sitting in the reserved 'unassigned' (orphan) department — they lost their last real department (e.g. it was deleted) and are visible only to admin/supervisor until reassigned. Work through these with the user and assign each to a department (or make it public). admin/supervisor only.",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (s *Server) callListDepartments(ctx context.Context, claimsJSON string) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	depts, err := s.departments.ListDepartments(ctx, claimsJSON)
	if err != nil {
		s.logger.Error("mcp list departments failed", "err", err)
		return toolError("internal error while listing departments"), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatDepartments(depts)}},
		"structuredContent": map[string]any{"departments": depts},
		"isError":           false,
	}, nil
}

func (s *Server) callCreateDepartment(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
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
	d, err := s.departments.CreateDepartment(ctx, claimsJSON, a.Name, a.Description)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Department created (id=%s, name=%q, status=%s).", d.ID, d.Name, d.Status)}},
		"structuredContent": map[string]any{"department": d},
		"isError":           false,
	}, nil
}

func (s *Server) callUpdateDepartment(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	// name/description are pointers so "omitted" (leave unchanged) is
	// distinguishable from "" (clear description / empty name rejected).
	var a struct {
		Department  string  `json:"department"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Approve     bool    `json:"approve"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Department) == "" {
		return toolError("department is required"), nil
	}
	if a.Name != nil && strings.TrimSpace(*a.Name) == "" {
		return toolError("name cannot be empty — omit it to leave the name unchanged"), nil
	}
	d, err := s.departments.UpdateDepartment(ctx, claimsJSON, a.Department, a.Name, a.Description, a.Approve)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Department updated (id=%s, name=%q, status=%s).", d.ID, d.Name, d.Status)}},
		"structuredContent": map[string]any{"department": d},
		"isError":           false,
	}, nil
}

func (s *Server) callDeleteDepartment(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	var a struct {
		Department string `json:"department"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Department) == "" {
		return toolError("department is required"), nil
	}
	if err := s.departments.DeleteDepartment(ctx, claimsJSON, a.Department); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Department deleted. Any document left with no department was moved to 'unassigned'."}},
		"structuredContent": map[string]any{"deleted": true},
		"isError":           false,
	}, nil
}

func (s *Server) callAttachGroup(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	var a struct {
		Department string `json:"department"`
		Group      string `json:"group"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Department) == "" || strings.TrimSpace(a.Group) == "" {
		return toolError("department and group are required"), nil
	}
	if err := s.departments.AttachGroupToDepartment(ctx, claimsJSON, a.Department, a.Group); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Group attached to department."}},
		"structuredContent": map[string]any{"attached": true},
		"isError":           false,
	}, nil
}

func (s *Server) callDetachGroup(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	var a struct {
		Department string `json:"department"`
		Group      string `json:"group"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Department) == "" || strings.TrimSpace(a.Group) == "" {
		return toolError("department and group are required"), nil
	}
	if err := s.departments.DetachGroupFromDepartment(ctx, claimsJSON, a.Department, a.Group); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Group detached from department."}},
		"structuredContent": map[string]any{"detached": true},
		"isError":           false,
	}, nil
}

func (s *Server) callAssignDocument(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	var a struct {
		DocumentID string `json:"document_id"`
		Department string `json:"department"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" || strings.TrimSpace(a.Department) == "" {
		return toolError("document_id and department are required"), nil
	}
	if err := s.departments.AssignDocumentToDepartment(ctx, claimsJSON, a.DocumentID, a.Department); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Document assigned to department."}},
		"structuredContent": map[string]any{"assigned": true},
		"isError":           false,
	}, nil
}

func (s *Server) callUnassignDocument(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	var a struct {
		DocumentID string `json:"document_id"`
		Department string `json:"department"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" || strings.TrimSpace(a.Department) == "" {
		return toolError("document_id and department are required"), nil
	}
	if err := s.departments.UnassignDocumentFromDepartment(ctx, claimsJSON, a.DocumentID, a.Department); err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": "Document removed from department."}},
		"structuredContent": map[string]any{"unassigned": true},
		"isError":           false,
	}, nil
}

func (s *Server) callListOrphaned(ctx context.Context, claimsJSON string) (map[string]any, *rpcError) {
	if s.departments == nil {
		return toolError("department management is not available on this server"), nil
	}
	docs, err := s.departments.ListOrphanedKnowledge(ctx, claimsJSON)
	if err != nil {
		s.logger.Error("mcp list orphaned failed", "err", err)
		return toolError("internal error while listing orphaned documents"), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatOrphaned(docs)}},
		"structuredContent": map[string]any{"documents": docs},
		"isError":           false,
	}, nil
}

func formatDepartments(depts []Department) string {
	if len(depts) == 0 {
		return "No departments (either none exist yet, or none you may see)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d department(s):\n", len(depts))
	for i, d := range depts {
		label := d.Name
		switch d.SystemSlug {
		case "public":
			label += " [public — everyone]"
		case "orphan":
			label += " [unassigned — orphaned docs]"
		default:
			if d.Status == "pending" {
				label += " [pending approval]"
			}
		}
		fmt.Fprintf(&b, "\n%d. %s (%d doc(s), %d group(s), id=%s)\n", i+1, label, d.DocumentCount, d.GroupCount, d.ID)
		if len(d.Groups) > 0 {
			fmt.Fprintf(&b, "   groups with access: %s\n", strings.Join(d.Groups, ", "))
		}
		if d.Description != "" {
			fmt.Fprintf(&b, "   %s\n", d.Description)
		}
	}
	return b.String()
}

func formatOrphaned(docs []OrphanedDocument) string {
	if len(docs) == 0 {
		return "No orphaned documents — nothing is sitting in 'unassigned'."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d orphaned document(s) awaiting reassignment:\n", len(docs))
	for i, d := range docs {
		fmt.Fprintf(&b, "\n%d. %s (document_id=%s)\n", i+1, d.Title, d.DocumentID)
		if d.CreatedByName != "" {
			fmt.Fprintf(&b, "   by %s\n", d.CreatedByName)
		}
	}
	return b.String()
}
