package httpapi

import (
	"log/slog"
	"net/http"
	"strconv"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// documentsExpiringDefaultDays / documentsExpiringMaxDays mirror
// mcp.expiringDefaultDays/expiringMaxDays — kept
// as this package's own constants rather than an import, same reasoning as
// internal/mcp's own copies of shared limits elsewhere in this codebase.
const (
	documentsExpiringDefaultDays = 30
	documentsExpiringMaxDays     = 365
)

// documentsExpiringHandler is the REST counterpart to the MCP
// expiring_knowledge tool: documents whose valid_until falls within `days`
// (query param, default/max as above), scoped to what the caller may see
// (documents_read RLS) — same underlying query as the MCP tool
// (mcpExpiryAdapter), so behavior cannot drift between the two entry points.
func documentsExpiringHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	adapter := mcpExpiryAdapter{db: database}
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		days := documentsExpiringDefaultDays
		if raw := r.URL.Query().Get("days"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				writeError(w, http.StatusBadRequest, errDaysInvalid)
				return
			}
			days = n
		}
		if days > documentsExpiringMaxDays {
			days = documentsExpiringMaxDays
		}

		docs, err := adapter.ExpiringSoon(r.Context(), principal.ClaimsJSON, days)
		if err != nil {
			logger.Error("expiring documents lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": docs, "days": days})
	}
}
