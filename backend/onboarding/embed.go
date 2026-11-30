// Package onboarding embeds operator-facing bootstrap content that ships with
// the binary: the Agent Guide (English, read by agents) and the User Guide (the
// welcome document for people), seeded into every fresh deployment.
package onboarding

import (
	"embed"
	"strings"
)

//go:embed agent-guide.md
var AgentGuideMD string

//go:embed user-guide.en.md user-guide.de.md user-guide.es.md
var userGuides embed.FS

// Languages are the languages the User Guide exists in — the interface
// languages (frontend src/i18n, httpapi/language.go, migration 0030); a test in
// httpapi keeps the two lists together.
var Languages = []string{"en", "de", "es"}

// DefaultLanguage is the User Guide's language when the instance's own is not
// one of Languages.
const DefaultLanguage = "en"

// IsLanguage reports whether code is one of Languages.
func IsLanguage(code string) bool {
	for _, l := range Languages {
		if l == code {
			return true
		}
	}
	return false
}

// UserGuide returns the User Guide for language (English when there is none):
// its title, which is the file's first heading, and its Markdown.
func UserGuide(language string) (title, markdown string) {
	if !IsLanguage(language) {
		language = DefaultLanguage
	}
	raw, err := userGuides.ReadFile("user-guide." + language + ".md")
	if err != nil {
		// The names come from Languages and the files are embedded at build time.
		panic("onboarding: missing embedded user guide for " + language)
	}
	markdown = string(raw)
	first, _, _ := strings.Cut(markdown, "\n")
	return strings.TrimSpace(strings.TrimPrefix(first, "# ")), markdown
}

// UserGuideTitles lists the User Guide's title in every language. A document
// with any of them counts as "the User Guide is already there", so a language
// change never sows a second copy.
func UserGuideTitles() []string {
	titles := make([]string, 0, len(Languages))
	for _, l := range Languages {
		title, _ := UserGuide(l)
		titles = append(titles, title)
	}
	return titles
}

// UserGuideLanguage names the language of a User Guide title, false for a title
// that is none of them.
func UserGuideLanguage(title string) (string, bool) {
	for _, l := range Languages {
		if t, _ := UserGuide(l); t == title {
			return l, true
		}
	}
	return "", false
}
