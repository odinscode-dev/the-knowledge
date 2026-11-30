package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// The trash. GET /api/v1/trash lists it (everything for an
// admin/supervisor, otherwise the caller's own documents), POST
// /api/v1/trash/{id}/restore takes a document out of it (its creator or an
// admin/supervisor), DELETE /api/v1/trash/{id} removes it for good (admin or
// supervisor). DELETE /api/v1/documents/{id} is what moves a document in.

func trashListHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		list, err := svc.ListTrash(r.Context(), principal.ClaimsJSON)
		if err != nil {
			logger.Error("list trash failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": list})
	}
}

func trashRestoreHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		err := svc.Restore(r.Context(), principal.ClaimsJSON, r.PathValue("id"))
		switch {
		case errors.Is(err, ingest.ErrNotInTrash):
			writeError(w, http.StatusNotFound, errNotInTrash)
		case err != nil:
			logger.Error("restore from trash failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func trashPurgeHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		err := svc.PurgeTrashed(r.Context(), principal.ClaimsJSON, r.PathValue("id"))
		switch {
		case errors.Is(err, ingest.ErrNotAdmin):
			writeError(w, http.StatusForbidden, errTrashPurgeForbidden)
		case errors.Is(err, ingest.ErrNotInTrash):
			writeError(w, http.StatusNotFound, errNotInTrash)
		case err != nil:
			logger.Error("purge from trash failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
