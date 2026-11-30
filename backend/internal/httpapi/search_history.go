// Self-service search history: the caller's own
// last 8 search terms, newest first, each with the hit count from when it was
// run. auth_admin.search_history has no RLS policy (deny-all to
// `authenticated`), same as auth_admin.mcp_tokens — every query here runs on
// the privileged pool, explicitly scoped to the caller's own user id.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// searchHistoryCapacity is the fixed FIFO size from the ticket — not
// configurable, per the explicit "no full history, ever" requirement.
const searchHistoryCapacity = 8

// searchHistoryEntry is one past search, as shown in the UI.
type searchHistoryEntry struct {
	ID         string    `json:"id"`
	Query      string    `json:"query"`
	HitCount   int       `json:"hit_count"`
	SearchedAt time.Time `json:"searched_at"`
}

// recordSearchHistory upserts one search into the caller's history and trims
// it back to searchHistoryCapacity. Called from searchHandler after a
// successful search; failures here are logged but never fail the search
// itself — history is a convenience, not the primary action.
//
// Repeating an identical query updates its existing row (new hit_count,
// bumped to now) instead of adding a second one, per the unique
// (supabase_user_id, query) constraint — see migration 0018's doc comment.
func recordSearchHistory(ctx context.Context, database *db.DB, logger *slog.Logger, userID, query string, hitCount int) {
	tx, err := database.Pool().Begin(ctx)
	if err != nil {
		logger.Error("search history record failed", "err", err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op once committed

	if _, err := tx.Exec(ctx, `
		insert into auth_admin.search_history (supabase_user_id, query, hit_count, searched_at)
		values ($1::uuid, $2, $3, now())
		on conflict (supabase_user_id, query)
			do update set hit_count = excluded.hit_count, searched_at = excluded.searched_at
	`, userID, query, hitCount); err != nil {
		logger.Error("search history record failed", "err", err)
		return
	}

	if _, err := tx.Exec(ctx, `
		delete from auth_admin.search_history
		where supabase_user_id = $1::uuid
		and id not in (
			select id from auth_admin.search_history
			where supabase_user_id = $1::uuid
			order by searched_at desc
			limit $2
		)
	`, userID, searchHistoryCapacity); err != nil {
		logger.Error("search history trim failed", "err", err)
		return
	}

	if err := tx.Commit(ctx); err != nil {
		logger.Error("search history record failed", "err", err)
	}
}

// searchHistoryListHandler lists the caller's own search history, newest
// first.
func searchHistoryListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		rows, err := database.Pool().Query(r.Context(), `
			select id::text, query, hit_count, searched_at
			from auth_admin.search_history
			where supabase_user_id = $1::uuid
			order by searched_at desc
			limit $2
		`, principal.UserID, searchHistoryCapacity)
		if err != nil {
			logger.Error("search history query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer rows.Close()

		entries := []searchHistoryEntry{}
		for rows.Next() {
			var e searchHistoryEntry
			if err := rows.Scan(&e.ID, &e.Query, &e.HitCount, &e.SearchedAt); err != nil {
				logger.Error("search history scan failed", "err", err)
				writeError(w, http.StatusInternalServerError, errInternal)
				return
			}
			entries = append(entries, e)
		}
		if err := rows.Err(); err != nil {
			logger.Error("search history query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"history": entries})
	}
}
