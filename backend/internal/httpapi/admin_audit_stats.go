package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/odinscode-dev/the-knowledge/internal/auditstats"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// auditStatsHandler serves GET /api/v1/admin/audit-stats?days=30 — admin or supervisor.
// Aggregate counts for the dashboard charts; the
// events themselves stay behind /api/v1/admin/audit.
func auditStatsHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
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
		days, ok := boundedIntParam(w, r, "days", searchStatsDaysDefault, searchStatsDaysMax)
		if !ok {
			return
		}
		stats, err := auditstats.Summary(r.Context(), database, days)
		if err != nil {
			logger.Error("audit stats failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, stats)
	}
}
