package searchstats

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

func TestNormalizeTerm(t *testing.T) {
	cases := map[string]string{
		"Soil Mix":           "soil mix",
		"  soil   \t MIX \n": "soil mix",
		"VPD Zielwerte":      "vpd zielwerte",
		"":                   "",
		"   \n\t ":           "",
		"Größe der Blätter":  "größe der blätter",
	}
	for in, want := range cases {
		if got := NormalizeTerm(in); got != want {
			t.Errorf("NormalizeTerm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeTerm_CutsLongQueriesOnARuneBoundary(t *testing.T) {
	got := NormalizeTerm(strings.Repeat("ä", 500))
	if utf8.RuneCountInString(got) != MaxTermLength || !utf8.ValidString(got) {
		t.Errorf("got %d runes (valid=%v), want %d", utf8.RuneCountInString(got), utf8.ValidString(got), MaxTermLength)
	}
	if got := NormalizeTerm(strings.Repeat("word ", 100)); strings.HasSuffix(got, " ") || utf8.RuneCountInString(got) > MaxTermLength {
		t.Errorf("a cut term must not end in a space or exceed the limit: %q", got)
	}
}

func TestQualityOf(t *testing.T) {
	near, far := 0.31, 0.52
	q, ok := QualityOf([]search.Result{
		{DocumentID: "a", VectorDistance: &far},
		{DocumentID: "b", VectorDistance: &near, FullText: true},
		{DocumentID: "a"},
	})
	if !ok || q.Hits != 2 || q.BestDistance == nil || *q.BestDistance != near || !q.FullText || q.TopDocumentID != "a" {
		t.Errorf("got %+v (ok %v), want 2 hits, best 0.31, full text, top a", q, ok)
	}

	q, ok = QualityOf(nil)
	if !ok || q.Hits != 0 || q.BestDistance != nil || q.FullText || q.TopDocumentID != "" {
		t.Errorf("no results: got %+v (ok %v), want an empty search", q, ok)
	}

	if _, ok := QualityOf([]search.Result{{DocumentID: "a", MatchedByID: true}}); ok {
		t.Error("an id lookup counted as a search")
	}
}
