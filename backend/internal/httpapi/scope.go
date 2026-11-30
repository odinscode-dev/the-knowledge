// Token scopes: a PAT may be restricted to read
// and/or write. Enforced here in the Go layer, before a request reaches the
// database — RLS knows the person, not which of their tokens is calling, and
// rewriting every policy for that would be far more invasive than gating the
// two entry points (REST middleware, MCP tools/call). A web session and any
// unrestricted token (Scopes == nil) pass through untouched.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// restReadPOSTs are POST routes that only read (embedding-backed search and
// graph traversal take a body, hence POST). Every other non-GET/HEAD route
// needs the write scope.
var restReadPOSTs = map[string]bool{
	"/api/v1/search":        true,
	"/api/v1/graph/explore": true,
}

// requiredRESTScope classifies a REST request. Fail-closed: anything that is
// not clearly a read needs write.
func requiredRESTScope(method, path string) string {
	if method == http.MethodGet || method == http.MethodHead || restReadPOSTs[path] {
		return auth.ScopeRead
	}
	return auth.ScopeWrite
}

// readMCPTools are the tools that never change anything. Fail-closed: a tool
// missing from this set (e.g. one added later and forgotten here) needs the
// write scope, so a read-only token can never mutate through it.
var readMCPTools = map[string]bool{
	"search_knowledge":        true,
	"explore_relationships":   true,
	"list_groups":             true,
	"list_departments":        true,
	"list_orphaned_knowledge": true,
	"list_attachments":        true,
	"expiring_knowledge":      true,
	"invalid_knowledge":       true,
	"list_knowledge":          true,
	"list_users":              true,
	"read_attachment":         true,
	"read_settings":           true,
	"system_overview":         true,
	"security_alerts":         true,
	"backup_status":           true,
	"curator_findings":        true,
	"curator_gaps":            true,
	"list_knowledge_versions": true,
	"read_knowledge_version":  true,
	"list_group_members":      true,
	"read_knowledge":          true,
	"read_audit_log":          true,
	// recall extends the expiry of the caller's own notes; a read-only token may keep
	// its notes alive, it cannot write or delete one.
	"recall":      true,
	"list_memory": true,
	// Projects: project_brief extends memory like recall.
	"list_projects": true,
	"project_brief": true,
	// Secrets: listing shows names only; call_with_secret needs write, since
	// it may change things at the other service.
	"list_secrets": true,
	// Tickets.
	"documents_for_ticket": true,
	"ticket_hints":         true,
	// Task lists.
	"list_task_lists":  true,
	"list_books":       true,
	"read_handbook":    true,
	"list_imports":     true,
	"read_import":      true,
	"task_list_status": true,
	"remove_task":      true,
	"reorder_tasks":    true,
	"list_tools":       true,
}

// requiredMCPScope returns the scope a JSON-RPC call needs, or "" when none
// is needed (initialize, tools/list, resources/list, prompts/list, ping,
// notifications — the handshake must work for any authenticated token).
// resources/read and prompts/get return a document's text (the Agent Guide),
// so they need read like read_knowledge.
func requiredMCPScope(method, tool string) string {
	if method == "resources/read" || method == "prompts/get" {
		return auth.ScopeRead
	}
	if method != "tools/call" {
		return ""
	}
	if readMCPTools[tool] {
		return auth.ScopeRead
	}
	return auth.ScopeWrite
}

// scopeMiddleware rejects REST calls the caller's token scopes do not cover.
// /mcp is skipped: mcpHandler sees the tool name and checks per call.
func scopeMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			next.ServeHTTP(w, r)
			return
		}
		principal, ok := principalFrom(r.Context())
		if ok {
			if need := requiredRESTScope(r.Method, r.URL.Path); !principal.HasScope(need) {
				writeError(w, http.StatusForbidden, errScopeDenied, errParams{"scope": need})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func scopeDeniedMessage(scope string) string {
	return errScopeDenied.render(errParams{"scope": scope})
}

// writeMCPScopeDenied answers a JSON-RPC call the token's scopes do not cover
// as a JSON-RPC error carrying the request id, so MCP clients surface it as a
// tool error instead of a transport failure.
func writeMCPScopeDenied(w http.ResponseWriter, id json.RawMessage, scope string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": -32001, "message": scopeDeniedMessage(scope)},
	})
}

// canManageTokenScopes reports whether the caller may set or change a token's
// scopes: admin/supervisor only (knowledge.can_see_all()). Read under the
// caller's own RLS context, same as callerIsAdmin.
func canManageTokenScopes(ctx context.Context, database *db.DB, claimsJSON string) (bool, error) {
	var ok bool
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select knowledge.can_see_all()`).Scan(&ok)
	})
	return ok, err
}

// allScopes is the full set, in the order the API reports it.
var allScopes = []string{auth.ScopeRead, auth.ScopeWrite}

// effectiveScopes turns the stored value (NULL = unrestricted) into what the
// API reports: always an explicit list.
func effectiveScopes(stored []string) []string {
	if stored == nil {
		return slices.Clone(allScopes)
	}
	return stored
}

// normalizeScopes validates a requested scope list and returns the value to
// store: nil (unrestricted) when it covers everything, otherwise the sorted,
// de-duplicated subset. The error is a coded one (caller-facing), nil on
// success.
func normalizeScopes(requested []string) ([]string, error) {
	if len(requested) == 0 {
		return nil, newError(errScopesRequired)
	}
	var out []string
	for _, s := range allScopes {
		if slices.Contains(requested, s) {
			out = append(out, s)
		}
	}
	for _, s := range requested {
		if !slices.Contains(allScopes, s) {
			return nil, newError(errScopeUnknown, errParams{"scope": s})
		}
	}
	if len(out) == len(allScopes) {
		return nil, nil
	}
	return out, nil
}
