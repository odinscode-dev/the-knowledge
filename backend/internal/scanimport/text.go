package scanimport

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// Turning recognized pages into text an agent can work with: one paragraph per
// paragraph (not one line per printed line), words split at a line end joined again,
// running heads and page numbers dropped, and every page introduced by its marker.

var (
	// hyphenBreak is a word split at the end of a line: "Neutrali-\nsation".
	hyphenBreak = regexp.MustCompile(`(\p{L})[-\x{00AD}]\n[ \t]*(\p{Ll})`)
	digitsRE    = regexp.MustCompile(`\d+`)
	bulletRE    = regexp.MustCompile(`^\s*([-•·*▪–]|\d{1,3}[.)]|[a-z][.)])\s+`)
	spacesRE    = regexp.MustCompile(`[ \t]+`)
	bareMarker  = regexp.MustCompile(`^\s*<!-- page \d+ -->\s*$`)
)

// CleanPage tidies one page's text: line endings, split words, wrapped lines.
func CleanPage(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\f", "\n")
	text = hyphenBreak.ReplaceAllString(text, "$1$2")

	var paras []string
	for _, block := range regexp.MustCompile(`\n[ \t]*\n+`).Split(text, -1) {
		lines := strings.Split(block, "\n")
		var out []string
		for _, l := range lines {
			l = strings.TrimSpace(spacesRE.ReplaceAllString(l, " "))
			if l == "" {
				continue
			}
			// A list item or a line after a short heading-like line starts anew;
			// anything else continues the line before.
			if len(out) == 0 || bulletRE.MatchString(l) || endsLine(out[len(out)-1]) {
				out = append(out, l)
				continue
			}
			out[len(out)-1] += " " + l
		}
		if len(out) > 0 {
			paras = append(paras, strings.Join(out, "\n"))
		}
	}
	return strings.Join(paras, "\n\n")
}

// endsLine says whether a line stands on its own, so the next line does not continue
// it: a heading (a few capitalized or numbered words without end punctuation).
func endsLine(prev string) bool {
	last, _ := utf8.DecodeLastRuneInString(prev)
	return utf8.RuneCountInString(prev) <= 60 && !strings.ContainsRune(".,;:-–", last) && looksLikeHeading(prev)
}

// looksLikeHeading: a few words, mostly capitalized or numbered ("2.3 Titration").
func looksLikeHeading(s string) bool {
	words := strings.Fields(s)
	if len(words) == 0 || len(words) > 6 {
		return false
	}
	if digitsRE.MatchString(words[0]) && strings.Trim(words[0], "0123456789.") == "" {
		return true
	}
	upper := 0
	for _, w := range words {
		r, _ := utf8.DecodeRuneInString(w)
		if unicode.IsUpper(r) {
			upper++
		}
	}
	return upper*2 >= len(words)
}

// DropRunningHeads removes lines that repeat at the top or bottom of many pages (a
// book's running head, the chapter name, "Seite 18") and lone page numbers there.
// Numbers are ignored when comparing, so "Kapitel 3 · 18" and "Kapitel 3 · 19" match.
func DropRunningHeads(pages []string) []string {
	edge := func(lines []string) []int {
		var idx []int
		for i := 0; i < len(lines) && len(idx) < 2; i++ {
			if strings.TrimSpace(lines[i]) != "" {
				idx = append(idx, i)
			}
		}
		for i := len(lines) - 1; i >= 0 && len(idx) < 4; i-- {
			if strings.TrimSpace(lines[i]) != "" {
				idx = append(idx, i)
			}
		}
		return idx
	}
	norm := func(l string) string {
		return strings.ToLower(digitsRE.ReplaceAllString(strings.Join(strings.Fields(l), " "), "#"))
	}
	split := make([][]string, len(pages))
	counts := map[string]int{}
	for i, p := range pages {
		split[i] = strings.Split(p, "\n")
		seen := map[string]bool{}
		for _, j := range edge(split[i]) {
			k := norm(split[i][j])
			if !seen[k] {
				seen[k] = true
				counts[k]++
			}
		}
	}
	repeat := len(pages) >= 3
	out := make([]string, len(pages))
	for i, lines := range split {
		drop := map[int]bool{}
		for _, j := range edge(lines) {
			l := strings.TrimSpace(lines[j])
			k := norm(l)
			lonePageNumber := digitsRE.MatchString(l) && strings.Trim(k, "#-–—. sitepganuch") == ""
			if lonePageNumber || (repeat && counts[k]*2 >= len(pages) && utf8.RuneCountInString(l) < 80) {
				drop[j] = true
			}
		}
		var kept []string
		for j, l := range lines {
			if !drop[j] {
				kept = append(kept, l)
			}
		}
		out[i] = strings.TrimSpace(strings.Join(kept, "\n"))
	}
	return out
}

// TextPage is one page as it goes into the document.
type TextPage struct {
	Printed int // printed page number; 0 = none
	Text    string
}

// Assemble joins pages into one text, each page introduced by its marker when it
// has a number.
func Assemble(pages []TextPage) string {
	var b strings.Builder
	for _, p := range pages {
		t := strings.TrimSpace(p.Text)
		if t == "" && p.Printed == 0 {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if p.Printed > 0 {
			b.WriteString(source.Marker(p.Printed))
			if t == "" {
				// A blank page keeps its marker but adds no paragraph break: as the
				// last page that break would end the text in whitespace, and the
				// chunks would no longer match the trimmed text they are checked
				// against (chunk.ValidateChunks).
				continue
			}
			b.WriteString("\n\n")
		}
		b.WriteString(t)
	}
	return b.String()
}

// Split cuts an assembled text into chunks of at most max characters whose
// concatenation is the text, exactly: at paragraph borders, a page marker preferably
// starting a chunk, an over-long paragraph at sentence ends or spaces.
func Split(text string, max int) []string {
	var parts []string
	for _, p := range splitKeep(text) {
		// A page marker belongs to the text after it.
		if n := len(parts); n > 0 && bareMarker.MatchString(parts[n-1]) {
			parts[n-1] += p
			continue
		}
		parts = append(parts, p)
	}
	var chunks []string
	cur := ""
	flush := func() {
		if cur != "" {
			chunks = append(chunks, cur)
			cur = ""
		}
	}
	for _, p := range parts {
		isMarker := strings.HasPrefix(strings.TrimSpace(p), "<!-- page ")
		if isMarker && utf8.RuneCountInString(cur) > max/4 {
			flush()
		}
		if utf8.RuneCountInString(cur)+utf8.RuneCountInString(p) <= max {
			cur += p
			continue
		}
		flush()
		for utf8.RuneCountInString(p) > max {
			cut := cutPoint(p, max)
			chunks = append(chunks, p[:cut])
			p = p[cut:]
		}
		cur = p
	}
	flush()
	return chunks
}

// splitKeep splits after every blank-line separator, keeping the separator with the
// part before it.
func splitKeep(text string) []string {
	var out []string
	for {
		i := strings.Index(text, "\n\n")
		if i < 0 {
			if text != "" {
				out = append(out, text)
			}
			return out
		}
		j := i
		for j < len(text) && text[j] == '\n' {
			j++
		}
		out = append(out, text[:j])
		text = text[j:]
	}
}

// cutPoint is a byte index ≤ max runes into s: after the last sentence end, else
// after the last space, else at max runes.
func cutPoint(s string, max int) int {
	limit := len(s)
	if n := 0; true {
		for i := range s {
			if n == max {
				limit = i
				break
			}
			n++
		}
	}
	head := s[:limit]
	for _, sep := range []string{". ", "? ", "! ", "\n", " "} {
		if i := strings.LastIndex(head, sep); i > limit/3 {
			return i + len(sep)
		}
	}
	return limit
}
