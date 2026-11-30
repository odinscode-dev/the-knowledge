package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// search_knowledge and explore_relationships: finding passages and following the relationship graph.

func toolDefinition() map[string]any {
	return map[string]any{
		"name":        toolName,
		"title":       "Search knowledge",
		"description": "Hybrid search (semantic + full-text) over stored documents, returns the most relevant passages with a citation. Only searches documents the calling user is allowed to see. The result's truncated field (also called out in the text) means more matches likely exist beyond what's shown — narrow the query rather than treat the list as exhaustive. Use departments (list them with list_departments) to scope a search: departments are the project/topic categories a document belongs to. A hit on a draft that awaits approval, or on one an admin/supervisor rejected (only their creator and admins/supervisors see those), says so after its ids; a rejected one also gives the reason.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "The search query, in natural language.",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "Maximum number of results (1-50, default 10).",
					"minimum":     1,
					"maximum":     50,
				},
				"departments": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional. Restrict the search to these departments (project/topic categories) — id or name. Empty/omitted searches all departments the caller may see. A department the caller cannot see matches nothing.",
				},
				"exclude_departments": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional. Drop any hit that belongs to one of these departments (id or name). Applied after the include filter.",
				},
				"include_best_document": map[string]any{
					"type":        "boolean",
					"description": "Optional. true: also return the best hit's document in full (its first page, exactly as read_knowledge would) — saves the read_knowledge call that usually follows.",
				},
				"status":      filterFieldSchemas()["status"],
				"validity":    filterFieldSchemas()["validity"],
				"attachments": filterFieldSchemas()["attachments"],
			},
			"required": []string{"query"},
		},
	}
}

// filterFieldSchemas are the document filters search_knowledge and
// list_knowledge share — the same docfilter definition behind both, so
// an agent gets the same documents from either for the same filter.
func filterFieldSchemas() map[string]any {
	return map[string]any{
		"status": map[string]any{
			"type":        "string",
			"enum":        []string{string(docfilter.StatusApproved), string(docfilter.StatusPending), string(docfilter.StatusRejected)},
			"description": "Optional. approved; pending (drafts awaiting a decision); or rejected (drafts an admin/supervisor rejected, waiting for their revision — the reason is in the result). Only their creator and admins/supervisors see drafts at all.",
		},
		"validity": map[string]any{
			"type": "string",
			"enum": []string{
				string(docfilter.ValidityCurrent), string(docfilter.ValidityExpiring),
				string(docfilter.ValidityExpired), string(docfilter.ValidityInvalid), string(docfilter.ValidityLapsed),
			},
			"description": fmt.Sprintf("Optional. current (in force now), expiring (in force, valid_until within the next %d days), expired (past valid_until), invalid (invalidated by hand) or lapsed (expired or invalid: everything that no longer applies). The search never returns invalid documents, and expired ones only to admins/supervisors.", docfilter.ExpiringDays),
		},
		"attachments": map[string]any{
			"type":        "string",
			"enum":        []string{string(docfilter.AttachmentsWith), string(docfilter.AttachmentsWithout)},
			"description": "Optional. with or without attached files.",
		},
	}
}

// parseFilter reads the three filter arguments; the error text is for the
// agent, naming the allowed values.
func parseFilter(status, validity, attachments string) (docfilter.Filter, string) {
	f, err := docfilter.Parse(status, validity, attachments)
	switch {
	case errors.Is(err, docfilter.ErrInvalidStatus):
		return docfilter.Filter{}, "status must be approved, pending or rejected"
	case errors.Is(err, docfilter.ErrInvalidValidity):
		return docfilter.Filter{}, "validity must be current, expiring, expired, invalid or lapsed"
	case errors.Is(err, docfilter.ErrInvalidAttachments):
		return docfilter.Filter{}, "attachments must be with or without"
	}
	return f, ""
}

func exploreToolDefinition() map[string]any {
	return map[string]any{
		"name":        exploreToolName,
		"title":       "Explore relationships",
		"description": "Finds multi-hop connections to a person, company, contract, event, etc. — e.g. which contracts are indirectly linked to a company, through which meetings. Complements search_knowledge (that finds passages, this finds connections). Only shows connections where every underlying document is visible to the calling user.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"seed": map[string]any{
					"type":        "string",
					"description": "Name of the person/company/contract/etc. to search from (substring match, does not need to be exact).",
				},
				"max_hops": map[string]any{
					"type":        "integer",
					"description": "How many relationship steps to search (default 3).",
					"minimum":     1,
					"maximum":     4,
				},
			},
			"required": []string{"seed"},
		},
	}
}

func (s *Server) callSearch(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	var a struct {
		Query              string   `json:"query"`
		Limit              int      `json:"limit"`
		Departments        []string `json:"departments"`
		ExcludeDepartments []string `json:"exclude_departments"`
		Status             string   `json:"status"`
		Validity           string   `json:"validity"`
		Attachments        string   `json:"attachments"`
		IncludeBest        bool     `json:"include_best_document"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Query) == "" {
		return toolError("query is required"), nil
	}
	filter, problem := parseFilter(a.Status, a.Validity, a.Attachments)
	if problem != "" {
		return toolError(problem), nil
	}

	results, truncated, err := s.search.Search(ctx, claimsJSON, toolName, a.Query, a.Limit, a.Departments, a.ExcludeDepartments, filter)
	if err != nil {
		if errors.Is(err, search.ErrQueryTooLong) {
			return toolError(err.Error()), nil
		}
		s.logger.Error("mcp search failed", "err", err)
		return toolError("internal error while searching"), nil
	}

	text := formatResults(results, truncated)
	structured := map[string]any{"results": results, "truncated": truncated}
	if a.IncludeBest && len(results) > 0 && s.lister != nil {
		// the agent nearly always reads the best hit next; one call instead of
		// two. Exactly what read_knowledge returns for it (first page, same rights).
		args, _ := json.Marshal(map[string]string{"document_id": results[0].DocumentID})
		if doc, rerr := s.callReadKnowledge(ctx, claimsJSON, args); rerr == nil && doc["isError"] == false {
			if c, ok := doc["content"].([]any); ok && len(c) > 0 {
				if m, ok := c[0].(map[string]any); ok {
					text += "\n\n--- Best hit in full (as read_knowledge returns it) ---\n" + fmt.Sprint(m["text"])
				}
			}
			structured["best_document"] = doc["structuredContent"]
		}
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": structured,
		"isError":           false,
	}, nil
}

func (s *Server) callExplore(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.explore == nil {
		return toolError("relationship exploration is not available on this server"), nil
	}
	var a struct {
		Seed    string `json:"seed"`
		MaxHops int    `json:"max_hops"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
	}
	if strings.TrimSpace(a.Seed) == "" {
		return toolError("seed is required"), nil
	}
	maxHops := a.MaxHops
	if maxHops <= 0 {
		maxHops = 3
	}

	results, err := s.explore.Explore(ctx, claimsJSON, a.Seed, maxHops)
	if err != nil {
		if errors.Is(err, ErrExploreRejected) {
			return toolError(strings.TrimPrefix(err.Error(), ErrExploreRejected.Error()+": ")), nil
		}
		s.logger.Error("mcp explore failed", "err", err)
		return toolError("internal error while exploring relationships"), nil
	}

	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatExploreResults(results)}},
		"structuredContent": map[string]any{"results": results},
		"isError":           false,
	}, nil
}

// formatResults renders hits as readable text with citations for the model.
// truncated appends a visible warning instead of
// letting the model treat a capped list as if it were everything that matches.
func formatResults(results []search.Result, truncated bool) string {
	if len(results) == 0 {
		return "No results (either nothing matches, or it's outside your permissions)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d result(s):\n", len(results))
	noted := map[string]bool{}
	for i, r := range results {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, r.Title)
		fmt.Fprintf(&b, "   %s\n", strings.TrimSpace(r.Content))
		if r.Source != nil {
			fmt.Fprintf(&b, "   source: %s\n", r.Source)
		}
		mark := resultMark(r.Approved, r.Rejected)
		switch {
		case r.MatchedByID:
			// Score is a meaningless constant here (see search.Result.MatchedByID)
			// — showing it would look like a relevance signal it isn't.
			fmt.Fprintf(&b, "   (document_id=%s, chunk=%s, matched by id%s)\n", r.DocumentID, chunkOf(r), mark)
		case r.VectorDistance != nil:
			// Shown, not filtered on: a caller judges relevance itself instead
			// of trusting a hidden pass/fail cutoff (see search.Result's doc
			// comment). Roughly: well under 0.4 is a strong match, above 0.6
			// is often unrelated — but that's corpus-dependent, not a rule.
			fmt.Fprintf(&b, "   (document_id=%s, chunk=%s, score=%.4f, vector_distance=%.3f%s%s)\n",
				r.DocumentID, chunkOf(r), r.Score, *r.VectorDistance, rerankMark(r), mark)
		default:
			fmt.Fprintf(&b, "   (document_id=%s, chunk=%s, score=%.4f%s%s)\n", r.DocumentID, chunkOf(r), r.Score, rerankMark(r), mark)
		}
		if r.Rejected && !noted[r.DocumentID] {
			noted[r.DocumentID] = true
			fmt.Fprintf(&b, "   %s\n", rejectionNote(DocumentSummary{Rejected: true, RejectedReason: r.RejectedReason}))
		}
	}
	if truncated {
		fmt.Fprintf(&b, "\nNote: this list is NOT exhaustive — more matches likely exist beyond what's shown. Narrow the query (more specific terms) instead of treating this as everything.\n")
	}
	return b.String()
}

// rerankMark is the cross-encoder's score of a hit when the optional reranking
// stage ordered it, appended after the RRF score; empty otherwise, so
// the line reads exactly as before when reranking is off.
func rerankMark(r search.Result) string {
	if r.RerankScore == nil {
		return ""
	}
	return fmt.Sprintf(", rerank_score=%.3f", *r.RerankScore)
}

// chunkOf names a hit's place in its document: "3 of 12", so the reader can
// tell a fragment from the whole (read_knowledge returns the whole).
func chunkOf(r search.Result) string {
	if r.ChunkCount > 0 {
		return fmt.Sprintf("%d of %d", r.ChunkIndex, r.ChunkCount)
	}
	return strconv.Itoa(r.ChunkIndex)
}

// formatExploreResults renders a traversal's results as readable text.
func formatExploreResults(results []ExploreResult) string {
	if len(results) == 0 {
		return "No connections found (either none exist, or they're outside your permissions)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d connection(s):\n", len(results))
	for i, r := range results {
		fmt.Fprintf(&b, "\n%d. %s (%s)\n", i+1, r.EntityName, r.EntityType)
		fmt.Fprintf(&b, "   backed by document_id(s): %s\n", strings.Join(r.DocumentIDs, ", "))
	}
	return b.String()
}
