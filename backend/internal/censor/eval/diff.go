package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// Change is what became of one question from run A to run B.
type Change string

// The changes. Not comparable: the question was skipped or missing in one of the runs.
const (
	ChangeBetter        Change = "better"
	ChangeWorse         Change = "worse"
	ChangeSame          Change = "same"
	ChangeNotComparable Change = "not_comparable"
)

// QuestionDiff is one question in both runs.
type QuestionDiff struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Change   Change `json:"change"`
	// RankA and RankB are the places of the first expected document (0: not among the first
	// ten); for a question TK must not answer, FalsePositiveA and FalsePositiveB.
	RankA          int  `json:"rank_a,omitempty"`
	RankB          int  `json:"rank_b,omitempty"`
	ExpectNone     bool `json:"expect_none,omitempty"`
	FalsePositiveA bool `json:"false_positive_a,omitempty"`
	FalsePositiveB bool `json:"false_positive_b,omitempty"`
	// Reason says why a question is not comparable.
	Reason string `json:"reason,omitempty"`
}

// Diff compares two runs question by question.
type Diff struct {
	A, B RunResult `json:"-"`
	// Warnings name what makes the comparison weaker: another gold set, another instance,
	// another configuration.
	Warnings  []string       `json:"warnings"`
	Better    int            `json:"better"`
	Worse     int            `json:"worse"`
	Same      int            `json:"same"`
	Skipped   int            `json:"not_comparable"`
	Questions []QuestionDiff `json:"questions"`
}

// SearchLabel says in a few words how a run's instance ranked, for the printed reports.
func SearchLabel(s *search.Settings) string {
	if s == nil {
		return "ranking not reported"
	}
	if !s.Reranking {
		return fmt.Sprintf("RRF, reranking off, vector cutoff %.2f", s.VectorMaxDistance)
	}
	return fmt.Sprintf("RRF, reranking on (top %d, %d ms), vector cutoff %.2f", s.RerankTopN, s.RerankTimeoutMS, s.VectorMaxDistance)
}

// LoadRun reads a stored run.
func LoadRun(path string) (RunResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return RunResult{}, err
	}
	var r RunResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return RunResult{}, fmt.Errorf("%s: %w", path, err)
	}
	if r.Instance == "" || r.StartedAt.IsZero() {
		return RunResult{}, fmt.Errorf("%s: not a censor run", path)
	}
	return r, nil
}

// Compare compares run b with run a: a question is better in b when its expected document
// stands higher (one not among the first ten counts as the lowest), or when a false positive
// is gone; worse the other way round.
func Compare(a, b RunResult) Diff {
	d := Diff{A: a, B: b, Warnings: []string{}, Questions: []QuestionDiff{}}
	if a.Instance != b.Instance {
		d.Warnings = append(d.Warnings, fmt.Sprintf("different instances: %s and %s", a.Instance, b.Instance))
	}
	if a.GoldSetSHA256 != b.GoldSetSHA256 {
		d.Warnings = append(d.Warnings, "different gold sets: the questions or their expectations changed")
	}
	if a.Config != b.Config {
		d.Warnings = append(d.Warnings, fmt.Sprintf("different run configuration: %+v and %+v", a.Config, b.Config))
	}
	// Not a flaw when it is the point of the comparison (with and without reranking), but the
	// reader must know the ranking changed, not only the code or the corpus.
	if la, lb := SearchLabel(a.Search), SearchLabel(b.Search); la != lb {
		d.Warnings = append(d.Warnings, fmt.Sprintf("different search ranking: %s and %s", la, lb))
	}
	inB := map[string]QuestionResult{}
	for _, q := range b.Questions {
		inB[q.ID] = q
	}
	seen := map[string]bool{}
	for _, qa := range a.Questions {
		seen[qa.ID] = true
		qb, ok := inB[qa.ID]
		qd := QuestionDiff{ID: qa.ID, Category: qa.Category, ExpectNone: qa.ExpectNone}
		switch {
		case !ok:
			qd.Change, qd.Reason = ChangeNotComparable, "only in A"
		case qa.Skipped != "" || qb.Skipped != "":
			qd.Change, qd.Reason = ChangeNotComparable, fmt.Sprintf("skipped: %q in A, %q in B", qa.Skipped, qb.Skipped)
		case qa.ExpectNone != qb.ExpectNone:
			qd.Change, qd.Reason = ChangeNotComparable, "the expectation changed"
		case qa.ExpectNone:
			qd.FalsePositiveA, qd.FalsePositiveB = qa.FalsePositive, qb.FalsePositive
			qd.Change = compareBools(qa.FalsePositive, qb.FalsePositive)
		default:
			qd.RankA, qd.RankB = qa.Rank, qb.Rank
			qd.Change = compareRanks(qa.Rank, qb.Rank)
		}
		d.add(qd)
	}
	for _, qb := range b.Questions {
		if !seen[qb.ID] {
			d.add(QuestionDiff{ID: qb.ID, Category: qb.Category, Change: ChangeNotComparable, Reason: "only in B"})
		}
	}
	return d
}

func (d *Diff) add(q QuestionDiff) {
	switch q.Change {
	case ChangeBetter:
		d.Better++
	case ChangeWorse:
		d.Worse++
	case ChangeSame:
		d.Same++
	default:
		d.Skipped++
	}
	d.Questions = append(d.Questions, q)
}

// compareRanks: a lower place is better, 0 (not found) the lowest of all.
func compareRanks(a, b int) Change {
	place := func(r int) int {
		if r == 0 {
			return rankedKept + 1
		}
		return r
	}
	switch {
	case place(b) < place(a):
		return ChangeBetter
	case place(b) > place(a):
		return ChangeWorse
	}
	return ChangeSame
}

// compareBools for false positives: losing one is better, gaining one worse.
func compareBools(a, b bool) Change {
	switch {
	case a && !b:
		return ChangeBetter
	case !a && b:
		return ChangeWorse
	}
	return ChangeSame
}

// Changed are the questions that got better or worse, worse first.
func (d Diff) Changed() []QuestionDiff {
	var out []QuestionDiff
	for _, c := range []Change{ChangeWorse, ChangeBetter} {
		for _, q := range d.Questions {
			if q.Change == c {
				out = append(out, q)
			}
		}
	}
	return slices.Clip(out)
}
