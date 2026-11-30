package ingest

// Graph enrichment: storing a document's entities and relations in the graph database.

import (
	"context"
	"fmt"

	"github.com/odinscode-dev/the-knowledge/internal/graph"
)

// GraphOutcome is the result of one graph enrichment attempt, persisted onto
// documents.graph_status/_detail/_checked_at (migration 0016) so a failure or
// a skip is visible without reading logs.
type GraphOutcome struct {
	// Status is "disabled", "ok" or "failed" — matching the DB check constraint —
	// or graphUnchanged, which is never stored (see enrichGraph).
	Status string
	Detail string // human-readable reason/error; empty for a plain "ok"
	// retry marks a failure of the graph database itself (unreachable, a broken
	// connection), which the index queue tries again; a failure the input causes
	// (too many entities) is final.
	retry bool
}

// graphUnchanged is the outcome of an update that brought no extraction of its
// own: the document keeps its edges and its recorded graph status.
const graphUnchanged = "unchanged"

// enrichGraph resolves entities/relations for a document — always the
// caller's own extraction (meta.GraphEntities/GraphRelations; required on the
// add_knowledge/update_knowledge MCP tools — there
// is no server-side extraction call) — and, only once that succeeds,
// replaces the document's existing edges with them.
//
// replaceExisting distinguishes Update (true: an edit that must not wipe
// existing graph edges before the REPLACEMENT is confirmed stored) from
// Ingest (false: nothing exists yet to wipe). If Store fails (e.g. the
// graph-db sidecar unreachable), existing edges are left completely
// untouched — a document keeps whatever graph data it had before rather than
// being wiped to nothing on a transient failure. The old edges may describe a
// now-superseded text, but a stale, non-empty picture beats silently erasing
// it: old data stays until new data is safely in place.
func (s *Service) enrichGraph(ctx context.Context, docID string, meta Meta, replaceExisting bool) GraphOutcome {
	if s.graphClient == nil {
		return GraphOutcome{Status: "disabled", Detail: "GraphRAG not configured (no graph database)"}
	}
	if !meta.GraphExtractionProvided {
		// An update without an extraction of its own — a person correcting the
		// text in the web interface, or restoring a version — keeps the
		// document's relations: nothing says they are wrong, and dropping them
		// would lose what an agent modelled by hand. Only the document's own
		// node takes the new title, and its recorded status stays as it was.
		if replaceExisting {
			if err := s.graphClient.RenameDocumentNode(ctx, docID, meta.Title); err != nil {
				return GraphOutcome{Status: "failed", Detail: fmt.Sprintf("rename document node: %s", err), retry: true}
			}
			return GraphOutcome{Status: graphUnchanged}
		}
		return GraphOutcome{Status: "disabled", Detail: "no caller-supplied entities/relations"}
	}
	// Each entity and relation is one round trip to the graph database, in turn, on a
	// small pool that every other write and read of the graph shares.
	if len(meta.GraphEntities) > MaxGraphEntities || len(meta.GraphRelations) > MaxGraphRelations {
		return GraphOutcome{Status: "failed", Detail: fmt.Sprintf("too many entities or relations for one document (at most %d entities and %d relations); the document is stored, its graph links are not", MaxGraphEntities, MaxGraphRelations)}
	}
	// Trusted as-is, even if empty — an empty caller-supplied extraction is a
	// deliberate "nothing to link" answer (see Meta.GraphExtractionProvided).
	entities, relations := graph.ResolveExtraction(docID, meta.GraphEntities, meta.GraphRelations)

	// One transaction on the graph database: the document's own subject node (UUID-bound, it carries
	// the authoritative title, so a retitle never orphans inbound edges; written before the
	// edges so relations from/to "self" find their endpoint), the entities and relations, and, for an
	// edit, the removal of the edges the document had before. If anything fails the graph keeps its
	// previous edges; deleting first and writing afterwards lost them for good, because the entities
	// come from the caller.
	if err := s.graphClient.ReplaceDocument(ctx, docID, meta.Title, entities, relations, replaceExisting); err != nil {
		return GraphOutcome{Status: "failed", Detail: err.Error(), retry: true}
	}
	return GraphOutcome{Status: "ok"}
}
