package eval

import (
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

func runOf(sha string, cfg RunConfig, qs ...QuestionResult) RunResult {
	return RunResult{Instance: "prod", StartedAt: time.Now(), GoldSetSHA256: sha, Config: cfg, Questions: qs}
}

func TestCompare(t *testing.T) {
	cfg := DefaultRunConfig()
	a := runOf("s1", cfg,
		QuestionResult{ID: "up", Rank: 4},
		QuestionResult{ID: "found", Rank: 0},
		QuestionResult{ID: "down", Rank: 1},
		QuestionResult{ID: "lost", Rank: 9},
		QuestionResult{ID: "same", Rank: 2},
		QuestionResult{ID: "fp-gone", ExpectNone: true, FalsePositive: true},
		QuestionResult{ID: "fp-new", ExpectNone: true},
		QuestionResult{ID: "skipped", Skipped: "orphaned"},
		QuestionResult{ID: "only-a", Rank: 1},
	)
	b := runOf("s2", cfg,
		QuestionResult{ID: "up", Rank: 1},
		QuestionResult{ID: "found", Rank: 10},
		QuestionResult{ID: "down", Rank: 2},
		QuestionResult{ID: "lost", Rank: 0},
		QuestionResult{ID: "same", Rank: 2},
		QuestionResult{ID: "fp-gone", ExpectNone: true},
		QuestionResult{ID: "fp-new", ExpectNone: true, FalsePositive: true},
		QuestionResult{ID: "skipped", Rank: 1},
		QuestionResult{ID: "only-b", Rank: 1},
	)
	d := Compare(a, b)
	got := map[string]Change{}
	for _, q := range d.Questions {
		got[q.ID] = q.Change
	}
	want := map[string]Change{
		"up": ChangeBetter, "found": ChangeBetter, "down": ChangeWorse, "lost": ChangeWorse, "same": ChangeSame,
		"fp-gone": ChangeBetter, "fp-new": ChangeWorse, "skipped": ChangeNotComparable,
		"only-a": ChangeNotComparable, "only-b": ChangeNotComparable,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %s, want %s", id, got[id], w)
		}
	}
	if d.Better != 3 || d.Worse != 3 || d.Same != 1 || d.Skipped != 3 {
		t.Errorf("counts = %d better, %d worse, %d same, %d not comparable", d.Better, d.Worse, d.Same, d.Skipped)
	}
	if len(d.Warnings) != 1 {
		t.Errorf("warnings = %v, want the changed gold set named", d.Warnings)
	}
	if changed := d.Changed(); len(changed) != 6 || changed[0].Change != ChangeWorse {
		t.Errorf("changed = %+v, want six, worse first", changed)
	}

	other := cfg
	other.Holdout = true
	b2 := runOf("s1", other)
	b2.Instance = "book"
	if w := Compare(a, b2).Warnings; len(w) != 2 {
		t.Errorf("warnings = %v, want instance and configuration", w)
	}

	// With and without reranking: comparable, but named.
	off := &search.Settings{VectorMaxDistance: 0.55}
	on := &search.Settings{VectorMaxDistance: 0.55, Reranking: true, RerankTopN: 40, RerankTimeoutMS: 1500}
	a3, b3 := runOf("s1", cfg), runOf("s1", cfg)
	a3.Search, b3.Search = off, on
	if w := Compare(a3, b3).Warnings; len(w) != 1 || !strings.Contains(w[0], "reranking off") || !strings.Contains(w[0], "reranking on (top 40") {
		t.Errorf("warnings = %v, want the ranking change named", w)
	}
	b3.Search = &search.Settings{VectorMaxDistance: 0.55}
	if w := Compare(a3, b3).Warnings; len(w) != 0 {
		t.Errorf("warnings = %v, want none for the same ranking", w)
	}
}
