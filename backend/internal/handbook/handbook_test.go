package handbook

import (
	"strings"
	"testing"
)

func TestSectionsAreParsedInOrder(t *testing.T) {
	for _, lang := range []string{"de", "en"} {
		s := Sections(lang)
		if len(s) < 30 {
			t.Fatalf("%s: only %d sections", lang, len(s))
		}
		if s[0].Level != 1 || s[1].Level != 2 || s[1].Chapter != s[0].ID {
			t.Errorf("%s: first sections %+v %+v", lang, s[0], s[1])
		}
		ids := map[string]bool{}
		for _, x := range s {
			if ids[x.ID] {
				t.Errorf("%s: id %q twice", lang, x.ID)
			}
			ids[x.ID] = true
			if strings.Contains(x.Markdown, "\n# ") || strings.HasPrefix(x.Markdown, "#") && !strings.HasPrefix(x.Markdown, "###") {
				t.Errorf("%s: heading left inside %q", lang, x.ID)
			}
		}
	}
}

func TestLanguageFallback(t *testing.T) {
	if Lang("de-DE") != "de" || Lang("es") != Fallback || Lang("") != Fallback {
		t.Errorf("Lang: %q %q %q", Lang("de-DE"), Lang("es"), Lang(""))
	}
	if Sections("es")[0].Title != Sections("en")[0].Title {
		t.Error("an unknown language must fall back to English")
	}
}

func TestEveryPictureExistsInEveryLanguage(t *testing.T) {
	for _, lang := range Languages() {
		for _, s := range Sections(lang) {
			for _, m := range strings.Split(s.Markdown, "](images/")[1:] {
				name := m[:strings.Index(m, ")")]
				b, ok := Image(name, lang)
				if !ok || !strings.HasPrefix(string(b), "<svg") {
					t.Errorf("%s: picture %q missing", lang, name)
				}
				if strings.Contains(strings.ToLower(string(b)), "<script") {
					t.Errorf("%s: picture %q holds a script", lang, name)
				}
			}
		}
	}
	if _, ok := Image("../handbook.go", "de"); ok {
		t.Error("a path outside the pictures was served")
	}
}

func TestSearch(t *testing.T) {
	hits := Search("de", "Säule GC", 5)
	if len(hits) == 0 {
		t.Fatal("nothing found for a GC column")
	}
	if hits := Search("en", "shift handover", 3); len(hits) == 0 || len(hits) > 3 {
		t.Errorf("hits: %d", len(hits))
	}
	if Search("de", "zzzunbekanntzzz", 5) != nil {
		t.Error("found something for nonsense")
	}
}

func TestSlug(t *testing.T) {
	if got := slug("Wer was sieht: Abteilungen und Gruppen"); got != "wer-was-sieht-abteilungen-und-gruppen" {
		t.Errorf("slug %q", got)
	}
	if got := slug("Prüfen und Übergabe"); got != "pruefen-und-uebergabe" {
		t.Errorf("slug %q", got)
	}
}

func TestMarkdownHoldsEverything(t *testing.T) {
	m := Markdown("en")
	if !strings.HasPrefix(m, "# What The Knowledge is") || !strings.Contains(m, "## Task lists") && !strings.Contains(m, "# Task lists") {
		t.Errorf("markdown starts %q", m[:40])
	}
}
