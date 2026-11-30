// GraphRAG exposure: multi-hop entity/relationship traversal (internal/graph)
// over REST and MCP, both funneling through exploreRelated so the RLS
// filtering only lives in one place.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// defaultExploreHops matches internal/graph's own bias toward shallow
// traversal — enough for "company -> meeting -> contract -> deadline" without
// a caller having to think about a hop count at all.
const defaultExploreHops = 3

// graphRelated is one entity found by exploreRelated, already RLS-filtered.
type graphRelated struct {
	EntityName  string   `json:"entity_name"`
	EntityType  string   `json:"entity_type"`
	DocumentIDs []string `json:"document_ids"`
}

// exploreRelated runs a graph traversal from seed, then drops any candidate
// whose path relies on even one document the caller cannot see. This is the
// two-step filtering internal/graph's own package doc points to: the graph
// itself has no notion of RLS (it is a separate Postgres instance with no
// `authenticated` role or JWT claims), so visibility is re-checked here
// against the real documents table, under the caller's own RLS context —
// exactly the same check normal search already relies on, not a duplicate of
// the access rule.
func exploreRelated(ctx context.Context, database *db.DB, graphClient *graph.Client, claimsJSON, seed string, maxHops int) ([]graphRelated, error) {
	results := []graphRelated{}
	if graphClient == nil {
		return results, nil
	}

	candidates, err := graphClient.Traverse(ctx, seed, maxHops)
	if err != nil {
		return nil, fmt.Errorf("traverse graph: %w", err)
	}
	if len(candidates) == 0 {
		return results, nil
	}

	// Every document a result depends on must be visible: the documents behind
	// its edges, the document the result itself stands for (a document node is
	// named after its title), and any document node the walk started from.
	allDocIDs := map[string]bool{}
	for _, c := range candidates {
		for _, id := range candidateDocuments(c) {
			allDocIDs[id] = true
		}
	}
	ids := make([]string, 0, len(allDocIDs))
	for id := range allDocIDs {
		ids = append(ids, id)
	}

	visible := map[string]bool{}
	err = database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// RLS decides who may see a document; whether it counts as current is the
		// search's rule (knowledge.search_chunks): invalidated or not yet valid never,
		// expired only for admin/supervisor. A relation backed by a document search
		// would not return is not shown either.
		rows, err := tx.Query(ctx, `
			select d.id::text from public.documents d
			where d.id = any($1::uuid[])
			  and d.valid
			  and (d.valid_from is null or d.valid_from <= now())
			  and (d.valid_until is null or d.valid_until >= now() or knowledge.can_see_all())
		`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			visible[id] = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("check document visibility: %w", err)
	}

	for _, c := range candidates {
		allVisible := true
		for _, id := range candidateDocuments(c) {
			if !visible[id] {
				allVisible = false
				break
			}
		}
		if !allVisible {
			continue
		}
		results = append(results, graphRelated{EntityName: c.Name, EntityType: c.Type, DocumentIDs: c.DocumentIDs})
	}
	return results, nil
}

// candidateDocuments lists every document whose visibility decides whether c may
// be shown.
func candidateDocuments(c graph.Related) []string {
	ids := append([]string(nil), c.DocumentIDs...)
	if d := c.DocumentID(); d != "" {
		ids = append(ids, d)
	}
	return append(ids, c.StartDocumentIDs...)
}

// graphExploreBody is the JSON body for POST /api/v1/graph/explore.
type graphExploreBody struct {
	Seed string `json:"seed"`
	// MaxHops defaults to defaultExploreHops when zero/omitted; internal/graph
	// clamps it to its own [1, maxTraversalHops] range regardless.
	MaxHops int `json:"max_hops"`
}

// graphExploreHandler is the REST counterpart to the MCP explore_relationships
// tool — same underlying exploreRelated, same RLS filtering, for non-MCP
// clients and the web frontend.
func graphExploreHandler(database *db.DB, graphClient *graph.Client, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var body graphExploreBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || strings.TrimSpace(body.Seed) == "" {
			writeError(w, http.StatusBadRequest, errSeedRequired)
			return
		}
		maxHops := body.MaxHops
		if maxHops <= 0 {
			maxHops = defaultExploreHops
		}

		results, err := exploreRelated(r.Context(), database, graphClient, principal.ClaimsJSON, body.Seed, maxHops)
		switch {
		case errors.Is(err, graph.ErrSeedTooShort):
			writeError(w, http.StatusBadRequest, errSeedTooShort)
			return
		case errors.Is(err, graph.ErrTraversalTooBroad):
			writeError(w, http.StatusUnprocessableEntity, errTraversalTooBroad)
			return
		}
		if err != nil {
			logger.Error("graph explore failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": results})
	}
}

// mcpGraphAdapter bridges the MCP explore_relationships tool to
// exploreRelated. Implements mcp.Explorer.
type mcpGraphAdapter struct {
	db    *db.DB
	graph *graph.Client
}

func (a mcpGraphAdapter) Explore(ctx context.Context, claimsJSON, seed string, maxHops int) ([]mcp.ExploreResult, error) {
	if maxHops <= 0 {
		maxHops = defaultExploreHops
	}
	rows, err := exploreRelated(ctx, a.db, a.graph, claimsJSON, seed, maxHops)
	if err != nil {
		if errors.Is(err, graph.ErrSeedTooShort) || errors.Is(err, graph.ErrTraversalTooBroad) {
			return nil, fmt.Errorf("%w: %s", mcp.ErrExploreRejected, strings.TrimPrefix(err.Error(), "traverse graph: "))
		}
		return nil, err
	}
	out := make([]mcp.ExploreResult, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcp.ExploreResult{EntityName: r.EntityName, EntityType: r.EntityType, DocumentIDs: r.DocumentIDs})
	}
	return out, nil
}

// documentRelationsHandler serves GET /api/v1/documents/{id}/relations — the
// relations tab of a document's page, see doclist.Relations. Without a
// graph database the list is empty; the document's graph_status says why.
func documentRelationsHandler(database *db.DB, graphClient *graph.Client, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		relations, err := doclist.Relations(r.Context(), database, graphClient, principal.ClaimsJSON, docID)
		switch {
		case errors.Is(err, doclist.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case err != nil:
			logger.Error("document relations failed", "document_id", docID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"document_id": docID, "relations": relations})
	}
}
