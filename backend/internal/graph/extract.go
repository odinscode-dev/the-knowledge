package graph

import (
	"context"
	"fmt"
	"strings"
)

// RawEntity is one entity as a caller (an MCP client doing its own
// extraction — see ResolveExtraction) describes it: a LOCAL id scoped to one
// extraction batch, never the graph's own stable cross-document id.
type RawEntity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// RawRelation is one relation between two RawEntity.ID values from the same batch.
type RawRelation struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

// SelfLocalID is the reserved local id that refers to THIS document's own
// subject node (UUID-bound, DocumentNodeID). A caller uses it in relations
// (from/to) to link the document itself to the entities/documents it concerns.
// It is never emitted as an Entity — the subject node is written
// authoritatively by UpsertDocumentNode with the real title — so a caller must
// not declare an entity with this id (one that does is ignored).
const SelfLocalID = "self"

// ResolveExtraction turns a batch of local-id-scoped entities/relations — the
// caller's own extraction (see internal/ingest.Meta's GraphEntities/
// GraphRelations, required on the add_knowledge/update_knowledge MCP tools)
// — into graph-ready Entity/Relation values, by
// resolving local ids to this package's stable ids: a shared entity to its
// name-derived id (normalizeEntityID) so the SAME real-world entity mentioned
// in different documents merges into one node, and a cross-reference to another
// TK document (RawEntity.Type == "document", Name == that document's UUID) to
// its UUID-bound DocumentNodeID so a retitle never breaks the link.
// The reserved local id "self" (SelfLocalID)
// resolves to THIS document's own subject node. A relation referencing an id
// missing from the entities list (or referencing itself) is dropped rather
// than failing the whole batch.
//
// There used to also be a server-side Claude-based extraction path here
// (Extractor/NewExtractor/Extract, an ANTHROPIC_API_KEY call) as a fallback
// for a caller that did not supply its own entities/relations. Removed:
// no deployment ever configured that
// key, and once entities/relations became a mandatory MCP parameter there was
// no remaining caller that could have relied on it.
func ResolveExtraction(ownDocID string, rawEntities []RawEntity, rawRelations []RawRelation) ([]Entity, []Relation) {
	localToGlobal := make(map[string]string, len(rawEntities)+1)
	// "self" is this document's own subject node — resolvable as a relation
	// endpoint, but not emitted as an Entity (UpsertDocumentNode owns it).
	localToGlobal[SelfLocalID] = DocumentNodeID(ownDocID)

	entities := make([]Entity, 0, len(rawEntities))
	for _, re := range rawEntities {
		name := strings.TrimSpace(re.Name)
		typ := strings.TrimSpace(re.Type)
		if re.ID == "" || name == "" || typ == "" || re.ID == SelfLocalID {
			continue
		}
		if strings.EqualFold(typ, documentNodeType) {
			// Cross-reference to another TK document: name is its UUID, id is
			// UUID-bound, and name/type must not overwrite the target's own.
			id := DocumentNodeID(name)
			localToGlobal[re.ID] = id
			entities = append(entities, Entity{ID: id, Name: name, Type: documentNodeType, IsDocumentRef: true})
			continue
		}
		id := normalizeEntityID(typ, name)
		localToGlobal[re.ID] = id
		entities = append(entities, Entity{ID: id, Name: name, Type: typ})
	}

	relations := make([]Relation, 0, len(rawRelations))
	for _, rr := range rawRelations {
		fromID, ok1 := localToGlobal[rr.From]
		toID, ok2 := localToGlobal[rr.To]
		typ := strings.TrimSpace(rr.Type)
		if !ok1 || !ok2 || typ == "" || fromID == toID {
			continue
		}
		relations = append(relations, Relation{FromID: fromID, ToID: toID, Type: typ})
	}

	return entities, relations
}

// normalizeEntityID derives a stable, cross-document id for an entity from
// its type and name, so "Growdog GmbH" mentioned in two different documents
// merges into the same graph node instead of duplicating. A simple
// normalized-name heuristic, not real alias/coreference resolution ("Growdog"
// and "Growdog GmbH" stay two different nodes) — deliberately deferred, see
// ticket #11.
//
// A shared entity never gets an id in the document nodes' namespace: type "doc"
// would otherwise yield "doc:<uuid>" and overwrite that document's own node (its
// name is the document's title) from any document that names it so.
func normalizeEntityID(entityType, name string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(name), " "))
	id := strings.ToLower(strings.TrimSpace(entityType)) + ":" + norm
	if strings.HasPrefix(id, documentNodePrefix) {
		return "entity-" + id
	}
	return id
}

// Store upserts already-resolved entities/relations into the graph, tagged
// with docID. A no-op, without error, on a nil Client.
func Store(ctx context.Context, client *Client, docID string, entities []Entity, relations []Relation) error {
	if client == nil {
		return nil
	}
	return storeOn(ctx, client.pool, docID, entities, relations)
}

func storeOn(ctx context.Context, q queryer, docID string, entities []Entity, relations []Relation) error {
	for _, e := range entities {
		if err := upsertEntity(ctx, q, e); err != nil {
			return fmt.Errorf("upsert entity %q: %w", e.ID, err)
		}
	}
	for _, r := range relations {
		if err := upsertRelation(ctx, q, docID, r); err != nil {
			return fmt.Errorf("upsert relation %s->%s: %w", r.FromID, r.ToID, err)
		}
	}
	return nil
}
