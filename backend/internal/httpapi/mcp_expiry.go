// Expiring-knowledge lookup for MCP agents:
// wraps mcp.ExpiryChecker. Deliberately its own tiny query rather than a
// case in search.go — this lists documents, not chunks, and needs no
// embedding/full-text/RRF machinery at all, just documents_read RLS.
package httpapi

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// mcpExpiryAdapter implements mcp.ExpiryChecker.
type mcpExpiryAdapter struct {
	db *db.DB
}

// expiringSoonSQL finds currently-valid documents whose valid_until falls
// within the next $1 days — same documents_read RLS as every other read, so
// a caller only ever learns about what they may already see. A document
// already manually invalidated (valid = false) is excluded: it has already
// disappeared from search, so listing it as "about to expire" would be
// misleading, not helpful.
const expiringSoonSQL = `
select d.id::text, d.title, d.valid_until, d.created_by_name, d.approved_by_name
from public.documents d
where d.valid
  and d.valid_until is not null
  and d.valid_until >= now()
  and d.valid_until <= now() + make_interval(days => $1)
order by d.valid_until asc
`

func (a mcpExpiryAdapter) ExpiringSoon(ctx context.Context, claimsJSON string, days int) ([]mcp.ExpiringDocument, error) {
	docs := []mcp.ExpiringDocument{}
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, expiringSoonSQL, days)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d mcp.ExpiringDocument
			if err := rows.Scan(
				&d.DocumentID, &d.Title, &d.ValidUntil, &d.CreatedByName, &d.ApprovedByName,
			); err != nil {
				return err
			}
			docs = append(docs, d)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return docs, nil
}
