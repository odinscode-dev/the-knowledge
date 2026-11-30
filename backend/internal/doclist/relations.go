package doclist

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
)

// RelationEnd is one end of a Relation. DocumentID is set when the end is a
// TK document, whose Name is then its current title.
type RelationEnd struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	DocumentID string `json:"document_id,omitempty"`
}

// Relation is one relation shown on a document's page: stated by the document
// itself (DocumentID is the document) or by another document about it.
type Relation struct {
	From          RelationEnd `json:"from"`
	Type          string      `json:"type"`
	To            RelationEnd `json:"to"`
	DocumentID    string      `json:"document_id"`
	DocumentTitle string      `json:"document_title"`
}

// Relations returns the relations of one document under the caller's
// row-level security: the edges it states and the edges other
// documents state about it. The graph knows nothing of visibility, so an edge
// is only shown when the caller may see every document it involves — the one
// stating it and any document at either end — and no title of a hidden
// document leaks through a relation. Document ends carry their current title,
// not the name stored in the graph. ErrNotFound when the document itself is
// not visible; an empty list without a graph database.
func Relations(ctx context.Context, database *db.DB, graphClient *graph.Client, claimsJSON, docID string) ([]Relation, error) {
	edges, err := graphClient.DocumentEdges(ctx, docID)
	if err != nil {
		return nil, err
	}

	ids := map[string]bool{docID: true}
	for _, e := range edges {
		ids[e.DocumentID] = true
		for _, end := range []graph.Node{e.From, e.To} {
			if id := end.DocumentID(); id != "" {
				ids[id] = true
			}
		}
	}
	// An id stored in the graph is not guaranteed to be a well-formed uuid; a
	// malformed one is simply not visible. The rest are compared as uuids, so
	// the primary key finds them (a text comparison read every document).
	wanted := make([]string, 0, len(ids))
	for id := range ids {
		if uuidRE.MatchString(id) {
			wanted = append(wanted, id)
		}
	}

	titles := map[string]string{}
	err = database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id::text, title from public.documents where id = any($1::uuid[])`, wanted)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, title string
			if err := rows.Scan(&id, &title); err != nil {
				return err
			}
			titles[id] = title
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("check document visibility: %w", err)
	}
	if _, ok := titles[docID]; !ok {
		return nil, ErrNotFound
	}

	end := func(n graph.Node) (RelationEnd, bool) {
		id := n.DocumentID()
		if id == "" {
			return RelationEnd{Name: n.Name, Type: n.Type}, true
		}
		title, ok := titles[id]
		return RelationEnd{Name: title, Type: n.Type, DocumentID: id}, ok
	}
	out := []Relation{}
	for _, e := range edges {
		title, ok := titles[e.DocumentID]
		if !ok {
			continue
		}
		from, fromOK := end(e.From)
		to, toOK := end(e.To)
		if !fromOK || !toOK {
			continue
		}
		out = append(out, Relation{From: from, Type: e.Type, To: to, DocumentID: e.DocumentID, DocumentTitle: title})
	}

	// The document's own statements first, then what others say about it;
	// each read from left to right.
	slices.SortStableFunc(out, func(a, b Relation) int {
		return cmp.Or(
			cmp.Compare(otherRank(a, docID), otherRank(b, docID)),
			strings.Compare(a.DocumentTitle, b.DocumentTitle),
			strings.Compare(a.From.Name, b.From.Name),
			strings.Compare(a.Type, b.Type),
			strings.Compare(a.To.Name, b.To.Name),
		)
	})
	return out, nil
}

// otherRank sorts a document's own relations before those of other documents.
func otherRank(r Relation, docID string) int {
	if r.DocumentID == docID {
		return 0
	}
	return 1
}
