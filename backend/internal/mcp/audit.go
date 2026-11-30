package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// read_audit_log: who did what, for admins and supervisors.

func readAuditToolDefinition() map[string]any {
	return map[string]any{
		"name":        readAuditToolName,
		"title":       "Read audit log",
		"description": "ADMIN OR SUPERVISOR ONLY. Reads the write-audit trail — who did what to which document, department, group (and its members), account, setting or token, and when. Each event carries the actor's name and the target's name/title as they were AT THE TIME, so a deleted document or a since-removed user still reads correctly. Newest first. Use the filters to answer a specific question (e.g. everything one person did in a time window) — the human summary (\"on X at Y, Birgitt created a department and added 18 documents\") is yours to compose from the returned rows. A caller who is neither admin nor supervisor gets a permission error, not data.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"target_type": map[string]any{
					"type":        "string",
					"description": "Restrict to one target kind: a document, a department, a user account, the settings, a token (its label and scopes, never its value) or the backup target.",
					"enum":        []string{"document", "department", "user", "settings", "token", "backup_target"},
				},
				"target_id": map[string]any{
					"type":        "string",
					"description": "Restrict to a single target id (document, department, user or token).",
				},
				"action": map[string]any{
					"type":        "string",
					"description": "Restrict to one action, e.g. create, update, delete, attachment_upload, attachment_delete, restore_version, set_validity, approve, reject, group_attach, group_detach, role_change, password_reset, revoke.",
				},
				"channel": map[string]any{
					"type":        "string",
					"description": "Restrict to where the write came from: \"web\" (a person in the web interface), \"api\" (an agent acting on an access token) or \"system\".",
					"enum":        []string{"web", "api", "system"},
				},
				"actor": map[string]any{
					"type":        "string",
					"description": "Restrict to events whose actor name contains this text (case-insensitive), e.g. \"Birgitt\".",
				},
				"query": map[string]any{
					"type":        "string",
					"description": "Free-text search: every word must occur in the event, anywhere — who did it, the action, the name or title of the document/department/account it concerned, and the details (e.g. a rejection reason, a group name, a setting). Case-insensitive, words may be in any order. Use it to find everything about one document (its title) or one topic, e.g. \"Brandschutz abgelehnt\".",
				},
				"since": map[string]any{
					"type":        "string",
					"description": "Only events at or after this RFC3339 timestamp.",
				},
				"until": map[string]any{
					"type":        "string",
					"description": "Only events at or before this RFC3339 timestamp.",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": fmt.Sprintf("Max events to return (1-%d, default %d).", auditMaxLimit, auditDefaultLimit),
					"minimum":     1,
					"maximum":     auditMaxLimit,
				},
			},
		},
	}
}

func (s *Server) callReadAudit(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.audit == nil {
		return toolError("the audit log is not available on this server"), nil
	}
	var a struct {
		TargetType string `json:"target_type"`
		TargetID   string `json:"target_id"`
		Action     string `json:"action"`
		Channel    string `json:"channel"`
		Actor      string `json:"actor"`
		Query      string `json:"query"`
		Since      string `json:"since"`
		Until      string `json:"until"`
		Limit      int    `json:"limit"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}

	filter := AuditFilter{
		TargetType: strings.TrimSpace(a.TargetType),
		TargetID:   strings.TrimSpace(a.TargetID),
		Action:     strings.TrimSpace(a.Action),
		Actor:      strings.TrimSpace(a.Actor),
		Query:      strings.TrimSpace(a.Query),
		Channel:    strings.TrimSpace(a.Channel),
		Limit:      a.Limit,
	}
	if raw := strings.TrimSpace(a.Since); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return toolError("since must be an RFC3339 timestamp (e.g. 2026-09-28T00:00:00Z)"), nil
		}
		filter.Since = &t
	}
	if raw := strings.TrimSpace(a.Until); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return toolError("until must be an RFC3339 timestamp (e.g. 2026-09-28T23:59:59Z)"), nil
		}
		filter.Until = &t
	}
	if filter.Limit <= 0 {
		filter.Limit = auditDefaultLimit
	}
	if filter.Limit > auditMaxLimit {
		filter.Limit = auditMaxLimit
	}

	events, err := s.audit.ReadAuditLog(ctx, claimsJSON, filter)
	if err != nil {
		if err == ErrAuditForbidden {
			return toolError(ErrAuditForbidden.Error()), nil
		}
		s.logger.Error("mcp read_audit_log failed", "err", err)
		return toolError("internal error while reading the audit log"), nil
	}

	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatAuditEvents(events)}},
		"structuredContent": map[string]any{"events": events},
		"isError":           false,
	}, nil
}

// formatAuditEvents renders the audit rows as readable lines: timestamp — actor
// — target_type action — target name (from the detail snapshot).
func formatAuditEvents(events []AuditEvent) string {
	if len(events) == 0 {
		return "No audit events match (either none, or none in this filter/window)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d audit event(s), newest first:\n", len(events))
	for _, e := range events {
		actor := e.ActorName
		if actor == "" {
			actor = e.SupabaseUserID
		}
		actor += auditOriginSuffix(e)
		name := auditTargetName(e)
		line := fmt.Sprintf("\n%s — %s — %s %s", e.OccurredAt, actor, e.TargetType, e.Action)
		if name != "" {
			line += fmt.Sprintf(" — %q", name)
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

// auditTargetName pulls the human name of the event's target out of the detail
// snapshot (title for a document, name for a department, filename for an
// attachment op) — whichever the writing code recorded.
func auditTargetName(e AuditEvent) string {
	for _, key := range []string{"title", "name", "filename"} {
		if v, ok := e.Detail[key]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}
