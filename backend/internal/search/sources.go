package search

import (
	"context"
	"sort"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// addSources gives every hit its book and printed pages, in the caller's
// transaction: one query for the books, one for the chunks that carry page markers
// (only those can move the page), whatever the number of hits.
func addSources(ctx context.Context, tx pgx.Tx, results []Result) error {
	if len(results) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, r := range results {
		if !seen[r.DocumentID] {
			seen[r.DocumentID] = true
			ids = append(ids, r.DocumentID)
		}
	}
	books := map[string]source.Book{}
	rows, err := tx.Query(ctx, `select id::text, book_title, book_edition from public.documents
		where id = any($1::uuid[]) and book_title is not null`, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var b source.Book
		if err := rows.Scan(&id, &b.Title, &b.Edition); err != nil {
			rows.Close()
			return err
		}
		books[id] = b
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	type marked struct {
		index int
		text  string
	}
	withMarkers := map[string][]marked{}
	rows, err = tx.Query(ctx, `select document_id::text, chunk_index, content from public.document_chunks
		where document_id = any($1::uuid[]) and content ~* $2`, ids, source.PostgresPattern)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var m marked
		if err := rows.Scan(&id, &m.index, &m.text); err != nil {
			rows.Close()
			return err
		}
		withMarkers[id] = append(withMarkers[id], m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, ms := range withMarkers {
		sort.Slice(ms, func(i, j int) bool { return ms[i].index < ms[j].index })
	}

	for i := range results {
		r := &results[i]
		var ref source.Ref
		if b, ok := books[r.DocumentID]; ok {
			ref.Book, ref.Edition = b.Title, b.Edition
		}
		carry := 0
		for _, m := range withMarkers[r.DocumentID] {
			if m.index >= r.ChunkIndex {
				break
			}
			if p := source.LastPage(m.text); p != 0 {
				carry = p
			}
		}
		ref.PageFrom, ref.PageTo = source.Pages(carry, r.Content)
		if !ref.Empty() {
			r.Source = &ref
		}
	}
	return nil
}
