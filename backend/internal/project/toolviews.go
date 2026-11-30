package project

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// SeenTools stores current as the tools the caller's account was last told about
// and returns what it knew before; known is false on the first call. One statement,
// so two agents of the same account briefing at once each get a consistent answer.
func SeenTools(ctx context.Context, database *db.DB, claimsJSON string, current []string, version string) (before []string, known bool, err error) {
	err = database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var old []string
		var had bool
		qerr := tx.QueryRow(ctx, `
			with old as (select tools from public.agent_tool_views where user_id = auth.uid()),
			up as (
				insert into public.agent_tool_views (user_id, tools, version, seen_at)
				values (auth.uid(), $1, $2, now())
				on conflict (user_id) do update set tools = excluded.tools, version = excluded.version, seen_at = now()
			)
			select (select tools from old), exists (select 1 from old)`, current, version).Scan(&old, &had)
		before, known = old, had
		return qerr
	})
	return before, known, err
}
