// Admin read of the search-term statistics. The
// counting and the queries live in internal/searchstats; this is the HTTP edge.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
)

const (
	searchStatsDaysDefault = 30
	searchStatsDaysMax     = 365
	searchStatsLimitDef    = 10
	searchStatsLimitMax    = 50
)

// recordSearchTerm counts one search through channel (searchstats.ChannelWeb or
// ChannelMCP). Best-effort like the search history: a failure is logged and
// never fails the search itself.
func recordSearchTerm(ctx context.Context, database *db.DB, logger *slog.Logger, channel, query string) {
	if err := searchstats.Record(ctx, database, channel, query); err != nil {
		logger.Error("search term record failed", "err", err)
	}
}

// searchStatsHandler serves GET /api/v1/admin/search-stats?days=30&limit=10 —
// admin or supervisor. days counts today plus the days before it. channel (web or mcp)
// limits the totals and the term list to one channel; the per-day counts and
// the per-channel totals always carry both.
func searchStatsHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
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
		limit, ok := boundedIntParam(w, r, "limit", searchStatsLimitDef, searchStatsLimitMax)
		if !ok {
			return
		}
		channel := r.URL.Query().Get("channel")
		if channel != "" && !searchstats.ValidChannel(channel) {
			writeError(w, http.StatusBadRequest, errSearchChannelInvalid)
			return
		}
		stats, err := searchstats.Summary(r.Context(), database, days, limit, channel)
		if err != nil {
			logger.Error("search stats failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, stats)
	}
}

// boundedIntParam reads an optional integer query parameter in 1..max. On a
// bad value it answers 400 itself and reports ok=false.
func boundedIntParam(w http.ResponseWriter, r *http.Request, name string, def, max int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > max {
		writeError(w, http.StatusBadRequest, errQueryParamRange, errParams{"name": name, "max": max})
		return 0, false
	}
	return n, true
}
