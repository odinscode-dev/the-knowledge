package mcp

import (
	"context"
	"encoding/json"
)

const (
	curatorFindingsToolName = "curator_findings"
	curatorGapsToolName     = "curator_gaps"
)

// Curator is the read-only view of the curator's report: what is wrong with the
// corpus, per document, as the last runs found it. Admin and supervisor only; it never
// changes a document or a finding.
type Curator interface {
	Report(ctx context.Context, claimsJSON, kind, severity string, limit int) (any, error)
	// Gaps is the knowledge gap analysis of the last days days.
	Gaps(ctx context.Context, claimsJSON string, days int) (any, error)
}

// SetCurator adds the curator tool to the server.
func (s *Server) SetCurator(c Curator) { s.curator = c }

func curatorToolDefinition() map[string]any {
	return map[string]any{
		"name":  curatorFindingsToolName,
		"title": "Curator findings",
		"description": "ADMIN OR SUPERVISOR ONLY. What the curator found wrong with the corpus in its last runs, the most severe first: documents in no department (no_department), without search passages (no_chunks), past their validity (expired), with a reference to a document that is gone or in the trash (broken_reference) — high; " +
			"stating no relation in the graph (no_relations), expiring soon (expiring), drafts or rejected documents nobody decided on (stale_pending, stale_rejected), a document the server ships (Agent Guide, welcome text) that was edited by hand, so a newer shipped version was not applied (seed_outdated: compare it with the resource knowledge://shipped/agent-guide or knowledge://shipped/user-guide/<lang>, then update the document; that update counts as the decision), referring to an invalid document (reference_to_invalid) or by title instead of UUID (malformed_reference, fix: a document entity named with the UUID) — medium; " +
			"too large (too_large), cut by length rather than topic (chunks_at_limit), with chunks that hold only a heading (heading_only) or end on a colon, cut off from the list or code they announce (torn_intro), with okf:// addresses of the knowledge base before TK that nothing resolves (legacy_reference), sharing several passages with another document in force (duplicate_candidate: detail.partners names the other documents; read both and decide, the curator never merges) — low. " +
			"Each finding names the document (id and title) and carries numbers in detail; new marks one first seen in the last run; resolved lists what the last run no longer found (fixed since the run before). counts are the open findings per kind; history is the number of open findings after each recent run (the trend); last_run says when it ran and whether it failed. Findings an admin accepted are muted: left out of the list, counted in muted, listed with reason and end date in mutes. " +
			"enabled false means an admin switched the curator off: then there are no findings. Read-only: fix a document with the usual tools; the next run notices.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind": map[string]any{"type": "string", "description": "Optional. Only this kind.", "enum": []string{
					"no_relations", "no_department", "no_chunks",
					"broken_reference", "reference_to_invalid", "malformed_reference", "legacy_reference", "duplicate_candidate", "too_large", "chunks_at_limit", "heading_only", "torn_intro",
					"expired", "expiring", "stale_pending", "stale_rejected", "seed_outdated",
				}},
				"severity": map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}, "description": "Optional. Only this severity."},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 1000, "description": "Optional. How many findings to list (default 200); total says how many there are."},
			},
		},
	}
}

func (s *Server) callCurator(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.curator == nil {
		return toolError("the curator is not available on this server"), nil
	}
	var a struct {
		Kind     string `json:"kind"`
		Severity string `json:"severity"`
		Limit    int    `json:"limit"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	out, err := s.curator.Report(ctx, claimsJSON, a.Kind, a.Severity, a.Limit)
	if err != nil {
		return toolError(err.Error()), nil
	}
	pretty, merr := json.MarshalIndent(out, "", "  ")
	if merr != nil {
		s.logger.Error("mcp curator marshal failed", "err", merr)
		return toolError("internal error while reading the curator's report"), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(pretty)}},
		"structuredContent": out,
		"isError":           false,
	}, nil
}

func curatorGapsToolDefinition() map[string]any {
	return map[string]any{
		"name":  curatorGapsToolName,
		"title": "Curator knowledge gaps",
		"description": "ADMIN OR SUPERVISOR ONLY. What people and agents search for without a good answer, from the anonymous search log (no user, no time of day; secrets masked). " +
			"Searches are grouped by their words in any order (key); a group searched at least min_searches times whose median best hit is farther than weak_distance, or has no vector hit at all (median_distance null), is a candidate: the knowledge may be missing, or a document exists but is not found. " +
			"Each group gives the most frequent spelling (term), how often it was searched (searches, split into web and mcp), first and last day, the share without a vector hit, the share the full-text search answered, and the document most often ranked first (top_document_id, top_title). " +
			"decided lists the groups an admin already decided on: gap (missing; reference names the ticket or task), findability (the document gets reworded) or ignore (does not belong in TK; never listed again). " +
			"Read-only: an admin decides in the web interface. enabled false means the curator is switched off.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"days": map[string]any{"type": "integer", "minimum": 1, "maximum": 365, "description": "Optional. The window, today included (default 30)."},
			},
		},
	}
}

func (s *Server) callCuratorGaps(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.curator == nil {
		return toolError("the curator is not available on this server"), nil
	}
	var a struct {
		Days int `json:"days"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	out, err := s.curator.Gaps(ctx, claimsJSON, a.Days)
	if err != nil {
		return toolError(err.Error()), nil
	}
	pretty, merr := json.MarshalIndent(out, "", "  ")
	if merr != nil {
		s.logger.Error("mcp curator gaps marshal failed", "err", merr)
		return toolError("internal error while reading the knowledge gaps"), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(pretty)}},
		"structuredContent": out,
		"isError":           false,
	}, nil
}
