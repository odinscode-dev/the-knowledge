package gold

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const (
	docA = "11111111-1111-1111-1111-111111111111"
	docB = "22222222-2222-2222-2222-222222222222"
)

const valid = `
instance: prod
questions:
  - id: vpd-target-flowering
    question: Welche VPD-Zielwerte gelten in der Blüte?
    category: fact
    expect:
      - ` + docA + `
      - ` + docB + `
    holdout: true
    note: aus dem MCP-Suchverlauf
  - id: no-coffee-machine
    question: Wie entkalke ich die Kaffeemaschine?
    category: term
    expect_none: true
  - id: why-soft-cutoff
    question: Warum gibt es keinen harten Cutoff mehr?
    category: decision
    expect: [` + docA + `]
`

func TestParse_ReadsAValidSet(t *testing.T) {
	set, err := Parse(strings.NewReader(valid))
	if err != nil {
		t.Fatal(err)
	}
	if set.Instance != "prod" || len(set.Questions) != 3 {
		t.Fatalf("set = %+v", set)
	}
	q := set.Questions[0]
	if q.ID != "vpd-target-flowering" || q.Category != CategoryFact || !q.Holdout || len(q.Expect) != 2 {
		t.Errorf("first question = %+v", q)
	}
	if !set.Questions[1].ExpectNone {
		t.Error("expect_none was not read")
	}
	if got := set.Documents(); !slices.Equal(got, []string{docA, docB}) {
		t.Errorf("Documents = %v, want each once in order", got)
	}
}

func TestParse_NamesEveryProblem(t *testing.T) {
	cases := map[string]struct {
		yaml string
		want []string
	}{
		"an unknown key": {
			"instance: prod\nquestions:\n  - id: a\n    question: q\n    category: fact\n    expect_none: true\n    expected: []\n",
			[]string{"field expected not found"},
		},
		"an empty file": {"", []string{"empty"}},
		"no questions":  {"instance: prod\nquestions: []\n", []string{"no questions"}},
		"a bad instance and duplicate ids": {
			"instance: Prod\nquestions:\n  - {id: a, question: q, category: fact, expect_none: true}\n  - {id: a, question: q, category: fact, expect_none: true}\n",
			[]string{`instance "Prod"`, "question 2 (a): id already used by question 1"},
		},
		"each field of a question": {
			"instance: prod\nquestions:\n  - {id: A_1, question: '  ', category: fakt}\n",
			[]string{"id must be", "no question", `category "fakt"`, "neither expect nor expect_none"},
		},
		"both expectations": {
			"instance: prod\nquestions:\n  - {id: a, question: q, category: term, expect_none: true, expect: [" + docA + "]}\n",
			[]string{"expect and expect_none together"},
		},
		"documents that are no ids": {
			"instance: prod\nquestions:\n  - {id: a, question: q, category: failure, expect: [VPD, " + strings.ToUpper(docA) + ", " + docB + ", " + docB + "]}\n",
			[]string{`"VPD" is no document id`, "is no document id (lowercase UUID)", "expected document " + docB + " twice"},
		},
		"a question TK refuses": {
			"instance: prod\nquestions:\n  - {id: a, question: " + strings.Repeat("x", 1001) + ", category: fact, expect_none: true}\n",
			[]string{"longer than 1000"},
		},
		"two documents in one file": {
			"instance: prod\nquestions:\n  - {id: a, question: q, category: fact, expect_none: true}\n---\ninstance: book\n",
			[]string{"one document per file"},
		},
	}
	for name, c := range cases {
		_, err := Parse(strings.NewReader(c.yaml))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v\n  does not name %q", name, err, want)
			}
		}
	}

	_, err := Parse(strings.NewReader("instance: prod\nquestions:\n  - {id: A, question: '', category: x}\n"))
	var invalid *InvalidError
	if !errors.As(err, &invalid) || len(invalid.Problems) != 4 {
		t.Errorf("want all four problems of the question at once, got %v", err)
	}
}
