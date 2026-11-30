package ingest

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/chunk"
)

// Partial updates. update_knowledge replaces title and text completely, so
// fixing a typo or appending a paragraph meant sending the whole document again —
// slow for the agent and a chance to change something by accident. A patch names
// only what changes, by chunk number, and the server builds the new chunk list from
// the stored one inside the same locked transaction as every other update: the
// result goes through the same checks, the same version archive and the same index
// queue as a full replace.

// Edit operations.
const (
	EditReplace = "replace"
	EditInsert  = "insert"
	EditDelete  = "delete"
	EditAppend  = "append"
)

// ChunkEdit is one operation of a patch. Chunk is the 1-based number of a chunk in
// the document as it is stored now ("chunk 3 of 12" in read_knowledge); every edit
// of one patch refers to that same numbering, never to the result of an earlier
// edit, so the order of the edits does not matter. Chunks are the new passages:
// replace puts them where chunk Chunk was, insert puts them before it, append after
// the last chunk; delete takes none.
type ChunkEdit struct {
	Op     string
	Chunk  int
	Chunks []string
}

// ErrInvalidEdit means a patch cannot be applied as given (unknown operation, a chunk
// number out of range, two edits of one chunk); the message says which edit. It is
// caller-facing.
var ErrInvalidEdit = errors.New("invalid edit")

// ErrNotPatchable means the stored chunks do not add up to the stored text: the
// document was split by the server's own algorithm, whose chunks overlap, or comes
// from before chunks were stored. A patch by chunk number would duplicate text
// there; one full update_knowledge with the agent's own split fixes that for good.
var ErrNotPatchable = errors.New("this document cannot be changed by chunk number: its stored passages overlap or are missing (it was split automatically) — replace it once with update_knowledge and your own split, after that patches work")

// ApplyEdits builds the new chunk list from old and edits. It does not check chunk
// sizes or emptiness of the result; Patch validates the result like any other split.
func ApplyEdits(old []string, edits []ChunkEdit) ([]string, error) {
	out, _, err := applyEdits(old, edits)
	return out, err
}

// applyEdits is ApplyEdits that also reports, for every resulting chunk, the index
// of the stored chunk it is unchanged from, or -1 for a new or replaced passage.
func applyEdits(old []string, edits []ChunkEdit) ([]string, []int, error) {
	if len(edits) == 0 {
		return nil, nil, fmt.Errorf("%w: no edits given", ErrInvalidEdit)
	}
	n := len(old)
	before := make(map[int][][]string) // chunk number -> passages inserted before it
	replaced := make(map[int][]string) // chunk number -> its replacement (nil = deleted)
	touched := make(map[int]string)    // chunk number -> the op that replaced/deleted it
	var appended [][]string
	for i, e := range edits {
		where := fmt.Sprintf("edit %d (%s)", i+1, e.Op)
		switch e.Op {
		case EditReplace, EditInsert, EditDelete:
			if e.Chunk < 1 || e.Chunk > n {
				return nil, nil, fmt.Errorf("%w: %s: chunk %d does not exist, the document has chunks 1 to %d", ErrInvalidEdit, where, e.Chunk, n)
			}
		case EditAppend:
			if e.Chunk != 0 {
				return nil, nil, fmt.Errorf("%w: %s: append takes no chunk number, it always adds after the last chunk", ErrInvalidEdit, where)
			}
		default:
			return nil, nil, fmt.Errorf("%w: %s: unknown operation, use replace, insert, delete or append", ErrInvalidEdit, where)
		}
		if e.Op == EditDelete {
			if len(e.Chunks) > 0 {
				return nil, nil, fmt.Errorf("%w: %s: delete takes no text", ErrInvalidEdit, where)
			}
		} else if len(e.Chunks) == 0 {
			return nil, nil, fmt.Errorf("%w: %s: the new text is missing", ErrInvalidEdit, where)
		}
		switch e.Op {
		case EditReplace, EditDelete:
			if prev, ok := touched[e.Chunk]; ok {
				return nil, nil, fmt.Errorf("%w: %s: chunk %d is already changed by a %s in this patch — one replace or delete per chunk", ErrInvalidEdit, where, e.Chunk, prev)
			}
			touched[e.Chunk] = e.Op
			if e.Op == EditReplace {
				replaced[e.Chunk] = e.Chunks
			} else {
				replaced[e.Chunk] = nil
			}
		case EditInsert:
			before[e.Chunk] = append(before[e.Chunk], e.Chunks)
		case EditAppend:
			appended = append(appended, e.Chunks)
		}
	}

	out := make([]string, 0, n+len(edits))
	origin := make([]int, 0, n+len(edits))
	add := func(chunks []string) {
		for _, c := range chunks {
			out = append(out, c)
			origin = append(origin, -1)
		}
	}
	for i, c := range old {
		num := i + 1
		for _, ins := range before[num] {
			add(ins)
		}
		if repl, ok := replaced[num]; ok {
			add(repl)
			continue
		}
		out = append(out, c)
		origin = append(origin, i)
	}
	for _, app := range appended {
		add(app)
	}
	if len(out) == 0 {
		return nil, nil, fmt.Errorf("%w: the patch deletes every chunk — use delete_knowledge to remove a document", ErrInvalidEdit)
	}
	return out, origin, nil
}

// Patch applies edits to a document's stored chunks. An empty meta.Title and a
// nil meta.ContentType keep the stored ones. Without meta.GraphExtractionProvided the
// document's entities and relations stay as they are. Unchanged chunks keep their
// vectors (see replaceChunks); only new or changed passages are embedded again.
func (s *Service) Patch(ctx context.Context, claimsJSON, docID string, meta Meta, edits []ChunkEdit) (Result, error) {
	if len(edits) == 0 {
		return Result{}, fmt.Errorf("%w: no edits given", ErrInvalidEdit)
	}
	return s.updateChunks(ctx, claimsJSON, docID, meta, "", nil, edits, "patch", map[string]any{"edits": len(edits)})
}

// patchedChunks reads the stored chunks of docID inside the caller's locked update
// transaction, applies edits and validates the result like any caller-supplied split.
// It returns the new text and chunks.
func (s *Service) patchedChunks(ctx context.Context, tx pgx.Tx, docID string, oldText *string, edits []ChunkEdit) (string, []string, error) {
	rows, err := tx.Query(ctx, `
		select content from public.document_chunks
		where document_id = $1::uuid order by chunk_index
	`, docID)
	if err != nil {
		return "", nil, fmt.Errorf("read chunks: %w", err)
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", nil, fmt.Errorf("read chunks: %w", err)
	}
	// Chunk numbers only mean something if the chunks are the text, cut without
	// overlap — the rule every agent-written split follows (chunk.ValidateChunks).
	if oldText == nil || len(old) == 0 || strings.Join(old, "") != strings.TrimSpace(*oldText) {
		return "", nil, ErrNotPatchable
	}
	next, origin, err := applyEdits(old, edits)
	if err != nil {
		return "", nil, err
	}
	text, next := chunk.Assemble(lineBreaksBetween(next, origin))
	if err := chunk.ValidateChunks(text, next, s.maxChunkChars); err != nil {
		return "", nil, fmt.Errorf("%w: %s", ErrInvalidChunks, err)
	}
	if len(next) > MaxChunks {
		return "", nil, ErrTooManyChunks
	}
	return text, next, nil
}

// lineBreaksBetween ends a chunk with a line break where it meets a passage the
// patch brought in: the stored last chunk lost its trailing break when it was stored
// (chunk.Assemble trims the end of the text), and an agent naturally sends a
// replacement passage without one; either would glue the next passage onto the line
// before ("…im Herbst.# Störung"). Two stored chunks that stay neighbours are left
// exactly as they are, even when they meet mid-line: the patch did not touch them.
// origin[i] is the stored index chunks[i] is unchanged from, or -1 (applyEdits).
func lineBreaksBetween(chunks []string, origin []int) []string {
	out := append([]string(nil), chunks...)
	for i := 0; i < len(out)-1; i++ {
		if origin[i] >= 0 && origin[i+1] == origin[i]+1 {
			continue
		}
		if !strings.HasSuffix(out[i], "\n") {
			out[i] += "\n"
		}
	}
	return out
}

// replaceChunks swaps the stored chunks of docID for chunks in one statement. A new
// chunk with the text of an old one takes over the old vector (the vector depends on
// nothing but that text; white space at its edges carries no meaning — a chunk that was
// last and gains a line break when something is appended stays the same passage), so
// the index queue embeds only the chunks that are really new; the others are
// searchable by meaning without a gap.
func replaceChunks(ctx context.Context, tx pgx.Tx, docID string, chunks []string) error {
	if _, err := tx.Exec(ctx, `
		with old as (
			delete from public.document_chunks where document_id = $1::uuid
			returning content, embedding
		), reuse as (
			select distinct on (k) btrim(content, E' \t\r\n') as k, embedding
			from old where embedding is not null
			order by k
		)
		insert into public.document_chunks (document_id, chunk_index, content, embedding)
		select $1::uuid, (t.n - 1)::int, t.content, r.embedding
		from unnest($2::text[]) with ordinality as t(content, n)
		left join reuse r on r.k = btrim(t.content, E' \t\r\n')
	`, docID, chunks); err != nil {
		return fmt.Errorf("replace chunks: %w", err)
	}
	return nil
}
