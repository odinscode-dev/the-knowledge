// Package gold is the censor's gold set: a hand-kept list of real
// questions and the documents that answer them, to measure whether TK's search finds them.
//
// One file per instance, since the expected documents are named by their UUIDs and those
// differ between instances:
//
//	instance: prod
//	questions:
//	  - id: vpd-target-flowering        # stable name of the question, unique in the file
//	    question: Welche VPD-Zielwerte gelten in der Blüte?
//	    category: fact                  # fact, decision, failure or term
//	    expect:                         # any of these documents is a right answer
//	      - 11111111-1111-1111-1111-111111111111
//	    holdout: true                   # kept back, evaluated at releases only
//	    note: aus dem MCP-Suchverlauf
//	  - id: no-coffee-machine
//	    question: Wie entkalke ich die Kaffeemaschine?
//	    category: term
//	    expect_none: true               # TK knows nothing about it, on purpose
//
// The expectation names a document, not a chunk: an update changes the chunks, not the
// document's id. The questions come from real searches and from answers that were missed; a
// generated gold set only measures word overlap.
package gold

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The categories of a question.
const (
	CategoryFact     = "fact"
	CategoryDecision = "decision"
	CategoryFailure  = "failure"
	CategoryTerm     = "term"
)

// Categories lists them in report order.
var Categories = []string{CategoryFact, CategoryDecision, CategoryFailure, CategoryTerm}

// MaxQuestionRunes is TK's own limit for a search query (search.MaxQueryRunes).
const MaxQuestionRunes = 1000

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
	uuidPattern     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	instancePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// Set is one gold set file.
type Set struct {
	Instance  string     `yaml:"instance"`
	Questions []Question `yaml:"questions"`
}

// Question is one question with what answers it.
type Question struct {
	ID       string `yaml:"id"`
	Question string `yaml:"question"`
	Category string `yaml:"category"`
	// Expect are the documents that answer it, any one of them counts; ExpectNone says that
	// nothing in TK should, on purpose. Exactly one of the two is given.
	Expect     []string `yaml:"expect"`
	ExpectNone bool     `yaml:"expect_none"`
	// Holdout questions are kept back from everyday tuning and evaluated at releases only, so
	// the search is not fitted to the gold set; about every fifth question.
	Holdout bool   `yaml:"holdout"`
	Note    string `yaml:"note"`
}

// Load reads and validates a gold set file.
func Load(path string) (Set, error) {
	f, err := os.Open(path)
	if err != nil {
		return Set{}, err
	}
	defer f.Close()
	set, err := Parse(f)
	if err != nil {
		return Set{}, fmt.Errorf("%s: %w", path, err)
	}
	return set, nil
}

// Parse reads a gold set strictly, an unknown key is an error like a missing one, and
// validates it.
func Parse(r io.Reader) (Set, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return Set{}, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var set Set
	if err := dec.Decode(&set); err != nil {
		if errors.Is(err, io.EOF) {
			return Set{}, errors.New("the file is empty")
		}
		return Set{}, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Set{}, errors.New("one document per file")
	}
	if problems := set.Validate(); len(problems) > 0 {
		return Set{}, &InvalidError{Problems: problems}
	}
	return set, nil
}

// InvalidError lists everything wrong with a gold set at once, so one edit fixes all of it.
type InvalidError struct {
	Problems []string
}

func (e *InvalidError) Error() string {
	return fmt.Sprintf("%d problems:\n  %s", len(e.Problems), strings.Join(e.Problems, "\n  "))
}

// Validate returns what is wrong with the set, nothing when it is usable.
func (s Set) Validate() []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if !instancePattern.MatchString(s.Instance) {
		add("instance %q: lowercase letters, digits and dashes, starting with a letter", s.Instance)
	}
	if len(s.Questions) == 0 {
		add("no questions")
	}
	seen := map[string]int{}
	for i, q := range s.Questions {
		where := fmt.Sprintf("question %d", i+1)
		if q.ID != "" {
			where = fmt.Sprintf("question %d (%s)", i+1, q.ID)
		}
		if !idPattern.MatchString(q.ID) {
			add("%s: id must be lowercase letters, digits and dashes, at most 80", where)
		} else if first, dup := seen[q.ID]; dup {
			add("%s: id already used by question %d", where, first)
		} else {
			seen[q.ID] = i + 1
		}
		text := strings.TrimSpace(q.Question)
		switch {
		case text == "":
			add("%s: no question", where)
		case len([]rune(text)) > MaxQuestionRunes:
			add("%s: question longer than %d characters, TK refuses it", where, MaxQuestionRunes)
		}
		if !slices.Contains(Categories, q.Category) {
			add("%s: category %q, want one of %s", where, q.Category, strings.Join(Categories, ", "))
		}
		switch {
		case q.ExpectNone && len(q.Expect) > 0:
			add("%s: expect and expect_none together", where)
		case !q.ExpectNone && len(q.Expect) == 0:
			add("%s: neither expect nor expect_none", where)
		}
		docs := map[string]bool{}
		for _, id := range q.Expect {
			switch {
			case !uuidPattern.MatchString(id):
				add("%s: expected document %q is no document id (lowercase UUID)", where, id)
			case docs[id]:
				add("%s: expected document %s twice", where, id)
			}
			docs[id] = true
		}
	}
	return problems
}

// Documents are the distinct documents the set expects, in the order they first appear.
func (s Set) Documents() []string {
	var out []string
	seen := map[string]bool{}
	for _, q := range s.Questions {
		for _, id := range q.Expect {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}
