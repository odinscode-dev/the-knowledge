package graph

import "testing"

const testDocID = "11111111-1111-1111-1111-111111111111"

func findEntity(entities []Entity, id string) (Entity, bool) {
	for _, e := range entities {
		if e.ID == id {
			return e, true
		}
	}
	return Entity{}, false
}

func TestResolveExtraction_SharedEntityIsNameDerived(t *testing.T) {
	entities, _ := ResolveExtraction(testDocID,
		[]RawEntity{{ID: "e1", Name: "nginx", Type: "system"}},
		nil,
	)
	if len(entities) != 1 {
		t.Fatalf("want 1 entity, got %d", len(entities))
	}
	if entities[0].ID != "system:nginx" {
		t.Errorf("shared entity id = %q, want name-derived %q", entities[0].ID, "system:nginx")
	}
	if entities[0].IsDocumentRef {
		t.Error("shared entity must not be a document ref")
	}
}

func TestResolveExtraction_DocumentRefIsUUIDBound(t *testing.T) {
	target := "22222222-2222-2222-2222-222222222222"
	entities, _ := ResolveExtraction(testDocID,
		[]RawEntity{{ID: "d1", Name: target, Type: "document"}},
		nil,
	)
	if len(entities) != 1 {
		t.Fatalf("want 1 entity, got %d", len(entities))
	}
	e := entities[0]
	if e.ID != DocumentNodeID(target) {
		t.Errorf("document ref id = %q, want %q", e.ID, DocumentNodeID(target))
	}
	if !e.IsDocumentRef {
		t.Error("document ref must have IsDocumentRef set (so its title is not overwritten)")
	}
	if e.Type != documentNodeType {
		t.Errorf("document ref type = %q, want %q", e.Type, documentNodeType)
	}
}

func TestResolveExtraction_SelfResolvesButIsNotEmitted(t *testing.T) {
	// "self" may anchor relations but must never appear as its own entity —
	// UpsertDocumentNode writes the subject node authoritatively.
	entities, relations := ResolveExtraction(testDocID,
		[]RawEntity{
			{ID: "self", Name: "should be ignored", Type: "decision"},
			{ID: "e1", Name: "OKLCH", Type: "concept"},
		},
		[]RawRelation{{From: "self", To: "e1", Type: "uses"}},
	)
	if _, ok := findEntity(entities, DocumentNodeID(testDocID)); ok {
		t.Error("self must not be emitted as an entity")
	}
	if len(relations) != 1 {
		t.Fatalf("want 1 relation, got %d", len(relations))
	}
	if relations[0].FromID != DocumentNodeID(testDocID) {
		t.Errorf("relation from = %q, want self-node %q", relations[0].FromID, DocumentNodeID(testDocID))
	}
	if relations[0].ToID != "concept:oklch" {
		t.Errorf("relation to = %q, want %q", relations[0].ToID, "concept:oklch")
	}
}

func TestResolveExtraction_DropsDanglingAndSelfLoops(t *testing.T) {
	_, relations := ResolveExtraction(testDocID,
		[]RawEntity{{ID: "e1", Name: "nginx", Type: "system"}},
		[]RawRelation{
			{From: "e1", To: "missing", Type: "depends_on"}, // dangling target
			{From: "self", To: "self", Type: "loops"},       // self-loop
			{From: "e1", To: "e1", Type: "loops"},           // self-loop
		},
	)
	if len(relations) != 0 {
		t.Fatalf("want 0 relations (all invalid), got %d: %+v", len(relations), relations)
	}
}

func TestResolveExtraction_DocTypeCannotTakeOverADocumentNode(t *testing.T) {
	other := "11111111-2222-3333-4444-555555555555"
	entities, _ := ResolveExtraction("own", []RawEntity{{ID: "e1", Name: other, Type: "doc"}}, nil)
	if len(entities) != 1 {
		t.Fatalf("entities = %+v, want one", entities)
	}
	if entities[0].ID == DocumentNodeID(other) {
		t.Fatalf("entity of type doc got the document node id %q", entities[0].ID)
	}
}
