package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Why an audit row has no change to show. The interface translates these
// (admin.audit.change.unavailable.<reason>).
const (
	changeUnsupported  = "unsupported"
	changeDocumentGone = "document_gone"
	changeNoRecord     = "no_change_recorded"
)

type auditChangeResponse struct {
	Available bool           `json:"available"`
	Reason    string         `json:"reason,omitempty"`
	Action    string         `json:"action"`
	Change    *ingest.Change `json:"change,omitempty"`
}

// auditChangeHandler serves GET /api/v1/admin/audit/{id}/change — admin or supervisor:
// what the audited write did to its document, before and after. It shows
// content, which the audit list does not; an admin may read every document
// anyway. The audit row itself is read through the privileged pool (the table
// admits no other role), the document's versions under the caller's own RLS
// context like every other read of them.
func auditChangeHandler(database *db.DB, svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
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

		id := r.PathValue("id")
		if !uuidPattern.MatchString(id) {
			writeError(w, http.StatusNotFound, errAuditEventNotFound)
			return
		}
		var (
			occurredAt                   time.Time
			targetType, targetID, action string
			detailRaw                    []byte
		)
		err = database.Pool().QueryRow(r.Context(), `
			select occurred_at, target_type, coalesce(target_id::text, ''), action, detail
			from audit.event where id = $1::uuid
		`, id).Scan(&occurredAt, &targetType, &targetID, &action, &detailRaw)
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, errAuditEventNotFound)
			return
		}
		if err != nil {
			logger.Error("audit event read failed", "id", id, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		out := auditChangeResponse{Action: action}
		if targetType != "document" || targetID == "" || !(action == "create" || action == "update" || action == "patch" || action == "restore_version") {
			out.Reason = changeUnsupported
			writeJSON(w, http.StatusOK, out)
			return
		}

		archived := 0
		var detail map[string]any
		if json.Unmarshal(detailRaw, &detail) == nil {
			if n, ok := detail["archived_version"].(float64); ok && n >= 1 {
				archived = int(n)
			}
		}

		change, err := svc.ChangeOf(r.Context(), principal.ClaimsJSON, targetID, action, occurredAt, archived)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			out.Reason = changeDocumentGone
		case errors.Is(err, ingest.ErrNoChangeRecorded):
			out.Reason = changeNoRecord
		case err != nil:
			logger.Error("audit change failed", "id", id, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		default:
			out.Available, out.Change = true, &change
		}
		writeJSON(w, http.StatusOK, out)
	}
}
