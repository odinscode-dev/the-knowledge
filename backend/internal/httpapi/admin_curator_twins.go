package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// curatorTwin is one pair of twin passages with their text, as far as the caller may read it.
type curatorTwin struct {
	curator.TwinPair
	TextA string `json:"text_a"`
	TextB string `json:"text_b"`
}

// curatorTwinsHandler answers GET /api/v1/admin/curator/twins?a=&b= — admin and supervisor:
// the passages two duplicate candidates share, side by side. The pairs come from the
// curator's own tables, the titles and texts are read under the caller's rights.
func curatorTwinsHandler(database *db.DB, svc *curator.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		canSee, err := callerCanSeeAll(r.Context(), database, principal.ClaimsJSON)
		if err != nil {
			logger.Error("admin check failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !canSee {
			writeError(w, http.StatusForbidden, errStaffOnly)
			return
		}
		a, b := r.URL.Query().Get("a"), r.URL.Query().Get("b")
		if !uuidPattern.MatchString(a) || !uuidPattern.MatchString(b) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}
		pairs, err := svc.TwinPairs(r.Context(), a, b)
		if err != nil {
			logger.Error("curator twin pairs failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		chunkIDs := make([]string, 0, 2*len(pairs))
		for _, p := range pairs {
			chunkIDs = append(chunkIDs, p.ChunkA, p.ChunkB)
		}
		texts := map[string]string{}
		titles, err := visibleTitles(r.Context(), database, principal.ClaimsJSON, []string{a, b})
		if err == nil && len(chunkIDs) > 0 {
			err = database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
				rows, err := tx.Query(r.Context(), `select id::text, content from public.document_chunks where id = any ($1::uuid[])`, chunkIDs)
				if err != nil {
					return err
				}
				defer rows.Close()
				for rows.Next() {
					var id, content string
					if err := rows.Scan(&id, &content); err != nil {
						return err
					}
					texts[id] = content
				}
				return rows.Err()
			})
		}
		if err != nil {
			logger.Error("curator twin texts failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		twins := make([]curatorTwin, 0, len(pairs))
		for _, p := range pairs {
			twins = append(twins, curatorTwin{TwinPair: p, TextA: texts[p.ChunkA], TextB: texts[p.ChunkB]})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"a":     map[string]string{"document_id": a, "title": titles[a]},
			"b":     map[string]string{"document_id": b, "title": titles[b]},
			"pairs": twins,
		})
	}
}
