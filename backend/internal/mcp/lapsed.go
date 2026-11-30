package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

const lapsedToolName = "invalid_knowledge"

// lapsedStates are the two ways a document stops applying; leaving `state` out
// asks for both.
var lapsedStates = []string{"expired", "invalid"}

func lapsedToolDefinition() map[string]any {
	return map[string]any{
		"name":  lapsedToolName,
		"title": "Invalid and expired knowledge",
		"description": "Lists the documents that no longer apply: expired ones (valid_until has passed) and ones marked invalid by hand — the counterpart of expiring_knowledge, which lists what is about to lapse. " +
			"Each entry says which case it is and since when: for an expired document valid_until, for an invalidated one when, by whom and why (invalidated_at, invalidated_by_name, invalidated_reason; missing for a document invalidated before these were recorded). " +
			"Use it to review what has fallen out of use, and to renew or reinstate a document with set_knowledge_validity. search_knowledge never returns these documents (an expired one only to admin/supervisor), which is why they need their own tool. " +
			"Only lists what the calling user may see (same visibility rules as everywhere else). Pages are cursor-based like list_knowledge: pass next_cursor as `after`; `total` counts all matching documents.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"state": map[string]any{
					"type":        "string",
					"enum":        lapsedStates,
					"description": "Optional. expired (past valid_until) or invalid (marked invalid by hand). Leave out for both.",
				},
				"department": map[string]any{
					"type":        "string",
					"description": "Optional. Only documents filed under this department — id or name (see list_departments).",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": fmt.Sprintf("Page size (1-%d, default %d).", listKnowledgeMaxLimit, listKnowledgeDefaultLimit),
					"minimum":     1,
					"maximum":     listKnowledgeMaxLimit,
				},
				"after": map[string]any{
					"type":        "string",
					"description": "Optional. The next_cursor of the previous page. Omit for the first page.",
				},
			},
		},
	}
}

func (s *Server) callLapsed(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.lister == nil {
		return toolError("listing documents is not available on this server"), nil
	}
	var a struct {
		State      string `json:"state"`
		Department string `json:"department"`
		Limit      int    `json:"limit"`
		After      string `json:"after"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	validity := docfilter.ValidityLapsed
	switch a.State {
	case "":
	case "expired":
		validity = docfilter.ValidityExpired
	case "invalid":
		validity = docfilter.ValidityInvalid
	default:
		return toolError("state must be expired or invalid, or left out for both"), nil
	}
	limit := a.Limit
	if limit <= 0 {
		limit = listKnowledgeDefaultLimit
	}
	if limit > listKnowledgeMaxLimit {
		limit = listKnowledgeMaxLimit
	}

	// Dictionary order: the list is read to review it, and a stable order that
	// needs no explanation beats one by an arbitrary date.
	page, err := s.lister.ListDocuments(ctx, claimsJSON, DocumentListQuery{
		Department: a.Department, Sort: "title", Order: "asc", Limit: limit, After: a.After,
		Filter: docfilter.Filter{Validity: validity},
	})
	if err != nil {
		if errors.Is(err, ErrUnknownDepartment) || errors.Is(err, ErrInvalidCursor) {
			return toolError(err.Error()), nil
		}
		s.logger.Error("mcp invalid_knowledge failed", "err", err)
		return toolError("internal error while listing documents"), nil
	}
	if page.Documents == nil {
		page.Documents = []DocumentSummary{}
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatLapsedList(page)}},
		"structuredContent": page,
		"isError":           false,
	}, nil
}

// lapseNotes says in words why a document no longer applies, one note per
// case; empty for a document that is in force.
func lapseNotes(d DocumentSummary) []string {
	var notes []string
	if !d.Valid {
		note := "marked invalid by hand"
		if d.InvalidatedAt != nil {
			note += " on " + d.InvalidatedAt.Format(time.RFC3339)
		}
		if d.InvalidatedByName != nil && *d.InvalidatedByName != "" {
			note += " by " + *d.InvalidatedByName
		}
		if d.InvalidatedReason != nil && *d.InvalidatedReason != "" {
			note += fmt.Sprintf(", reason: %q", *d.InvalidatedReason)
		}
		notes = append(notes, note)
	}
	if d.Expired && d.ValidUntil != nil {
		notes = append(notes, "expired on "+d.ValidUntil.Format(time.RFC3339))
	}
	return notes
}

func formatLapsedList(page DocumentListPage) string {
	if len(page.Documents) == 0 {
		return "No documents that no longer apply (either none, or none you may see)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d document(s) that no longer apply:\n", len(page.Documents), page.Total)
	for i, d := range page.Documents {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, d.Title)
		names := make([]string, 0, len(d.Departments))
		for _, dep := range d.Departments {
			names = append(names, dep.Name)
		}
		fmt.Fprintf(&b, "   document_id=%s, departments=[%s]\n", d.DocumentID, strings.Join(names, ", "))
		for _, note := range lapseNotes(d) {
			fmt.Fprintf(&b, "   %s\n", note)
		}
	}
	if page.NextCursor != "" {
		fmt.Fprintf(&b, "\nMore documents follow: pass after=%q for the next page.\n", page.NextCursor)
	}
	return b.String()
}
