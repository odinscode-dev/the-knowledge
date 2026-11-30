package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

func strPtr(s string) *string { return &s }

func TestDraftMark(t *testing.T) {
	for name, tc := range map[string]struct {
		d    DocumentSummary
		want string
	}{
		"approved":         {DocumentSummary{Approved: true}, ""},
		"waiting":          {DocumentSummary{}, ", pending"},
		"rejected":         {DocumentSummary{Rejected: true}, ", rejected"},
		"approved+flagged": {DocumentSummary{Approved: true, Rejected: true}, ""},
	} {
		if got := draftMark(tc.d); got != tc.want {
			t.Errorf("%s: draftMark = %q, want %q", name, got, tc.want)
		}
	}
}

func TestRejectionNote(t *testing.T) {
	if got := rejectionNote(DocumentSummary{}); got != "" {
		t.Errorf("a document that is not rejected has no note, got %q", got)
	}
	at := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	got := rejectionNote(DocumentSummary{
		Rejected: true, RejectedAt: &at, RejectedByName: strPtr("Alex"), RejectedReason: strPtr("Quelle fehlt"),
	})
	for _, want := range []string{"rejected on 2026-09-30T12:00:00Z", "by Alex", `reason: "Quelle fehlt"`, "update_knowledge", "waiting for approval"} {
		if !strings.Contains(got, want) {
			t.Errorf("note %q lacks %q", got, want)
		}
	}
}

// A search hit says whether its document is a draft or was rejected, and why; the
// reason is given once per document, not once per passage.
func TestFormatResults_MarksDraftsAndRejections(t *testing.T) {
	results := []search.Result{
		{DocumentID: "a", Title: "Freigegeben", Content: "x", Approved: true},
		{DocumentID: "b", Title: "Entwurf", Content: "y"},
		{DocumentID: "c", Title: "Abgelehnt", Content: "z1", Rejected: true, RejectedReason: strPtr("Quelle fehlt")},
		{DocumentID: "c", Title: "Abgelehnt", Content: "z2", Rejected: true, RejectedReason: strPtr("Quelle fehlt")},
	}
	out := formatResults(results, false)
	if strings.Contains(strings.SplitN(out, "2. Entwurf", 2)[0], "pending") {
		t.Error("an approved document must not be marked")
	}
	for _, want := range []string{"(document_id=b, chunk=0, score=0.0000, pending)", "score=0.0000, rejected)", `reason: "Quelle fehlt"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, `reason: "Quelle fehlt"`); n != 1 {
		t.Errorf("the reason is given %d times, want once per document", n)
	}
}
