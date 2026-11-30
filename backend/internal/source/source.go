// Package source says where a passage of learning material comes from: the
// book (title and edition) a document was taken from, and the printed pages of each
// chunk. Pages are marked in the text itself — `<!-- page 18 -->` (also "Seite",
// "página", "pagina", "p.", "S.") on a line of its own before the text of that page — so they survive
// chunking, patches and versions unchanged; everything here derives them from the
// markers.
package source

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Book is the book a document was taken from. Both fields are required together.
type Book struct {
	Title   string `json:"title"`
	Edition string `json:"edition"`
}

// Limits match migration 0065.
const (
	MaxBookTitle   = 300
	MaxBookEdition = 100
)

// ErrIncompleteBook means a book was named without its title or its edition.
var ErrIncompleteBook = errors.New("a book needs both title and edition (e.g. \"3. Auflage 2021\")")

// Normalize trims a book and checks it. A nil or all-empty book is "no book" (nil);
// a half-filled one is an error.
func Normalize(b *Book) (*Book, error) {
	if b == nil {
		return nil, nil
	}
	t, e := strings.TrimSpace(b.Title), strings.TrimSpace(b.Edition)
	switch {
	case t == "" && e == "":
		return nil, nil
	case t == "" || e == "":
		return nil, ErrIncompleteBook
	case len([]rune(t)) > MaxBookTitle:
		return nil, fmt.Errorf("book title is longer than %d characters", MaxBookTitle)
	case len([]rune(e)) > MaxBookEdition:
		return nil, fmt.Errorf("book edition is longer than %d characters", MaxBookEdition)
	}
	return &Book{Title: t, Edition: e}, nil
}

// markerRE finds page markers: only a marker on a line of its own counts, so a text
// that explains markers (`<!-- page 18 -->` in a sentence) is not taken for pages.
// PostgresPattern finds the same comment anywhere, for `~*` in SQL: it only narrows
// the chunks fetched, markerRE decides.
var (
	markerRE        = regexp.MustCompile(`(?im)^[ \t]*<!--[ \t]*(?:page|seite|p[aá]gina|p\.|s\.)[ \t]*(\d{1,5})[ \t]*-->[ \t\r]*$`)
	PostgresPattern = `<!--[[:space:]]*(page|seite|p[aá]gina|p\.|s\.)[[:space:]]*[0-9]{1,5}[[:space:]]*-->`
)

// Marker returns the marker for a page, as the scan import writes it.
func Marker(page int) string { return fmt.Sprintf("<!-- page %d -->", page) }

type marker struct{ start, end, page int }

func markers(text string) []marker {
	var out []marker
	for _, m := range markerRE.FindAllStringSubmatchIndex(text, -1) {
		p, err := strconv.Atoi(text[m[2]:m[3]])
		if err != nil {
			continue
		}
		out = append(out, marker{m[0], m[1], p})
	}
	return out
}

// LastPage is the page the end of text is on: its last marker, or 0 without one.
func LastPage(text string) int {
	ms := markers(text)
	if len(ms) == 0 {
		return 0
	}
	return ms[len(ms)-1].page
}

// Pages returns the pages a chunk covers. carry is the page in force before the
// chunk (the last marker of the earlier chunks, 0 for none). from is the page of the
// chunk's first text; to the page of its last. Both are 0 when nothing is known.
func Pages(carry int, chunk string) (from, to int) {
	ms := markers(chunk)
	if len(ms) == 0 {
		return carry, carry
	}
	from = carry
	if strings.TrimSpace(chunk[:ms[0].start]) == "" {
		from = ms[0].page
	}
	// The chunk's last text: the page in force where non-blank text last appears.
	to = from
	for i, m := range ms {
		next := len(chunk)
		if i+1 < len(ms) {
			next = ms[i+1].start
		}
		if strings.TrimSpace(chunk[m.end:next]) != "" {
			to = m.page
		}
	}
	if from == 0 {
		from = to
	}
	return from, to
}

// AllPages returns from/to for every chunk of a document, in order.
func AllPages(chunks []string) [][2]int {
	out := make([][2]int, len(chunks))
	carry := 0
	for i, c := range chunks {
		f, t := Pages(carry, c)
		out[i] = [2]int{f, t}
		if lp := LastPage(c); lp != 0 {
			carry = lp
		}
	}
	return out
}

// Ref is where one passage comes from, as search hits and reads report it.
type Ref struct {
	Book     string `json:"book,omitempty"`
	Edition  string `json:"edition,omitempty"`
	PageFrom int    `json:"page_from,omitempty"`
	PageTo   int    `json:"page_to,omitempty"`
}

// Empty is true when nothing is known.
func (r Ref) Empty() bool { return r.Book == "" && r.PageFrom == 0 }

// String renders a ref for an agent: `"Title", Edition, p. 18–19`.
func (r Ref) String() string {
	var parts []string
	if r.Book != "" {
		parts = append(parts, strconv.Quote(r.Book), r.Edition)
	}
	switch {
	case r.PageFrom == 0:
	case r.PageTo > r.PageFrom:
		parts = append(parts, fmt.Sprintf("p. %d–%d", r.PageFrom, r.PageTo))
	default:
		parts = append(parts, fmt.Sprintf("p. %d", r.PageFrom))
	}
	return strings.Join(parts, ", ")
}
