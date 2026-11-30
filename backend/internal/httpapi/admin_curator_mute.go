package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// curatorMuteBody is an admin's decision to accept a finding for a while.
type curatorMuteBody struct {
	Kind       string    `json:"kind"`
	DocumentID string    `json:"document_id"`
	Reason     string    `json:"reason"`
	Until      time.Time `json:"until"`
}

// curatorMuteHandler answers POST /api/v1/admin/curator/mutes — admin only. It stores the
// mute (replacing one for the same finding) and the audit event in one transaction; the event
// is filed under the document, so the document's history shows that a finding was accepted.
func curatorMuteHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		var body curatorMuteBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<14))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		if !uuidPattern.MatchString(body.DocumentID) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}
		req, err := curator.MuteRequest{
			Kind: curator.Kind(body.Kind), DocumentID: body.DocumentID, Reason: body.Reason, Until: body.Until,
		}.Validate(time.Now())
		if err != nil {
			writeError(w, http.StatusBadRequest, errCuratorMuteInvalid, errParams{"reason": err.Error()})
			return
		}
		err = poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			if err := curator.MuteIn(r.Context(), tx, req, principal.UserID); err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "document", req.DocumentID, "curator_mute", map[string]any{
				"kind": string(req.Kind), "reason": req.Reason, "until": req.Until.UTC().Format(time.RFC3339),
			})
		})
		switch {
		case errors.Is(err, curator.ErrNoDocument):
			writeError(w, http.StatusNotFound, errDocumentNotFound)
		case err != nil:
			logger.Error("curator mute failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// curatorUnmuteHandler answers DELETE /api/v1/admin/curator/mutes/{kind}/{documentId} — admin
// only, audited like the mute.
func curatorUnmuteHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		kind, docID := curator.Kind(r.PathValue("kind")), r.PathValue("documentId")
		if !uuidPattern.MatchString(docID) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}
		err := poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			m, err := curator.UnmuteIn(r.Context(), tx, kind, docID)
			if err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "document", docID, "curator_unmute", map[string]any{
				"kind": string(m.Kind), "reason": m.Reason, "until": m.Until.UTC().Format(time.RFC3339),
			})
		})
		switch {
		case errors.Is(err, curator.ErrNoMute):
			writeError(w, http.StatusNotFound, errCuratorMuteNotFound)
		case err != nil:
			logger.Error("curator unmute failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
