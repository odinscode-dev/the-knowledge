package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// maxRejectReasonRunes bounds the reason a rejection carries.
const maxRejectReasonRunes = 2000

// rejectBody is the JSON body for POST /api/v1/documents/{id}/reject.
type rejectBody struct {
	Reason string `json:"reason"`
}

// documentRejectHandler rejects a document that awaits approval — admin/
// supervisor only, like approving, and only with a reason. Nobody is addressed:
// the document is marked, its creator or an admin/supervisor revises it, and the
// revision puts it back to waiting (ingest.Update). The rejection is written to
// the audit log with its reason in the same transaction, so it is kept even
// after a revision clears the mark.
func documentRejectHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")

		var body rejectBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errRejectReasonRequired)
			return
		}
		_, err := rejectDocument(r.Context(), database, principal.ClaimsJSON, docID, body.Reason)
		switch {
		case errors.Is(err, errReasonBlank):
			writeError(w, http.StatusBadRequest, errRejectReasonRequired)
		case errors.Is(err, errReasonOverlong):
			writeError(w, http.StatusBadRequest, errRejectReasonTooLong, errParams{"max": maxRejectReasonRunes})
		case errors.Is(err, errApprovalDenied):
			writeError(w, http.StatusForbidden, errRejectForbidden)
		case errors.Is(err, errNotRejectableDoc):
			writeError(w, http.StatusNotFound, errDocumentNotRejectable)
		case err != nil:
			logger.Error("reject failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			writeJSON(w, http.StatusOK, map[string]any{"rejected": true})
		}
	}
}
