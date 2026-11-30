package graph

import (
	"context"
	"testing"
)

// ReplaceDocument is one transaction: when writing the new graph fails, the edges the
// document had before are still there (deleting first and writing afterwards lost them).
func TestReplaceDocument_FailureKeepsThePreviousEdges(t *testing.T) {
	ownerURL := startAGE(t)
	ctx := context.Background()
	c, err := Open(ctx, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	const doc = "d0000000-0000-4000-8000-000000000001"
	self := DocumentNodeID(doc)
	oldEntities := []Entity{{ID: "person:anna", Name: "Anna", Type: "person"}}
	oldRelations := []Relation{{FromID: self, ToID: "person:anna", Type: "wrote"}}
	if err := c.ReplaceDocument(ctx, doc, "Alt", oldEntities, oldRelations, true); err != nil {
		t.Fatalf("first write: %v", err)
	}
	edges := func() int {
		t.Helper()
		got, err := c.DocumentEdges(ctx, doc)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	if edges() != 1 {
		t.Fatalf("after the first write: %d edges, want 1", edges())
	}

	// A relation type with a NUL cannot be stored: the write fails after the old edges were
	// deleted inside the transaction.
	bad := []Relation{
		{FromID: self, ToID: "person:anna", Type: "fine"},
		{FromID: self, ToID: "person:anna", Type: "bad\x00type"},
	}
	if err := c.ReplaceDocument(ctx, doc, "Neu", oldEntities, bad, true); err == nil {
		t.Fatal("the bad write went through")
	}
	if got := edges(); got != 1 {
		t.Fatalf("after the failed replace: %d edges, want the previous 1", got)
	}

	good := []Relation{{FromID: self, ToID: "person:anna", Type: "reviewed"}, {FromID: self, ToID: "person:anna", Type: "approved"}}
	if err := c.ReplaceDocument(ctx, doc, "Neu", oldEntities, good, true); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got := edges(); got != 2 {
		t.Fatalf("after the replace: %d edges, want 2 (the old one is gone)", got)
	}
}
