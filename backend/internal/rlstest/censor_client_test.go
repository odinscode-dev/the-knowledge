package rlstest

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
)

// TestCensorClient: the censor's client decodes the real answers strictly — every field
// the server sends is known to it and every field it needs is there — with a token limited to
// read, through the same handlers production runs.
func TestCensorClient(t *testing.T) {
	requireDB(t)
	handler, _, _ := apiHandler(t)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	reader := newUser(t, "user1")
	token, err := insertToken(t, reader, []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	public := reservedDeptID(t, "public")
	doc := newDocument(t, "censor: Wurzelfäule", reader, true, public)
	seedChunkText(t, doc, 0, "Wurzelfäule entsteht bei Staunässe")
	seedChunkText(t, doc, 1, "Abhilfe: weniger gießen, Drainage")

	c, err := tk.New(tk.Config{Instance: "test", BaseURL: srv.URL, Token: token, ReadInterval: 1, SearchInterval: 1})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	me, err := c.Me(ctx)
	if err != nil || me.UserID != reader || me.Role != "user1" {
		t.Fatalf("Me = %+v, %v", me, err)
	}
	docs, err := c.Documents(ctx)
	if err != nil {
		t.Fatalf("Documents: %v", err)
	}
	found := false
	for _, d := range docs {
		found = found || d.DocumentID == doc
	}
	if !found {
		t.Errorf("the reader's document is not in the list of %d", len(docs))
	}
	detail, err := c.Document(ctx, doc)
	if err != nil || detail.DocumentID != doc || detail.Title != "censor: Wurzelfäule" {
		t.Fatalf("Document = %+v, %v", detail.Document, err)
	}
	if _, err := c.Document(ctx, "00000000-0000-0000-0000-000000000000"); !tk.IsNotFound(err) {
		t.Errorf("an unknown document: %v, want 404", err)
	}
	answer, _, err := c.Search(ctx, "Wurzelfäule Staunässe", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if answer.Count == 0 || answer.Count != len(answer.Results) {
		t.Errorf("search answer = %+v", answer)
	}
}
