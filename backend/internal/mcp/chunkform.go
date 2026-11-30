package mcp

import (
	"fmt"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/chunk"
)

// chunkForm is how an add_knowledge/update_knowledge call sent its text. The
// agent no longer has to write the document twice — once as text, once cut into chunks:
//
//   - formChunks: only chunks; the text is their concatenation.
//   - formMarked: only text, with a line consisting solely of chunk.Marker wherever a
//     new chunk starts; the marker lines are dropped from the stored text.
//   - formBoth: text and chunks, as before; the chunks must reproduce the text exactly.
//
// Every form ends in the same text/chunks pair and the same checks (chunk.ValidateChunks
// in internal/ingest: no empty chunk, none over KS_MAX_CHUNK_CHARS, exact reconstruction).
type chunkForm int

// chunkMarker is the marker line as the tool descriptions name it.
const chunkMarker = chunk.Marker

const (
	formBoth chunkForm = iota
	formChunks
	formMarked
)

// resolveChunks turns the text and chunks a call sent into the text to store and its
// chunks. msg is a caller-facing error when the combination cannot be used. A text
// without any marker and without chunks is refused, like a missing chunks field before:
// the split is the agent's decision, never a fallback.
func resolveChunks(text string, chunks *[]string) (string, []string, chunkForm, string) {
	hasText := strings.TrimSpace(text) != ""
	switch {
	case chunks != nil && hasText:
		return text, *chunks, formBoth, ""
	case chunks != nil:
		resolved, parts := chunk.Assemble(*chunks)
		if strings.TrimSpace(resolved) == "" {
			return "", nil, formChunks, "text and chunks are both empty — send the document's passages as chunks, or its text with " + chunk.Marker + " lines between the passages"
		}
		return resolved, parts, formChunks, ""
	case hasText:
		if !chunk.HasMarker(text) {
			return "", nil, formMarked, fmt.Sprintf(
				"no chunk split: put a line consisting solely of %s between two passages of text (one topic per passage), or send chunks and leave text out — text alone without a marker is not accepted, even for a document that is one single passage (send that as chunks: [\"...\"])",
				chunk.Marker)
		}
		parts := chunk.SplitMarked(text)
		for i, p := range parts {
			if strings.TrimSpace(p) == "" {
				return "", nil, formMarked, fmt.Sprintf(
					"chunk %d is empty: a %s line at the very start or end of text, or two of them with nothing but blank lines between — remove the extra marker",
					i+1, chunk.Marker)
			}
		}
		resolved, parts := chunk.Assemble(parts)
		return resolved, parts, formMarked, ""
	default:
		return "", nil, formBoth, fmt.Sprintf("text is required — send the document's text with a line consisting solely of %s between two passages, or its passages as chunks", chunk.Marker)
	}
}

// chunkErrorHint adds to a refused split what a chunk is in the form the caller used,
// so the agent corrects the right thing.
func chunkErrorHint(form chunkForm, text, msg string) string {
	if !strings.HasPrefix(msg, "invalid chunks") {
		return msg
	}
	switch {
	case form == formMarked:
		return msg + fmt.Sprintf(" (a chunk is the part of text between two lines consisting solely of %s; add such a line where the text should be split)", chunk.Marker)
	case form == formBoth && chunk.HasMarker(text):
		return msg + fmt.Sprintf(" (text contains %s lines: send either text with markers or chunks, not both)", chunk.Marker)
	}
	return msg
}
