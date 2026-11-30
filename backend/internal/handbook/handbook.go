// Package handbook is TK's handbook: every function explained for people, in German
// and English, with diagrams. The same text serves the web interface (an overlay with
// contents and search) and agents (an MCP resource and the read_handbook tool), so a
// person and their assistant read the same explanation.
//
// The chapters are markdown files in content/<lang>/, read in file-name order. A line
// starting with "# " opens a chapter, "## " a section in it. Pictures are referenced as
// images/<name>.svg and stored per language as content/images/<name>.<lang>.svg.
package handbook

import (
	"embed"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

//go:embed content
var content embed.FS

// Fallback is the language used when a requested one has no handbook.
const Fallback = "en"

// Section is one chapter (Level 1) or section of a chapter (Level 2).
type Section struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Level    int    `json:"level"`
	Chapter  string `json:"chapter"`
	Markdown string `json:"markdown"`
}

var (
	once     sync.Once
	sections map[string][]Section
)

// Languages lists the languages the handbook is written in.
func Languages() []string {
	load()
	out := make([]string, 0, len(sections))
	for l := range sections {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// Lang returns lang when the handbook exists in it, else Fallback.
func Lang(lang string) string {
	load()
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	if _, ok := sections[lang]; ok {
		return lang
	}
	return Fallback
}

// Sections returns the handbook in a language (Fallback when there is none), in order.
func Sections(lang string) []Section {
	load()
	return sections[Lang(lang)]
}

func load() {
	once.Do(func() {
		sections = map[string][]Section{}
		langs, _ := fs.ReadDir(content, "content")
		for _, l := range langs {
			if !l.IsDir() || l.Name() == "images" {
				continue
			}
			files, _ := fs.Glob(content, "content/"+l.Name()+"/*.md")
			slices.Sort(files)
			var out []Section
			seen := map[string]int{}
			for _, f := range files {
				raw, err := fs.ReadFile(content, f)
				if err != nil {
					continue
				}
				out = append(out, parse(string(raw), seen)...)
			}
			sections[l.Name()] = out
		}
	})
}

// parse splits one chapter file into its sections.
func parse(text string, seen map[string]int) []Section {
	var out []Section
	var cur *Section
	var body []string
	chapter := ""
	flush := func() {
		if cur != nil {
			cur.Markdown = strings.TrimSpace(strings.Join(body, "\n"))
			out = append(out, *cur)
		}
		body = nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		level := 0
		switch {
		case strings.HasPrefix(line, "# "):
			level = 1
		case strings.HasPrefix(line, "## "):
			level = 2
		}
		if level == 0 {
			body = append(body, line)
			continue
		}
		flush()
		title := strings.TrimSpace(line[level+1:])
		id := slug(title)
		if n := seen[id]; n > 0 {
			seen[id] = n + 1
			id = id + "-" + itoa(n+1)
		} else {
			seen[id] = 1
		}
		if level == 1 {
			chapter = id
		}
		cur = &Section{ID: id, Title: title, Level: level, Chapter: chapter}
	}
	flush()
	return out
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug makes an id from a title: lower case, umlauts spelled out, dashes.
func slug(title string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue")
	s := strings.ToLower(r.Replace(title))
	var b strings.Builder
	for _, c := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, c) {
			b.WriteRune(c)
		}
	}
	return strings.Trim(nonSlug.ReplaceAllString(b.String(), "-"), "-")
}

var imageName = regexp.MustCompile(`^[a-z0-9-]+\.svg$`)

// Image returns a picture of the handbook in a language (Fallback, then any), or
// false for an unknown name.
func Image(name, lang string) ([]byte, bool) {
	if !imageName.MatchString(name) {
		return nil, false
	}
	base := strings.TrimSuffix(name, ".svg")
	for _, l := range []string{Lang(lang), Fallback} {
		if b, err := fs.ReadFile(content, path.Join("content/images", base+"."+l+".svg")); err == nil {
			return b, true
		}
	}
	return nil, false
}

// Hit is a section that matches a search, with how often the words occur.
type Hit struct {
	Section
	Score int `json:"score"`
}

// Search finds the sections in which all words of the query occur (title counts
// double), best first; at most limit.
func Search(lang, query string, limit int) []Hit {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil
	}
	var hits []Hit
	for _, s := range Sections(lang) {
		title, body := strings.ToLower(s.Title), strings.ToLower(s.Markdown)
		score := 0
		all := true
		for _, w := range words {
			n := strings.Count(body, w) + 2*strings.Count(title, w)
			if n == 0 {
				all = false
				break
			}
			score += n
		}
		if all {
			hits = append(hits, Hit{Section: s, Score: score})
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int { return b.Score - a.Score })
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// Markdown returns the whole handbook in a language as one markdown text.
func Markdown(lang string) string {
	var b strings.Builder
	for i, s := range Sections(lang) {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(strings.Repeat("#", s.Level) + " " + s.Title)
		if s.Markdown != "" {
			b.WriteString("\n\n" + s.Markdown)
		}
	}
	return b.String()
}
