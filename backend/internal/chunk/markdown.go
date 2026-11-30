package chunk

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Markdown cuts a Markdown text into passages the way an agent is asked to: a new
// passage at every heading, a heading always with the content under it, list items
// and paragraphs kept whole where they fit, at most maxChars characters each, no
// overlap. The passages concatenate to strings.TrimSpace(text) exactly, so they pass
// ValidateChunks. It serves the documents the server writes itself (the Agent Guide,
// the welcome text), which have no agent to cut them.
func Markdown(text string, maxChars int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var out []string
	cur := ""
	flush := func() {
		if cur != "" {
			out = append(out, cur)
			cur = ""
		}
	}
	for _, u := range markdownUnits(text) {
		if cur != "" && (headingPattern.MatchString(u) || runes(cur)+runes(u) > maxChars) {
			flush()
		}
		if runes(u) > maxChars {
			pieces := splitLong(u, maxChars)
			out = append(out, pieces[:len(pieces)-1]...)
			cur = pieces[len(pieces)-1]
			continue
		}
		cur += u
	}
	flush()
	return out
}

var unitStart = regexp.MustCompile(`^(#{1,6}\s|\s{0,4}([-*+]|\d+\.)\s)`)

// markdownUnits splits text into headings (joined to what follows), list items and
// paragraphs, each with the line breaks after it. Inside a code fence nothing starts
// a unit.
func markdownUnits(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	var units []string
	cur := ""
	inFence := false
	prevBlank := true
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		starts := !inFence && (unitStart.MatchString(l) || (prevBlank && trimmed != ""))
		if starts && strings.TrimSpace(cur) != "" {
			units = append(units, cur)
			cur = ""
		}
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
		}
		cur += l
		prevBlank = trimmed == ""
	}
	if cur != "" {
		units = append(units, cur)
	}
	// A heading alone is joined to the unit after it.
	var joined []string
	carry := ""
	for _, u := range units {
		u = carry + u
		carry = ""
		if headingPattern.MatchString(u) && !strings.Contains(strings.TrimRight(u, "\n"), "\n") {
			carry = u
			continue
		}
		joined = append(joined, u)
	}
	if carry != "" {
		joined = append(joined, carry)
	}
	return joined
}

// splitLong cuts one unit that is longer than maxChars: after a sentence where
// possible, else after a line, else after a space, else hard.
func splitLong(u string, maxChars int) []string {
	var out []string
	for runes(u) > maxChars {
		window := string([]rune(u)[:maxChars])
		cut := -1
		for _, sep := range []string{". ", ".\n", "\n", " "} {
			if i := strings.LastIndex(window, sep); i > 0 {
				cut = i + len(sep)
				break
			}
		}
		if cut <= 0 {
			cut = len(window)
		}
		out = append(out, u[:cut])
		u = u[cut:]
	}
	return append(out, u)
}

func runes(s string) int { return utf8.RuneCountInString(s) }
