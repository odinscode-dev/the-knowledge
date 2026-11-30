package doclist

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// BookUse is one book named by visible documents.
type BookUse struct {
	Title     string `json:"title"`
	Edition   string `json:"edition"`
	Documents int    `json:"documents"`
}

// Books lists the books the documents the caller may see were taken from, under
// the caller's row-level security, most used first. Spellings that differ only
// in case count as one book (the first spelling wins).
func Books(ctx context.Context, database *db.DB, claimsJSON string) ([]BookUse, error) {
	out := []BookUse{}
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select min(book_title), min(book_edition), count(*)::int
			from public.documents where book_title is not null
			group by lower(book_title), lower(book_edition)
			order by count(*) desc, min(book_title) limit 500`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b BookUse
			if err := rows.Scan(&b.Title, &b.Edition, &b.Documents); err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	return out, err
}
