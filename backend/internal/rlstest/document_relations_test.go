package rlstest

import (
	"errors"
	"log/slog"
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// relate stores one edge stated by docID between two existing nodes.
func relate(t *testing.T, g *graph.Client, docID, fromID, relType, toID string) {
	t.Helper()
	if err := g.UpsertRelation(ctx(), docID, graph.Relation{FromID: fromID, ToID: toID, Type: relType}); err != nil {
		t.Fatalf("relate %s %s %s: %v", fromID, relType, toID, err)
	}
}

func documentNode(t *testing.T, g *graph.Client, docID, name string) string {
	t.Helper()
	if err := g.UpsertDocumentNode(ctx(), docID, name); err != nil {
		t.Fatalf("document node: %v", err)
	}
	return graph.DocumentNodeID(docID)
}

// TestDocumentRelations: a document's page lists the relations it states and
// those other documents state about it, but never one that involves a document
// the reader may not see — neither as the stating document nor at either end —
// and a document end shows the document's current title, not the name stored
// in the graph.
func TestDocumentRelations(t *testing.T) {
	g := requireGraph(t)
	reader := newUser(t, "user1")
	outsider := newUser(t, "user1")
	visible := newDepartment(t, "relations-visible", "approved", "")
	hidden := newDepartment(t, "relations-hidden", "approved", "")
	readers := newGroup(t, "relations-readers")
	others := newGroup(t, "relations-others")
	addMember(t, reader, readers)
	addMember(t, outsider, others)
	attachGroup(t, visible, readers)
	attachGroup(t, hidden, others)

	a := newDocument(t, "Anlage", reader, true, visible)
	b := newDocument(t, "Betriebsanweisung", reader, true, visible)
	h := newDocument(t, "Geheim", outsider, true, hidden)

	nodeA := documentNode(t, g, a, "Anlage")
	nodeB := documentNode(t, g, b, "Betriebsanweisung (alter Titel)")
	nodeH := documentNode(t, g, h, "Geheim")
	person := "person:erika-" + randSuffix()
	if err := g.UpsertEntity(ctx(), graph.Entity{ID: person, Name: "Erika", Type: "person"}); err != nil {
		t.Fatalf("entity: %v", err)
	}
	relate(t, g, a, nodeA, "authored_by", person)
	relate(t, g, a, nodeA, "references", nodeB)
	relate(t, g, a, nodeA, "references", nodeH) // hidden end
	relate(t, g, b, nodeB, "supersedes", nodeA)
	relate(t, g, h, nodeH, "cites", nodeA) // hidden stating document

	got, err := doclist.Relations(ctx(), testDB, g, claims(reader), a)
	if err != nil {
		t.Fatalf("relations: %v", err)
	}
	want := []doclist.Relation{
		{
			From: doclist.RelationEnd{Name: "Anlage", Type: "document", DocumentID: a}, Type: "authored_by",
			To: doclist.RelationEnd{Name: "Erika", Type: "person"}, DocumentID: a, DocumentTitle: "Anlage",
		},
		{
			From: doclist.RelationEnd{Name: "Anlage", Type: "document", DocumentID: a}, Type: "references",
			To: doclist.RelationEnd{Name: "Betriebsanweisung", Type: "document", DocumentID: b}, DocumentID: a, DocumentTitle: "Anlage",
		},
		{
			From: doclist.RelationEnd{Name: "Betriebsanweisung", Type: "document", DocumentID: b}, Type: "supersedes",
			To: doclist.RelationEnd{Name: "Anlage", Type: "document", DocumentID: a}, DocumentID: b, DocumentTitle: "Betriebsanweisung",
		},
	}
	if !slices.Equal(got, want) {
		t.Errorf("relations =\n%+v\nwant\n%+v", got, want)
	}

	if _, err := doclist.Relations(ctx(), testDB, g, claims(reader), h); !errors.Is(err, doclist.ErrNotFound) {
		t.Errorf("hidden document: err = %v, want ErrNotFound", err)
	}
	if got, err := doclist.Relations(ctx(), testDB, nil, claims(reader), a); err != nil || len(got) != 0 {
		t.Errorf("without a graph database: %v, %v; want an empty list", got, err)
	}
}

// TestUpdateWithoutExtractionKeepsRelations: an update that brings no
// entities/relations of its own — a person correcting the text in the web
// interface — keeps the document's relations and its recorded graph status,
// and only renames the document's own node.
func TestUpdateWithoutExtractionKeepsRelations(t *testing.T) {
	g := requireGraph(t)
	owner := newUser(t, "user1")
	doc := newDocument(t, "Prüfplan", owner, true, reservedDeptID(t, "public"))
	node := documentNode(t, g, doc, "Prüfplan")
	person := "person:max-" + randSuffix()
	if err := g.UpsertEntity(ctx(), graph.Entity{ID: person, Name: "Max", Type: "person"}); err != nil {
		t.Fatalf("entity: %v", err)
	}
	relate(t, g, doc, node, "approved_by", person)
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set graph_status = 'ok' where id = $1::uuid`, doc); err != nil {
		t.Fatalf("set graph status: %v", err)
	}

	svc := ingest.New(testDB, fakeEmbedder(t), nil, nil, g, slog.Default(), 1000, 100, 800)
	res, err := svc.Update(ctx(), claims(owner), doc, ingest.Meta{Title: "Prüfplan 2027"}, "Neuer Text.", []string{"Neuer Text."})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if res.GraphStatus != "queued" {
		t.Errorf("graph status of the update = %q, want queued", res.GraphStatus)
	}
	// The graph is written by the index queue.
	if ran, err := svc.IndexDocument(ctx(), doc); err != nil || !ran {
		t.Fatalf("index job: ran=%v, err=%v", ran, err)
	}

	edges, err := g.DocumentEdges(ctx(), doc)
	if err != nil {
		t.Fatalf("edges: %v", err)
	}
	if len(edges) != 1 || edges[0].Type != "approved_by" || edges[0].From.Name != "Prüfplan 2027" {
		t.Errorf("edges = %+v, want the approved_by edge from the renamed node", edges)
	}
	var status string
	if err := adminDB.Pool().QueryRow(ctx(), `select graph_status from public.documents where id = $1::uuid`, doc).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "ok" {
		t.Errorf("recorded graph status = %q, want ok", status)
	}
}
