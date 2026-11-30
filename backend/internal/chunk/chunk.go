// Package chunk splits document text into overlapping windows before
// embedding, and validates a caller-supplied split (ValidateChunks). It works
// on runes (not bytes) so multi-byte characters — German umlauts, ß — are
// never cut in half. The output is deterministic for a given input and
// settings.
//
// Splitting is paragraph-aware: text is first broken into lines (blank lines
// act as separators and are dropped), then packed greedily into chunks so a
// chunk boundary falls between paragraphs rather than at an arbitrary
// character offset — a sentence referencing "the paragraph above" stays with
// that paragraph far more often than a pure character count would manage.
// This works whether the source uses blank-line-separated paragraphs
// (Markdown/plain text) or one paragraph per line with no blank separator at
// all (DOCX/PPTX extraction, internal/extract/ooxml.go) — both reduce to
// "one paragraph per line" once blank lines are dropped. A markdown heading
// (`# ...` through `###### ...`) is never left alone at the end of a chunk
// with its content pushed into the next one. Content with no line breaks at
// all (an OCR page, a single giant paragraph) falls back to the previous
// word-boundary-aware character split for that content alone — the
// structure-aware packing has nothing to work with there, same as before
// this existed.
//
// Split (this package's own algorithm) has no notion of what a chunk is
// ABOUT — it cannot tell that a sentence introducing a list belongs with
// that list, or that a table row and the paragraph after it are unrelated
// topics that should not share one embedding vector. So
// the calling agent — already reading and understanding the text — decides
// chunk boundaries itself (one topic per chunk) for every MCP-mediated
// ingest; Split now only serves callers with no agent in the loop at all
// (documents_reindex.go's legacy-document repair path). ValidateChunks is
// the mechanical safety net for the agent-supplied path: it cannot judge
// whether the split points are good, but it guarantees nothing was skipped,
// duplicated, or silently reworded while splitting.
package chunk

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// headingPattern matches a Markdown ATX heading line ("# Title" through
// "###### Title"). DOCX/PPTX/plain-text extraction has no equivalent marker
// — those formats simply never trigger the orphan protection below, which is
// the correct behavior: there is no heading to protect.
var headingPattern = regexp.MustCompile(`^#{1,6}\s+\S`)

// block is one paragraph-sized unit of text ready to be packed into a chunk.
type block struct {
	text    string
	heading bool
	// standalone marks a piece produced by splitOversized: it is already a
	// full, correctly-overlapping chunk-sized window on its own (structureless
	// content has nothing smaller to pack), so pack must never merge it with
	// a neighboring block, and Split must never prepend extra overlap onto
	// it — splitOversized already built that overlap in.
	standalone bool
}

// Split cuts text into chunks of at most size runes, each overlapping the
// previous by roughly overlap runes. It trims surrounding whitespace first;
// empty or whitespace-only input yields no chunks. Invalid settings are
// clamped to sane values so a misconfig never produces an infinite loop.
func Split(text string, size, overlap int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if size <= 0 {
		size = 1000
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= size {
		overlap = size / 5 // keep forward progress guaranteed
	}

	// Groups are packed to size-overlap, not size, so that prepending up to
	// overlap runes of context from the previous group still respects size
	// as a hard cap on the final chunk — the same guarantee the old
	// character-window splitter made.
	packSize := size - overlap

	leaves := leafBlocks(text, size, packSize, overlap)
	if len(leaves) == 0 {
		return nil
	}
	groups := pack(leaves, packSize)

	chunks := make([]string, len(groups))
	for i, g := range groups {
		if i > 0 && overlap > 0 && !g[0].standalone {
			g = prependOverlap(groups[i-1], g, overlap)
		}
		parts := make([]string, len(g))
		for j, b := range g {
			parts[j] = b.text
		}
		chunks[i] = strings.Join(parts, "\n")
	}
	return chunks
}

// ValidateChunks checks a caller-supplied chunk split
// (the agent that read the text decides where to cut it, not this package's
// algorithm) for the two properties that can be checked mechanically:
//
//  1. Completeness: concatenating chunks, in order, with no separator, must
//     reproduce text exactly (after trimming its surrounding whitespace, same
//     as Split does). That guarantees no gap (a sentence quietly skipped
//     between two chunks) and no invention (a chunk containing something the
//     source never said).
//  2. Size: no single chunk may exceed maxChars runes (0 disables this check).
//     This is NOT the embedding service's own token limit (embedChunks/
//     ErrChunkTooLarge enforces that separately, unconditionally, regardless
//     of source) — it is a much smaller, deliberate backstop against topic
//     dilution (several unrelated ideas sharing one embedding vector,
//     observed live: a license table row, an unrelated verification
//     paragraph, and a new section's start, all in one ~1000-rune chunk).
//     A topic that genuinely needs more room than maxChars is meant to become
//     several SEQUENTIAL chunks, not one large one — nothing here limits how
//     many consecutive chunks one topic may span, only how large any one of
//     them may be.
//
// Deliberately does NOT, and cannot, judge whether the split points
// themselves are well chosen (a topic cut in half, or several topics crammed
// into one chunk that still fits under maxChars) — that judgment is what the
// calling agent is trusted to bring, having actually read and understood the
// text, which this package never does.
func ValidateChunks(text string, chunks []string, maxChars int) error {
	text = strings.TrimSpace(text)
	if len(chunks) == 0 {
		return fmt.Errorf("no chunks given")
	}
	for i, c := range chunks {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("chunk %d is empty", i+1)
		}
		if maxChars > 0 {
			if n := utf8.RuneCountInString(c); n > maxChars {
				return fmt.Errorf(
					"chunk %d has %d characters, exceeding the %d-character limit — split it into several sequential chunks instead of one large one",
					i+1, n, maxChars)
			}
		}
	}
	joined := strings.Join(chunks, "")
	if joined != text {
		return fmt.Errorf(
			"chunks do not reconstruct the original text exactly when concatenated in order (got %d characters, want %d) — a chunk was skipped, duplicated, reworded, or the whitespace at a cut point doesn't match the source exactly",
			utf8.RuneCountInString(joined), utf8.RuneCountInString(text))
	}
	return nil
}

// leafBlocks splits text into non-empty lines and tags headings. A line that
// fits within packSize is a normal, mergeable block. A line too big to
// combine with anything else but still within size stands alone as a single
// full-size block (no need to fragment it further). A line bigger than even
// size is cut into word-boundary-aware, self-overlapping windows
// (splitOversized) — the same algorithm this package used for everything
// before paragraph awareness existed, now scoped to just the content that
// still needs it (an OCR page, a huge table row with no line breaks at all).
func leafBlocks(text string, size, packSize, overlap int) []block {
	var out []block
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n := utf8.RuneCountInString(line)
		switch {
		case n <= packSize:
			out = append(out, block{text: line, heading: headingPattern.MatchString(line)})
		case n <= size:
			out = append(out, block{text: line, standalone: true})
		default:
			for _, piece := range splitOversized(line, size, overlap) {
				out = append(out, block{text: piece, standalone: true})
			}
		}
	}
	return out
}

// pack greedily groups leaves into chunks of at most maxSize runes (plus one
// rune per internal "\n" join). A group is never closed right after a
// heading with nothing following it in that group — the heading moves to
// seed the next group instead, so it stays with its content.
func pack(leaves []block, maxSize int) [][]block {
	var groups [][]block
	var current []block
	currentLen := 0

	closeGroup := func() {
		if len(current) == 0 {
			return
		}
		if len(current) > 1 && current[len(current)-1].heading {
			orphan := current[len(current)-1]
			groups = append(groups, current[:len(current)-1])
			current = []block{orphan}
			currentLen = utf8.RuneCountInString(orphan.text)
			return
		}
		groups = append(groups, current)
		current = nil
		currentLen = 0
	}

	for _, b := range leaves {
		if b.standalone {
			// Never merged with a neighbor: it's already a full, correctly
			// (self-)overlapping window on its own (see block.standalone).
			closeGroup()
			groups = append(groups, []block{b})
			continue
		}
		blen := utf8.RuneCountInString(b.text)
		sep := 0
		if len(current) > 0 {
			sep = 1
		}
		if currentLen > 0 && currentLen+sep+blen > maxSize {
			closeGroup()
			if len(current) > 0 {
				sep = 1
			} else {
				sep = 0
			}
			// Rare: the heading just orphan-seeded into current, plus b,
			// still doesn't fit (a long heading next to a near-maxSize
			// block) — close that heading-only group too rather than let
			// maxSize slip.
			if currentLen > 0 && currentLen+sep+blen > maxSize {
				closeGroup()
				sep = 0
			}
		}
		if sep == 1 {
			currentLen++
		}
		current = append(current, b)
		currentLen += blen
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	return groups
}

// prependOverlap carries the tail of the previous group (working backward
// from its end, whole blocks only) into the start of cur, up to overlap
// runes — the paragraph-aligned equivalent of the old fixed-rune-offset
// overlap. If even the single last block of prev exceeds overlap, no
// overlap is added rather than duplicating a whole oversized block just to
// satisfy a small overlap setting.
func prependOverlap(prev, cur []block, overlap int) []block {
	var tail []block
	length := 0
	for i := len(prev) - 1; i >= 0; i-- {
		blen := utf8.RuneCountInString(prev[i].text)
		sep := 0
		if length > 0 {
			sep = 1
		}
		if length+sep+blen > overlap {
			break
		}
		tail = append([]block{prev[i]}, tail...)
		length += sep + blen
	}
	if len(tail) == 0 {
		return cur
	}
	return append(tail, cur...)
}

// splitOversized cuts a single line with no useful internal structure (an
// OCR page, a huge table row) into word-boundary-aware, overlapping
// character windows — the exact algorithm this package used for everything
// before paragraph awareness existed, now scoped to just the content that
// still needs it. Each returned piece overlaps the next by roughly overlap
// runes, since pack/Split never add further overlap on top of a standalone
// piece (see block.standalone) — this is the only place structureless
// content gets any cross-chunk context carried forward at all.
func splitOversized(s string, size, overlap int) []string {
	runes := []rune(s)
	if len(runes) <= size {
		return []string{s}
	}

	var out []string
	start := 0
	for start < len(runes) {
		end := start + size
		if end >= len(runes) {
			out = append(out, strings.TrimSpace(string(runes[start:])))
			break
		}
		// Prefer to end at the last whitespace within the window, so we
		// break between words rather than inside one. Only back off within
		// the last quarter of the window, to avoid tiny pieces.
		cut := end
		minCut := start + size - size/4
		for i := end; i > minCut; i-- {
			if unicode.IsSpace(runes[i]) {
				cut = i
				break
			}
		}
		out = append(out, strings.TrimSpace(string(runes[start:cut])))
		// Advance, keeping `overlap` runes of context; always move forward.
		next := cut - overlap
		if next <= start {
			next = cut
		} else {
			// `next` landed at a fixed rune offset, not necessarily a word
			// boundary — walk forward to the end of whatever word (if any)
			// it cut into, then past the following whitespace, so the next
			// piece starts at the beginning of a word instead of mid-word.
			// Bounded by `cut`, itself already a safe whitespace point.
			for next < cut && !unicode.IsSpace(runes[next]) {
				next++
			}
			for next < cut && unicode.IsSpace(runes[next]) {
				next++
			}
		}
		start = next
	}
	return out
}
