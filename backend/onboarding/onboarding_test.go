package onboarding

import (
	"regexp"
	"strings"
	"testing"
)

func headings(markdown, prefix string) []string {
	var out []string
	for _, line := range strings.Split(markdown, "\n") {
		if strings.HasPrefix(line, prefix) && !strings.HasPrefix(line, prefix+"#") {
			out = append(out, line)
		}
	}
	return out
}

func TestUserGuide_everyLanguageHasOneWithATitle(t *testing.T) {
	seen := map[string]string{}
	for _, l := range Languages {
		title, md := UserGuide(l)
		if title == "" || strings.HasPrefix(title, "#") {
			t.Errorf("%s: no usable title (%q)", l, title)
		}
		if len(headings(md, "# ")) != 1 {
			t.Errorf("%s: want exactly one H1, got %v", l, headings(md, "# "))
		}
		if other, dup := seen[title]; dup {
			t.Errorf("%s and %s share the title %q, the duplicate check could not tell them apart", l, other, title)
		}
		seen[title] = l
	}
}

// The three guides are one text in three languages: same sections, in the same
// order, so a reader in any language gets all of it. A section added to one
// language and not the others fails here.
func TestUserGuide_languagesHaveTheSameStructure(t *testing.T) {
	_, en := UserGuide("en")
	want := len(headings(en, "## "))
	if want < 8 {
		t.Fatalf("the English guide has only %d sections", want)
	}
	for _, l := range Languages {
		_, md := UserGuide(l)
		if got := len(headings(md, "## ")); got != want {
			t.Errorf("%s has %d sections, English has %d", l, got, want)
		}
		if got, wantBold := strings.Count(md, "**Beispiel")+strings.Count(md, "**Example")+strings.Count(md, "**Ejemplo"), 2; got != wantBold {
			t.Errorf("%s: want the two worked examples of connected knowledge, got %d", l, got)
		}
	}
}

func TestUserGuide_unknownLanguageFallsBackToEnglish(t *testing.T) {
	enTitle, _ := UserGuide("en")
	for _, l := range []string{"", "fr", "EN", "de-DE"} {
		if title, _ := UserGuide(l); title != enTitle {
			t.Errorf("%q: title %q, want the English %q", l, title, enTitle)
		}
	}
}

func TestUserGuideTitles(t *testing.T) {
	titles := UserGuideTitles()
	if len(titles) != len(Languages) {
		t.Fatalf("got %v", titles)
	}
	if de, _ := UserGuide("de"); !containsString(titles, de) {
		t.Errorf("the German title %q missing from %v", de, titles)
	}
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// The user guide talks to people; nothing in it may promise what the product
// does not do or name tools that do not exist. It names the department and the
// pages the way the interface labels them.
func TestUserGuide_usesTheInterfaceWordsForDepartmentAndTokens(t *testing.T) {
	want := map[string][2]*regexp.Regexp{
		"en": {regexp.MustCompile(`\*\*Public\*\*`), regexp.MustCompile(`"My tokens"`)},
		"de": {regexp.MustCompile(`\*\*Öffentlich\*\*`), regexp.MustCompile(`"Meine Token"`)},
		"es": {regexp.MustCompile(`\*\*Público\*\*`), regexp.MustCompile(`"Mis tokens"`)},
	}
	for l, res := range want {
		_, md := UserGuide(l)
		for _, re := range res {
			if !re.MatchString(md) {
				t.Errorf("%s: %s not found", l, re)
			}
		}
	}
}

func TestAgentGuide_namesTheCurrentReadTool(t *testing.T) {
	for _, tool := range []string{"read_knowledge", "search_knowledge", "list_knowledge", "explore_relationships"} {
		if !strings.Contains(AgentGuideMD, tool) {
			t.Errorf("the Agent Guide does not mention %s", tool)
		}
	}
	if strings.Contains(AgentGuideMD, "set_knowledge_visibility") {
		t.Error("the Agent Guide names a tool that no longer exists")
	}
}
