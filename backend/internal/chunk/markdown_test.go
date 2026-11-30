package chunk

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/odinscode-dev/the-knowledge/onboarding"
)

func TestMarkdownKeepsHeadingsAndReconstructs(t *testing.T) {
	text := "# Title\n\nIntro line.\n\n## One\n\n- a\n- b\n\n## Two\n\nText of two.\n"
	got := Markdown(text, 800)
	want := []string{"# Title\n\nIntro line.\n\n", "## One\n\n- a\n- b\n\n", "## Two\n\nText of two."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestMarkdownCutsLongUnits(t *testing.T) {
	long := "## Long\n\n" + strings.Repeat("This sentence fills the paragraph. ", 60)
	got := Markdown(long, 300)
	if err := ValidateChunks(long, got, 300); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got[0], "## Long\n\nThis") {
		t.Errorf("the heading must stay with its text: %q", got[0])
	}
}

func TestMarkdownCodeFenceIsNotCutAtItsLines(t *testing.T) {
	text := "## Code\n\n```\n- not a list\n# not a heading\n```\n"
	if got := Markdown(text, 800); len(got) != 1 {
		t.Fatalf("a fence must stay whole: %q", got)
	}
}

// The documents the server writes itself are cut by Markdown: every passage within the
// limit, headings never alone, and the text exactly reconstructed.
func TestMarkdownOnTheShippedDocuments(t *testing.T) {
	docs := map[string]string{"agent guide": onboarding.AgentGuideMD}
	for _, l := range onboarding.Languages {
		_, md := onboarding.UserGuide(l)
		docs["user guide "+l] = md
	}
	for name, text := range docs {
		got := Markdown(text, 800)
		if err := ValidateChunks(text, got, 800); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for i, c := range got {
			body := strings.TrimSpace(c)
			if headingPattern.MatchString(body) && !strings.Contains(body, "\n") {
				t.Errorf("%s: passage %d is only a heading: %q", name, i, body)
			}
			if utf8.RuneCountInString(c) > 800 {
				t.Errorf("%s: passage %d too long", name, i)
			}
		}
	}
}
