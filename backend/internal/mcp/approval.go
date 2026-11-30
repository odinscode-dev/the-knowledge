package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	approveToolName = "approve_knowledge"
	rejectToolName  = "reject_knowledge"
)

// approvalGuidance is the part of both tool descriptions that says how the
// states connect, so an agent deciding on a draft knows every way forward.
const approvalGuidance = "A document is approved, pending (waits for a decision) or rejected (sent back with a reason). " +
	"pending → approve_knowledge (approved) or reject_knowledge (rejected); rejected → approve_knowledge directly, or a revision with update_knowledge puts it back to pending; approved stays approved, also after edits. " +
	"Only an admin or supervisor may decide; find what waits with list_knowledge (status: pending). Every decision is written to the audit log."

func approveToolDefinition() map[string]any {
	return map[string]any{
		"name":  approveToolName,
		"title": "Approve knowledge",
		"description": "Approves a document that waits for approval, so it becomes visible to everyone allowed to see its departments. A rejected document can be approved as it is — whether it is ready is for the people revising it to settle. " +
			approvalGuidance + " Read the document first (read_knowledge) and approve only what you have checked, or what the user told you to approve.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{"type": "string", "description": "The id of the document (from list_knowledge with status pending or rejected, or from a search result)."},
			},
			"required": []string{"document_id"},
		},
	}
}

func rejectToolDefinition() map[string]any {
	return map[string]any{
		"name":  rejectToolName,
		"title": "Reject knowledge",
		"description": "Rejects a document that waits for approval and gives the reason. Nobody is addressed: the document is marked rejected with your reason, shown in search hits, list_knowledge and read_knowledge, and whoever revises it (its creator or an admin/supervisor, with update_knowledge) reads the reason there. " +
			approvalGuidance + " The reason is mandatory: say concretely what is wrong or missing.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document_id": map[string]any{"type": "string", "description": "The id of a document that is pending."},
				"reason":      map[string]any{"type": "string", "maxLength": 2000, "description": "Why the document is rejected, in a sentence or two — what has to change."},
			},
			"required": []string{"document_id", "reason"},
		},
	}
}

func (s *Server) callApprove(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.update == nil {
		return toolError("approving documents is not available on this server"), nil
	}
	var a struct {
		DocumentID string `json:"document_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}
	title, err := s.update.ApproveDocument(ctx, claimsJSON, a.DocumentID)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Approved %q (document_id=%s). It is now visible to everyone allowed to see its departments.", title, a.DocumentID)}},
		"structuredContent": map[string]any{"document_id": a.DocumentID, "title": title, "status": "approved"},
		"isError":           false,
	}, nil
}

func (s *Server) callReject(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.update == nil {
		return toolError("rejecting documents is not available on this server"), nil
	}
	var a struct {
		DocumentID string `json:"document_id"`
		Reason     string `json:"reason"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}
	if strings.TrimSpace(a.Reason) == "" {
		return toolError("reason is required: say what has to change"), nil
	}
	title, err := s.update.RejectDocument(ctx, claimsJSON, a.DocumentID, a.Reason)
	if err != nil {
		return toolError(err.Error()), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": fmt.Sprintf("Rejected %q (document_id=%s) with your reason. Its creator or an admin/supervisor can revise it with update_knowledge, which puts it back to pending; approve_knowledge would approve it as it is.", title, a.DocumentID)}},
		"structuredContent": map[string]any{"document_id": a.DocumentID, "title": title, "status": "rejected", "rejected_reason": strings.TrimSpace(a.Reason)},
		"isError":           false,
	}, nil
}
