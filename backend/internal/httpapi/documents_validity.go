package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// validityBody is the JSON body for PUT /api/v1/documents/{id}/validity.
// A field left out stays as it is; valid_from / valid_until set to null are
// removed. reason is optional and goes to the audit trail.
type validityBody struct {
	Valid      *bool            `json:"valid"`
	ValidFrom  docvalidity.Date `json:"valid_from"`
	ValidUntil docvalidity.Date `json:"valid_until"`
	Reason     string           `json:"reason"`
}

// documentValidityHandler changes a document's validity: invalidate it or put
// it back in force, and move or remove its dates. Kept apart from PUT
// /documents/{id} on purpose — a text update must never change the validity
// on the side, and a validity change is no new version.
func documentValidityHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var body validityBody
		dec := json.NewDecoder(io.LimitReader(r.Body, maxUploadBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			var dateErr docvalidity.DateError
			if errors.As(err, &dateErr) {
				writeError(w, http.StatusBadRequest, errValidityDateInvalid, errParams{"detail": dateErr.Error()})
				return
			}
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}

		res, err := svc.SetValidity(r.Context(), principal.ClaimsJSON, r.PathValue("id"), docvalidity.Change{
			Valid: body.Valid, From: body.ValidFrom, Until: body.ValidUntil, Reason: body.Reason,
		})
		switch {
		case errors.Is(err, docvalidity.ErrEmptyChange):
			writeError(w, http.StatusBadRequest, errValidityChangeEmpty)
		case errors.Is(err, docvalidity.ErrReasonTooLong):
			writeError(w, http.StatusBadRequest, errValidityReasonTooLong, errParams{"max": docvalidity.MaxReasonRunes})
		case errors.Is(err, docvalidity.ErrRange):
			writeError(w, http.StatusUnprocessableEntity, errValidityRangeInvalid)
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
		case errors.Is(err, ingest.ErrNotOwner):
			writeError(w, http.StatusForbidden, errValidityForbidden)
		case err != nil:
			logger.Error("set validity failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			writeJSON(w, http.StatusOK, res)
		}
	}
}
