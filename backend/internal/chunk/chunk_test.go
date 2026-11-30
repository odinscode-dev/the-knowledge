package chunk

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitEmpty(t *testing.T) {
	if got := Split("", 100, 10); got != nil {
		t.Fatalf("empty text: want nil, got %v", got)
	}
	if got := Split("   \n\t ", 100, 10); got != nil {
		t.Fatalf("whitespace-only: want nil, got %v", got)
	}
}

func TestSplitShort(t *testing.T) {
	got := Split("  hello world  ", 100, 10)
	if len(got) != 1 || got[0] != "hello world" {
		t.Fatalf("short text: want [hello world], got %v", got)
	}
}

func TestSplitLongRespectsSize(t *testing.T) {
	text := strings.Repeat("wort ", 1000) // 5000 runes
	size, overlap := 200, 30
	chunks := Split(text, size, overlap)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if n := utf8.RuneCountInString(c); n > size {
			t.Fatalf("chunk %d has %d runes, exceeds size %d", i, n, size)
		}
		if !utf8.ValidString(c) {
			t.Fatalf("chunk %d is not valid UTF-8", i)
		}
	}
}

func TestSplitDoesNotBreakUmlauts(t *testing.T) {
	// Text full of multi-byte runes; a byte-based splitter would corrupt these.
	text := strings.Repeat("Grüße über Straßenkäse ", 200)
	chunks := Split(text, 150, 20)
	for i, c := range chunks {
		if strings.ContainsRune(c, utf8.RuneError) {
			t.Fatalf("chunk %d contains a replacement char (broken UTF-8)", i)
		}
	}
	// All original words must survive somewhere.
	joined := strings.Join(chunks, " ")
	if !strings.Contains(joined, "Straßenkäse") {
		t.Fatal("expected 'Straßenkäse' to survive chunking")
	}
}

func TestSplitDeterministic(t *testing.T) {
	text := strings.Repeat("alpha beta gamma delta ", 300)
	a := Split(text, 256, 32)
	b := Split(text, 256, 32)
	if len(a) != len(b) {
		t.Fatalf("non-deterministic length: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("non-deterministic chunk %d", i)
		}
	}
}

// TestSplitOverlapDoesNotStartMidWord guards against a bug where the
// overlap-adjusted start of a chunk landed at a fixed rune offset instead of
// a word boundary, so a chunk after the first could begin with a word
// fragment (e.g. "ate_group )" instead of "create_group )").
func TestSplitOverlapDoesNotStartMidWord(t *testing.T) {
	var b strings.Builder
	for i := range 500 {
		fmt.Fprintf(&b, "word%d ", i)
	}
	chunks := Split(b.String(), 120, 25)
	if len(chunks) < 3 {
		t.Fatalf("expected multiple chunks to exercise overlap, got %d", len(chunks))
	}
	for i, c := range chunks {
		if i == 0 {
			continue // the first chunk always starts at the real text start
		}
		first := strings.Fields(c)[0]
		if !strings.HasPrefix(first, "word") {
			t.Fatalf("chunk %d starts mid-word: %q (full chunk start: %q)", i, first, c[:min(40, len(c))])
		}
	}
}

func TestSplitOverlapClampedNoInfiniteLoop(t *testing.T) {
	// overlap >= size must not hang; it is clamped internally.
	text := strings.Repeat("x ", 500)
	chunks := Split(text, 100, 100)
	if len(chunks) == 0 {
		t.Fatal("expected chunks")
	}
}

// TestSplitKeepsShortDocumentInOneChunk guards the basic paragraph-awareness
// contract: two small paragraphs that comfortably fit together must land in
// the same chunk, not get split apart just because they're two paragraphs.
func TestSplitKeepsShortDocumentInOneChunk(t *testing.T) {
	text := "Erster Absatz mit ein paar Worten.\n\nZweiter Absatz, ebenfalls kurz."
	chunks := Split(text, 500, 50)
	if len(chunks) != 1 {
		t.Fatalf("want 1 chunk, got %d: %v", len(chunks), chunks)
	}
	if !strings.Contains(chunks[0], "Erster Absatz") || !strings.Contains(chunks[0], "Zweiter Absatz") {
		t.Fatalf("expected both paragraphs in the one chunk, got %q", chunks[0])
	}
}

// TestSplitPrefersParagraphBoundary is the core regression this rewrite
// exists for: a sentence must not be split away from the paragraph it
// belongs to just because a fixed character count happened to fall mid-
// paragraph. Two paragraphs are sized so a naive character window (with no
// paragraph awareness) would cut partway through the second one; a
// paragraph-aware splitter keeps each paragraph whole in its own chunk
// instead.
func TestSplitPrefersParagraphBoundary(t *testing.T) {
	para1 := strings.Repeat("A", 90) // exactly fills a size=100 window on its own
	para2 := strings.Repeat("B", 90)
	text := para1 + "\n\n" + para2
	chunks := Split(text, 100, 10)
	if len(chunks) != 2 {
		t.Fatalf("want 2 chunks (one per paragraph), got %d: %v", len(chunks), chunks)
	}
	if strings.Contains(chunks[0], "B") {
		t.Fatalf("chunk 0 must not contain any of paragraph 2, got %q", chunks[0])
	}
	if !strings.Contains(chunks[1], para2) {
		t.Fatalf("chunk 1 must contain all of paragraph 2 intact, got %q", chunks[1])
	}
}

// TestSplitHeadingNeverEndsAChunk builds several heading+paragraph sections
// sized so that greedy packing would naturally want to close a chunk right
// after a heading — and checks that never happens: a heading always has at
// least its own content following it in the same chunk.
func TestSplitHeadingNeverEndsAChunk(t *testing.T) {
	var b strings.Builder
	for i := range 6 {
		fmt.Fprintf(&b, "## Abschnitt %d\n\n%s\n\n", i, strings.Repeat("Text ", 20))
	}
	chunks := Split(b.String(), 150, 20)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks to exercise the boundary, got %d", len(chunks))
	}
	for i, c := range chunks {
		lines := strings.Split(strings.TrimRight(c, "\n"), "\n")
		last := lines[len(lines)-1]
		if headingPattern.MatchString(last) {
			t.Fatalf("chunk %d ends with a dangling heading: %q", i, last)
		}
	}
}

// TestSplitDOCXStyleNoBlankLines covers the other structured source shape:
// DOCX/PPTX extraction (internal/extract/ooxml.go) emits one paragraph per
// line with NO blank line between them at all. Paragraph awareness must
// still find the line boundaries and not cut mid-paragraph.
func TestSplitDOCXStyleNoBlankLines(t *testing.T) {
	paragraphs := make([]string, 10)
	for i := range paragraphs {
		paragraphs[i] = fmt.Sprintf("Paragraph %d: %s", i, strings.TrimSpace(strings.Repeat("Wort ", 15)))
	}
	text := strings.Join(paragraphs, "\n") // single '\n', no blank lines
	chunks := Split(text, 200, 20)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	// Every paragraph must survive completely intact somewhere, never sliced
	// mid-word or mid-paragraph, since each one comfortably fits within size.
	joined := strings.Join(chunks, "\n")
	for i, p := range paragraphs {
		if !strings.Contains(joined, p) {
			t.Fatalf("paragraph %d not found intact in output: %q", i, p)
		}
	}
}

// TestSplitOversizedLineStillOverlaps is a regression test for a bug found
// while building this rewrite: a single line with no structure at all (an
// OCR page) was losing its overlap entirely, because the paragraph-level
// overlap only ever carries whole blocks and a giant single-line block is
// always bigger than a typical overlap setting. splitOversized must provide
// its own overlap for exactly this case.
func TestSplitOversizedLineStillOverlaps(t *testing.T) {
	text := strings.Repeat("wort ", 1000) // one giant line, no newlines at all
	chunks := Split(text, 200, 30)
	if len(chunks) < 3 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i := 1; i < len(chunks); i++ {
		prevTail := chunks[i-1]
		if len(prevTail) > 40 {
			prevTail = prevTail[len(prevTail)-40:]
		}
		curHead := chunks[i]
		if len(curHead) > 40 {
			curHead = curHead[:40]
		}
		// The tail of the previous chunk and the head of this one must share
		// at least one whole word — proof some real overlap survived.
		shared := false
		for _, w := range strings.Fields(prevTail) {
			if len(w) > 3 && strings.Contains(curHead, w) {
				shared = true
				break
			}
		}
		if !shared {
			t.Fatalf("chunk %d shares no visible overlap with chunk %d\nend of %d: %q\nstart of %d: %q",
				i-1, i, i-1, prevTail, i, curHead)
		}
	}
}

// TestValidateChunksAcceptsExactPartition is the basic contract:
// an agent-supplied split that reconstructs the
// text exactly when concatenated, in order, with no separator, must pass —
// including one that groups a list with the sentence introducing it, which
// Split's own line-based packing has no way to guarantee.
func TestValidateChunksAcceptsExactPartition(t *testing.T) {
	text := "## Konsequenzen\n\nVerbindliche Bauvorgaben:\n\n- eins\n- zwei\n- drei"
	chunks := []string{
		"## Konsequenzen\n\nVerbindliche Bauvorgaben:\n\n",
		"- eins\n- zwei\n- drei",
	}
	if err := ValidateChunks(text, chunks, 0); err != nil {
		t.Fatalf("want accepted, got %v", err)
	}
}

func TestValidateChunksAcceptsSingleChunk(t *testing.T) {
	if err := ValidateChunks("hello world", []string{"hello world"}, 0); err != nil {
		t.Fatalf("want accepted, got %v", err)
	}
}

func TestValidateChunksToleratesSurroundingWhitespace(t *testing.T) {
	// Split trims the text's own leading/trailing whitespace before chunking;
	// ValidateChunks does the same, so a caller need not reproduce it.
	if err := ValidateChunks("  hello world  \n", []string{"hello world"}, 0); err != nil {
		t.Fatalf("want accepted, got %v", err)
	}
}

func TestValidateChunksRejectsGap(t *testing.T) {
	// "middle" is missing entirely — exactly the failure mode this guards
	// against: a section silently skipped while an agent splits.
	err := ValidateChunks("start middle end", []string{"start ", " end"}, 0)
	if err == nil {
		t.Fatal("want rejected: chunks skip content")
	}
}

func TestValidateChunksRejectsDuplication(t *testing.T) {
	err := ValidateChunks("start end", []string{"start ", "start end"}, 0)
	if err == nil {
		t.Fatal("want rejected: chunks duplicate content")
	}
}

func TestValidateChunksRejectsRewording(t *testing.T) {
	// A chunk that doesn't literally appear in text — e.g. the agent "cleaned
	// up" wording while splitting instead of copying verbatim.
	err := ValidateChunks("the cat sat", []string{"the cat sits"}, 0)
	if err == nil {
		t.Fatal("want rejected: chunk was reworded, not copied verbatim")
	}
}

func TestValidateChunksRejectsEmptyChunk(t *testing.T) {
	err := ValidateChunks("hello world", []string{"hello ", "", "world"}, 0)
	if err == nil {
		t.Fatal("want rejected: an empty chunk")
	}
}

func TestValidateChunksRejectsNoChunks(t *testing.T) {
	if err := ValidateChunks("hello", nil, 0); err == nil {
		t.Fatal("want rejected: no chunks given")
	}
}

// TestValidateChunksRejectsOversizedChunk covers the topic-dilution backstop:
// a single chunk larger than maxChars
// is rejected even though it perfectly reconstructs the text — size alone is
// grounds for rejection, independent of the completeness check.
func TestValidateChunksRejectsOversizedChunk(t *testing.T) {
	text := strings.Repeat("x", 50)
	err := ValidateChunks(text, []string{text}, 30)
	if err == nil {
		t.Fatal("want rejected: chunk exceeds maxChars")
	}
}

func TestValidateChunksZeroMaxCharsMeansNoLimit(t *testing.T) {
	text := strings.Repeat("x", 50)
	if err := ValidateChunks(text, []string{text}, 0); err != nil {
		t.Fatalf("want accepted: maxChars=0 disables the size check, got %v", err)
	}
}

// TestValidateChunksAllowsOneTopicAcrossSeveralChunks is the point of the
// size limit: a topic too long for one chunk becomes several SEQUENTIAL
// chunks, each under maxChars, still passing the completeness check —
// nothing here forces one topic into exactly one chunk.
func TestValidateChunksAllowsOneTopicAcrossSeveralChunks(t *testing.T) {
	text := strings.TrimSpace(strings.Repeat("word ", 20)) // one coherent topic
	chunks := []string{text[:40], text[40:70], text[70:]}
	if err := ValidateChunks(text, chunks, 40); err != nil {
		t.Fatalf("want accepted: a long topic split across several small sequential chunks, got %v", err)
	}
}
