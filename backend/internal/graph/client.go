// Package graph is the GraphRAG layer: entities and relationships extracted
// from documents, stored in Apache AGE (a Cypher extension on a SEPARATE
// Postgres instance — never the Supabase database) and queried for multi-hop
// traversal.
//
// The graph is derived data: public.documents in the main database is the
// only source of truth. Every entity/relationship carries the source
// document's id, and the whole graph is rebuildable from the main database's
// documents if it is ever lost.
//
// Every exported method is nil-receiver-safe: a nil *Client (no
// KS_GRAPH_DATABASE_URL configured) makes GraphRAG a no-op rather than an
// error, so a deployment that does not want this optional layer just omits
// the config and gets ordinary ingest/search behavior unchanged.
package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// graphName is the single AGE graph this package uses (created once by
// graph-db/init.sql). Not configurable — one graph is enough for this app.
const graphName = "knowledge"

// Client talks to the Apache AGE Postgres instance.
type Client struct {
	pool *pgxpool.Pool
}

// ErrUnreachable means the graph database did not answer when the client was
// opened. The client is still returned and usable: its pool connects on the
// next call, so GraphRAG comes back by itself once the database is up.
var ErrUnreachable = errors.New("graph database not reachable yet")

// Open connects to the graph database. An empty url means GraphRAG is
// disabled: it returns (nil, nil) rather than an error, so callers can treat
// a nil *Client as "feature off" throughout.
//
// A database that does not answer yet is no reason to switch GraphRAG off for
// the life of the process: when Docker restarts every container at once, the
// server is up before the graph database (a document written after
// such a restart would get no graph). Open then returns the client together with
// ErrUnreachable; each call reports its own failure until the database
// answers. Only a configuration that can never work (an unparsable url) gives
// no client.
func Open(ctx context.Context, url string) (*Client, error) {
	if url == "" {
		return nil, nil
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse graph database url: %w", err)
	}
	// LOAD and search_path are per-session state; pgxpool hands out pooled
	// connections across unrelated calls, so every connection needs this run
	// once, right after it is established — not once per query.
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		// A login without superuser may not LOAD a library (42501); the graph
		// server preloads AGE for it (shared_preload_libraries), so that is fine.
		if _, err := conn.Exec(ctx, `LOAD 'age'`); err != nil {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				return err
			}
		}
		_, err := conn.Exec(ctx, `SET search_path = ag_catalog, "$user", public`)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create graph pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		return &Client{pool: pool}, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	return &Client{pool: pool}, nil
}

// Close releases the pool. Safe to call on a nil Client.
func (c *Client) Close() {
	if c == nil {
		return
	}
	c.pool.Close()
}

// documentNodeType is the type stored on a document's own subject node. A
// document is always this type, so its display name (the title) can change
// freely without ever changing the node's identity — see DocumentNodeID.
const documentNodeType = "document"

// DocumentNodeID is the stable graph id of a TK document's own subject node:
// its UUID, never its title. This is the whole
// point of the UUID binding — a document can be retitled and every edge
// pointing at it stays valid, because the id never derives from the mutable
// title. Shared, non-document entities (people, companies, external tools)
// keep the name-derived id from normalizeEntityID; only documents are bound
// to their UUID.
func DocumentNodeID(docID string) string {
	return documentNodePrefix + docID
}

// documentNodePrefix starts the graph id of every document node.
const documentNodePrefix = "doc:"

// Entity is one node in the graph — the result of extracting a document.
type Entity struct {
	// ID identifies the real-world thing this node represents, so the SAME
	// entity mentioned in different documents merges into one node instead of
	// duplicating. For a document node it is DocumentNodeID (UUID-bound); for a
	// shared entity it is normalizeEntityID(type, name) — a real
	// alias/coreference resolution ("Growdog" == "Growdog GmbH") is a harder
	// problem, deliberately deferred (see ticket #11).
	ID   string
	Name string
	// Type is free text chosen by the extractor: "person", "company",
	// "contract", "meeting", "deadline", … — not a fixed enum, so the graph
	// never has to be migrated when a new kind of thing shows up in a document.
	Type string
	// IsDocumentRef marks a node that stands for ANOTHER TK document, referenced
	// by this one (a cross-reference). Its identity is UUID-bound and its
	// name/type are owned by that document's own ingest — so a reference must
	// NOT overwrite them (it may run before the target document is ingested, or
	// with a stale title). A document's OWN subject node is upserted separately
	// via UpsertDocumentNode with the authoritative title; this flag is only for
	// the pointing side. Never set for a shared, name-derived entity.
	IsDocumentRef bool
}

// Relation is one directed edge between two entities, found in one document.
type Relation struct {
	FromID string
	ToID   string
	// Type is free text describing the relationship, e.g. "employs",
	// "party_to", "attended", "has_deadline".
	Type string
}

// cypher runs a Cypher query against the knowledge graph. columns must name
// and type every value the query's RETURN clause produces, in order (AGE
// requires this to match exactly — "return row and column definition list do
// not match" otherwise), e.g. "name agtype, kind agtype". params, when
// non-nil, is marshalled to JSON and passed as AGE's third cypher() argument
// — which AGE's query planner requires to be a genuine bind parameter (a
// literal, even cast to agtype, is rejected: "third argument of cypher
// function must be a parameter"), so this always goes through pgx's own
// parameter binding, never string interpolation into the query text.
func (c *Client) cypher(ctx context.Context, query, columns string, params map[string]any) (pgx.Rows, error) {
	return cypherOn(ctx, c.pool, query, columns, params)
}

// queryer is what a cypher statement runs on: the pool, or one transaction of it.
type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func cypherOn(ctx context.Context, q queryer, query, columns string, params map[string]any) (pgx.Rows, error) {
	sql := fmt.Sprintf(`SELECT * FROM cypher('%s', $$%s$$, $1) AS (%s)`, graphName, query, columns)
	if params == nil {
		params = map[string]any{}
	}
	body, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal cypher params: %w", err)
	}
	return q.Query(ctx, sql, string(body))
}

// UpsertEntity creates or updates one entity node. MERGE on entity_id, so
// calling this again for the same ID (e.g. the same company mentioned in a
// second document) updates the existing node instead of duplicating it.
//
// A document-reference node (Entity.IsDocumentRef) is only MERGEd into
// existence, never overwritten: its name/type belong to the target document's
// own ingest (UpsertDocumentNode), so a cross-reference must not clobber them
// with a possibly-stale or empty title. ON CREATE SET seeds a placeholder
// name/type for the case where the reference is stored before the target
// document has ever been ingested — replaced by the real title as soon as that
// document is.
func (c *Client) UpsertEntity(ctx context.Context, e Entity) error {
	if c == nil {
		return nil
	}
	return upsertEntity(ctx, c.pool, e)
}

func upsertEntity(ctx context.Context, q queryer, e Entity) error {
	if e.IsDocumentRef {
		// COALESCE, not a plain SET: seed name/type only when the node does not
		// have them yet (a reference stored before its target document was ever
		// ingested), never overwrite the authoritative title a target's own
		// UpsertDocumentNode already wrote. AGE has no ON CREATE SET, so this
		// COALESCE is how "set on create only" is expressed.
		rows, err := cypherOn(ctx, q, `
			MERGE (e:Entity {entity_id: $entity_id})
			SET e.name = COALESCE(e.name, $name), e.type = COALESCE(e.type, $type)
			RETURN e
		`, "e agtype", map[string]any{"entity_id": e.ID, "name": e.Name, "type": documentNodeType})
		if err != nil {
			return fmt.Errorf("upsert document reference: %w", err)
		}
		rows.Close()
		return rows.Err()
	}
	rows, err := cypherOn(ctx, q, `
		MERGE (e:Entity {entity_id: $entity_id})
		SET e.name = $name, e.type = $type
		RETURN e
	`, "e agtype", map[string]any{"entity_id": e.ID, "name": e.Name, "type": e.Type})
	if err != nil {
		return fmt.Errorf("upsert entity: %w", err)
	}
	rows.Close()
	return rows.Err()
}

// UpsertDocumentNode creates or updates a document's own subject node, bound to
// its UUID (DocumentNodeID) with the title as a mutable attribute. Called on
// every ingest/update so a retitle is a plain SET on the same stable node and
// every inbound edge survives. This is the only
// path that authoritatively writes a document node's name.
func (c *Client) UpsertDocumentNode(ctx context.Context, docID, title string) error {
	if c == nil {
		return nil
	}
	return upsertDocumentNode(ctx, c.pool, docID, title)
}

func upsertDocumentNode(ctx context.Context, q queryer, docID, title string) error {
	rows, err := cypherOn(ctx, q, `
		MERGE (e:Entity {entity_id: $entity_id})
		SET e.name = $name, e.type = $type
		RETURN e
	`, "e agtype", map[string]any{"entity_id": DocumentNodeID(docID), "name": title, "type": documentNodeType})
	if err != nil {
		return fmt.Errorf("upsert document node: %w", err)
	}
	rows.Close()
	return rows.Err()
}

// RenameDocumentNode sets a document's own subject node to its new title, if
// the node exists — an update that brings no extraction of its own must not
// create a node for a document that never had one.
func (c *Client) RenameDocumentNode(ctx context.Context, docID, title string) error {
	if c == nil {
		return nil
	}
	rows, err := c.cypher(ctx, `
		MATCH (e:Entity {entity_id: $entity_id})
		SET e.name = $name
		RETURN e
	`, "e agtype", map[string]any{"entity_id": DocumentNodeID(docID), "name": title})
	if err != nil {
		return fmt.Errorf("rename document node: %w", err)
	}
	rows.Close()
	return rows.Err()
}

// UpsertRelation creates or updates one directed edge between two entities
// (both must already exist — call UpsertEntity first), tagged with the
// document it came from. MERGE on (from, to, type, document_id): re-ingesting
// the same document does not duplicate the edge.
func (c *Client) UpsertRelation(ctx context.Context, docID string, r Relation) error {
	if c == nil {
		return nil
	}
	return upsertRelation(ctx, c.pool, docID, r)
}

func upsertRelation(ctx context.Context, q queryer, docID string, r Relation) error {
	rows, err := cypherOn(ctx, q, `
		MATCH (a:Entity {entity_id: $from_id}), (b:Entity {entity_id: $to_id})
		MERGE (a)-[rel:RELATED {type: $type, document_id: $document_id}]->(b)
		RETURN rel
	`, "rel agtype", map[string]any{
		"from_id":     r.FromID,
		"to_id":       r.ToID,
		"type":        r.Type,
		"document_id": docID,
	})
	if err != nil {
		return fmt.Errorf("upsert relation: %w", err)
	}
	rows.Close()
	return rows.Err()
}

// DeleteDocument removes every RELATED edge tagged with this document_id —
// the graph's only per-document data (see Relation/UpsertRelation: an Entity
// node itself carries no document_id, since the SAME entity can be, and
// often is, shared across many documents' edges). A document being deleted
// or corrected therefore only ever removes ITS edges, never an Entity node
// another document still points to.
//
// Known limitation, accepted rather than built around: an Entity that ends
// up with zero remaining edges after this is left in place, not garbage
// collected. It is harmless (Traverse only follows edges, so an edgeless
// node cannot surface in a result) but not swept up either — the same
// best-effort spirit as the rest of GraphRAG enrichment in this package.
func (c *Client) DeleteDocument(ctx context.Context, docID string) error {
	if c == nil {
		return nil
	}
	return deleteDocument(ctx, c.pool, docID)
}

func deleteDocument(ctx context.Context, q queryer, docID string) error {
	rows, err := cypherOn(ctx, q, `
		MATCH ()-[rel:RELATED {document_id: $document_id}]->()
		DELETE rel
		RETURN rel
	`, "rel agtype", map[string]any{"document_id": docID})
	if err != nil {
		return fmt.Errorf("delete document from graph: %w", err)
	}
	rows.Close()
	return rows.Err()
}

// maxTraversalHops caps how far a traversal walks. Deliberately small: the
// graph is meant for shallow multi-hop links (company -> meeting -> contract
// -> deadline), not general graph analytics — see the decision doc's
// accepted limitation on path expressiveness.
const maxTraversalHops = 4

// Bounds on one traversal. A seed is matched as a substring, and the pattern below
// enumerates every path from every match, so a short seed on a dense graph is
// combinatorial: on production data seed "a" with one hop already takes 19 s and
// returns 460 KB. Without a bound one request holds a graph connection (the pool
// is small and ingest writes need it too) for as long as it likes.
const (
	minSeedRunes    = 3
	traverseTimeout = 10 * time.Second
	maxTraverseRows = 5000
)

var (
	// ErrSeedTooShort: the seed would match nearly every entity.
	ErrSeedTooShort = errors.New("the seed is too short: use at least 3 characters of an entity name")
	// ErrTraversalTooBroad: the seed matches too much for the number of hops asked
	// for; the caller should use a more specific seed or fewer hops.
	ErrTraversalTooBroad = errors.New("the seed matches too many connections: use a more specific name or fewer max_hops")
)

// Related is one entity found by a traversal, together with every document
// that contributed an edge on the path to it. A caller (httpapi/mcp) must
// verify EACH of DocumentIDs is visible to the requester (the existing
// search RLS check) before showing this result — a path is only safe to
// reveal if every document backing it is one the caller may see; see
// internal/httpapi's graph handler for where that filtering happens. This
// package has no notion of RLS itself, by design (it is a second Postgres
// instance with no `authenticated` role or JWT claims at all).
type Related struct {
	EntityID    string
	Name        string
	Type        string
	DocumentIDs []string
	// StartDocumentIDs are the documents whose own nodes matched the seed as a
	// starting point. A document node is named after the document's title, so a
	// result reached from one the caller may not see would confirm that title.
	StartDocumentIDs []string
}

// DocumentID returns the document a Related entity stands for, or "" when it is
// an ordinary entity.
func (r Related) DocumentID() string { return Node{EntityID: r.EntityID}.DocumentID() }

// Traverse finds every entity reachable from a starting entity whose name
// contains seed (case-insensitive substring — callers pass a natural-language
// reference, not a stored entity's exact name), up to maxHops relationship
// hops in either direction. maxHops is clamped to [1, maxTraversalHops].
func (c *Client) Traverse(ctx context.Context, seed string, maxHops int) ([]Related, error) {
	if c == nil {
		return nil, nil
	}
	if maxHops < 1 {
		maxHops = 1
	}
	if maxHops > maxTraversalHops {
		maxHops = maxTraversalHops
	}
	seed = strings.TrimSpace(seed)
	if utf8.RuneCountInString(seed) < minSeedRunes {
		return nil, ErrSeedTooShort
	}

	// A caller that goes away cancels ctx and the query with it; the deadline is
	// ours. Cancelling makes the graph server stop the work, not just us waiting.
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, traverseTimeout)
	defer cancel()
	tooBroad := func(err error) bool {
		if parent.Err() != nil {
			return false
		}
		// 57014: the server reports its own cancellation by the deadline.
		var pgErr *pgconn.PgError
		return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &pgErr) && pgErr.Code == "57014")
	}

	// The hop count in a variable-length relationship pattern (*1..N) must be
	// a literal in AGE's Cypher, not a bind parameter — maxHops is our own
	// clamped int, never caller-controlled text, so interpolating it here
	// carries no injection risk.
	query := fmt.Sprintf(`
		MATCH (start:Entity)
		WHERE toLower(start.name) CONTAINS toLower($seed)
		MATCH p = (start)-[:RELATED*1..%d]-(other:Entity)
		WHERE other.entity_id <> start.entity_id
		WITH start, other, relationships(p) AS rels
		UNWIND rels AS r
		RETURN DISTINCT other.entity_id, other.name, other.type, r.document_id, start.entity_id
	`, maxHops)

	rows, err := c.cypher(ctx, query,
		"entity_id agtype, name agtype, type agtype, document_id agtype, start_id agtype",
		map[string]any{"seed": seed})
	if err != nil {
		if tooBroad(err) {
			return nil, ErrTraversalTooBroad
		}
		return nil, fmt.Errorf("traverse: %w", err)
	}
	defer rows.Close()

	byEntity := map[string]*Related{}
	var order []string
	rowCount := 0
	for rows.Next() {
		var id, name, typ, docID, startID string
		rowCount++
		if rowCount > maxTraverseRows {
			cancel() // stop the query on the server before the deferred rows.Close waits for it
			return nil, ErrTraversalTooBroad
		}
		if err := rows.Scan(&id, &name, &typ, &docID, &startID); err != nil {
			return nil, fmt.Errorf("scan traversal row: %w", err)
		}
		id, err1 := unquoteAgtypeString(id)
		name, err2 := unquoteAgtypeString(name)
		typ, err3 := unquoteAgtypeString(typ)
		docID, err4 := unquoteAgtypeString(docID)
		startID, err5 := unquoteAgtypeString(startID)
		if err := firstErr(err1, err2, err3, err4, err5); err != nil {
			return nil, fmt.Errorf("decode traversal row: %w", err)
		}

		r, ok := byEntity[id]
		if !ok {
			r = &Related{EntityID: id, Name: name, Type: typ}
			byEntity[id] = r
			order = append(order, id)
		}
		if !contains(r.DocumentIDs, docID) {
			r.DocumentIDs = append(r.DocumentIDs, docID)
		}
		if sd := (Node{EntityID: startID}).DocumentID(); sd != "" && !contains(r.StartDocumentIDs, sd) {
			r.StartDocumentIDs = append(r.StartDocumentIDs, sd)
		}
	}
	if err := rows.Err(); err != nil {
		if tooBroad(err) {
			return nil, ErrTraversalTooBroad
		}
		return nil, fmt.Errorf("traverse: %w", err)
	}

	results := make([]Related, 0, len(order))
	for _, id := range order {
		results = append(results, *byEntity[id])
	}
	return results, nil
}

// Node is one end of an Edge.
type Node struct {
	EntityID string
	Name     string
	Type     string
}

// DocumentID is the TK document this node stands for, or "" for a shared
// entity (a person, a company, a tool).
func (n Node) DocumentID() string {
	id, ok := strings.CutPrefix(n.EntityID, documentNodePrefix)
	if !ok {
		return ""
	}
	return id
}

// Edge is one stored relation together with both of its ends and the document
// that states it.
type Edge struct {
	From       Node
	To         Node
	Type       string
	DocumentID string
}

// DocumentEdges returns every edge that belongs to one document: the edges
// the document itself states, and the edges other documents state about it
// (from or to its own node). Like Traverse, it knows nothing of visibility —
// the caller must drop any edge whose stating document, or whose document
// ends, the requester may not see.
func (c *Client) DocumentEdges(ctx context.Context, docID string) ([]Edge, error) {
	if c == nil {
		return nil, nil
	}
	rows, err := c.cypher(ctx, `
		MATCH (a:Entity)-[r:RELATED]->(b:Entity)
		WHERE r.document_id = $document_id OR a.entity_id = $node_id OR b.entity_id = $node_id
		RETURN a.entity_id, a.name, a.type, r.type, b.entity_id, b.name, b.type, r.document_id
	`, "from_id agtype, from_name agtype, from_type agtype, type agtype, to_id agtype, to_name agtype, to_type agtype, document_id agtype",
		map[string]any{"document_id": docID, "node_id": DocumentNodeID(docID)})
	if err != nil {
		return nil, fmt.Errorf("document edges: %w", err)
	}
	defer rows.Close()

	var edges []Edge
	for rows.Next() {
		raw := make([]string, 8)
		dest := make([]any, len(raw))
		for i := range raw {
			dest[i] = &raw[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("scan document edge: %w", err)
		}
		values := make([]string, len(raw))
		for i, v := range raw {
			s, err := unquoteAgtypeString(v)
			if err != nil {
				return nil, fmt.Errorf("decode document edge: %w", err)
			}
			values[i] = s
		}
		edges = append(edges, Edge{
			From:       Node{EntityID: values[0], Name: values[1], Type: values[2]},
			Type:       values[3],
			To:         Node{EntityID: values[4], Name: values[5], Type: values[6]},
			DocumentID: values[7],
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("document edges: %w", err)
	}
	return edges, nil
}

// DocumentsWithEdges returns the id of every document that states at least one
// relation in the graph, in one query over the whole graph instead of one
// DocumentEdges call per document (the curator). It knows nothing of
// visibility or of the trash: the caller compares the ids with its own list.
// A nil Client (graph disabled) answers nil.
func (c *Client) DocumentsWithEdges(ctx context.Context) ([]string, error) {
	if c == nil {
		return nil, nil
	}
	rows, err := c.cypher(ctx, `
		MATCH ()-[r:RELATED]->()
		RETURN DISTINCT r.document_id
	`, "document_id agtype", nil)
	if err != nil {
		return nil, fmt.Errorf("documents with edges: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan document with edges: %w", err)
		}
		id, err := unquoteAgtypeString(raw)
		if err != nil {
			return nil, fmt.Errorf("decode document with edges: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("documents with edges: %w", err)
	}
	return ids, nil
}

// DocumentReference is one document's reference to another: an edge the source document
// stated that touches a document node other than its own. To is what follows the "doc:"
// prefix, as stored: a UUID when the reference was made the documented way, anything else
// (a title, mostly) when not.
type DocumentReference struct {
	From, To string
}

// DocumentReferences answers every reference between documents in one query (for the
// curator). Like DocumentsWithEdges it knows nothing of visibility or of the trash. A nil Client
// (graph disabled) answers nil.
func (c *Client) DocumentReferences(ctx context.Context) ([]DocumentReference, error) {
	if c == nil {
		return nil, nil
	}
	rows, err := c.cypher(ctx, `
		MATCH (a)-[r:RELATED]->(b)
		WITH r.document_id AS src, a.entity_id AS x, b.entity_id AS y
		UNWIND [x, y] AS e
		WITH src, e
		WHERE e STARTS WITH $prefix AND e <> $prefix + src
		RETURN DISTINCT src, substring(e, size($prefix))
	`, "src agtype, dst agtype", map[string]any{"prefix": documentNodePrefix})
	if err != nil {
		return nil, fmt.Errorf("document references: %w", err)
	}
	defer rows.Close()

	var refs []DocumentReference
	for rows.Next() {
		var rawFrom, rawTo string
		if err := rows.Scan(&rawFrom, &rawTo); err != nil {
			return nil, fmt.Errorf("scan document reference: %w", err)
		}
		from, err := unquoteAgtypeString(rawFrom)
		if err != nil {
			return nil, fmt.Errorf("decode document reference: %w", err)
		}
		to, err := unquoteAgtypeString(rawTo)
		if err != nil {
			return nil, fmt.Errorf("decode document reference: %w", err)
		}
		refs = append(refs, DocumentReference{From: from, To: to})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("document references: %w", err)
	}
	return refs, nil
}

// unquoteAgtypeString decodes one scalar agtype value as returned in AGE's
// text output format (e.g. `"Growdog GmbH"`, quotes included) back into a
// plain Go string. agtype's scalar text representation is valid JSON, so a
// plain json.Unmarshal is enough — vertex/edge values (with a trailing
// `::vertex`/`::edge` type suffix) are never passed through here, only the
// plain string properties this package ever selects.
func unquoteAgtypeString(raw string) (string, error) {
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return "", fmt.Errorf("unquote agtype string %q: %w", raw, err)
	}
	return s, nil
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// ReplaceDocument writes one document's graph in a single transaction on the graph database:
// its own subject node, every entity and every relation, and, when deleteFirst, after removing the
// edges it had before. Either all of it is in the graph afterwards or, when anything fails, the
// graph is exactly as it was. Deleting first and writing afterwards as separate statements lost
// the old edges whenever the writing failed; the entities came from the caller, so they could
// not be rebuilt.
func (c *Client) ReplaceDocument(ctx context.Context, docID, title string, entities []Entity, relations []Relation, deleteFirst bool) error {
	if c == nil {
		return nil
	}
	return pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		if deleteFirst {
			if err := deleteDocument(ctx, tx, docID); err != nil {
				return err
			}
		}
		if err := upsertDocumentNode(ctx, tx, docID, title); err != nil {
			return err
		}
		return storeOn(ctx, tx, docID, entities, relations)
	})
}
