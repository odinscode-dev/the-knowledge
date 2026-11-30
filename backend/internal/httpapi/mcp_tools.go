package httpapi

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/project"
)

// mcpRoleAdapter tells list_tools the caller's role, read under the caller's own
// RLS context.
type mcpRoleAdapter struct{ db *db.DB }

func (a mcpRoleAdapter) Role(ctx context.Context, claimsJSON string) (string, error) {
	var role *string
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select knowledge.user_role()`).Scan(&role)
	})
	if err != nil || role == nil {
		return "", err
	}
	return *role, nil
}

// mcpToolViewsAdapter lets project_brief name the tools added since an account's
// last brief.
type mcpToolViewsAdapter struct{ db *db.DB }

func (a mcpToolViewsAdapter) Seen(ctx context.Context, claimsJSON string, current []string, version string) ([]string, bool, error) {
	return project.SeenTools(ctx, a.db, claimsJSON, current, version)
}
