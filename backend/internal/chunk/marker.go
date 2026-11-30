package chunk

import (
	"strings"
	"unicode"
)

// Marker is the line an agent puts into a text where a new chunk starts, so it
// can send the document once instead of as text plus the same text cut into chunks. A
// line consisting solely of it (spaces around it and a CR before the line feed are
// tolerated) splits the text; the marker lines are not part of the stored text.
const Marker = "<<<chunk>>>"

// HasMarker reports whether text contains at least one marker line.
func HasMarker(text string) bool {
	for _, line := range strings.SplitAfter(text, "\n") {
		if isMarkerLine(line) {
			return true
		}
	}
	return false
}

// SplitMarked cuts text at its marker lines and drops them. Each chunk keeps its own
// line ends: "A\n<<<chunk>>>\nB" gives "A\n" and "B", which concatenate to "A\nB", the
// text without the marker line. A text without a marker is one chunk. Two markers in a
// row, or one at the very start or end, give an empty chunk; ValidateChunks refuses it.
func SplitMarked(text string) []string {
	var (
		chunks []string
		cur    strings.Builder
	)
	for _, line := range strings.SplitAfter(text, "\n") {
		if isMarkerLine(line) {
			chunks = append(chunks, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteString(line)
	}
	return append(chunks, cur.String())
}

// Assemble is the text a list of chunks stands for, when the caller sent only the
// chunks (or only a marked text): their concatenation. ValidateChunks compares the
// chunks against the text without its outer whitespace, so the first chunk loses its
// leading and the last its trailing whitespace here — a final line feed in the last
// chunk would otherwise make an otherwise exact split fail.
func Assemble(chunks []string) (string, []string) {
	if len(chunks) == 0 {
		return "", chunks
	}
	out := append([]string(nil), chunks...)
	out[0] = strings.TrimLeftFunc(out[0], unicode.IsSpace)
	last := len(out) - 1
	out[last] = strings.TrimRightFunc(out[last], unicode.IsSpace)
	return strings.Join(out, ""), out
}

func isMarkerLine(line string) bool {
	return strings.TrimSpace(line) == Marker
}
