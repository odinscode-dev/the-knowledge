package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// parseVersionNumber reads the "{version}" path value as a positive int —
// shared by all three version handlers below.
func parseVersionNumber(r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("version"))
	return n, err == nil && n > 0
}

// documentVersionsHandler lists a document's archived versions (metadata
// only — see internal/ingest.Version) newest first. Visible to anyone who can
// see the document itself (documents_read / document_versions_read RLS), same
// as reading the document's current content.
func documentVersionsHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")

		versions, err := svc.ListVersions(r.Context(), principal.ClaimsJSON, docID)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case err != nil:
			logger.Error("list versions failed", "document_id", docID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		// Never edited is an ordinary answer the client iterates over: [] not null.
		if versions == nil {
			versions = []ingest.Version{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"document_id": docID, "versions": versions})
	}
}

// documentVersionHandler returns one archived version's full content
// (including its text — unlike the list endpoint above).
func documentVersionHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		versionNumber, ok := parseVersionNumber(r)
		if !ok {
			writeError(w, http.StatusBadRequest, errVersionNumberInvalid)
			return
		}

		v, err := svc.GetVersion(r.Context(), principal.ClaimsJSON, docID, versionNumber)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case errors.Is(err, ingest.ErrVersionNotFound):
			writeError(w, http.StatusNotFound, errVersionNotFound)
			return
		case err != nil:
			logger.Error("get version failed", "document_id", docID, "version", versionNumber, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

// documentVersionRestoreHandler re-applies an archived version as the
// document's new current state — the document's creator or an admin/
// supervisor only (ingest.Service.Update / RLS, via RestoreVersion).
func documentVersionRestoreHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		versionNumber, ok := parseVersionNumber(r)
		if !ok {
			writeError(w, http.StatusBadRequest, errVersionNumberInvalid)
			return
		}

		res, err := svc.RestoreVersion(r.Context(), principal.ClaimsJSON, docID, versionNumber)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case errors.Is(err, ingest.ErrVersionNotFound):
			writeError(w, http.StatusNotFound, errVersionNotFound)
			return
		case errors.Is(err, ingest.ErrReadOnly):
			writeError(w, http.StatusConflict, errDocumentReadOnly)
			return
		case errors.Is(err, ingest.ErrNotOwner):
			writeError(w, http.StatusForbidden, errDocumentRestoreForbidden)
			return
		case errors.Is(err, ingest.ErrEmpty):
			writeError(w, http.StatusBadRequest, errVersionNoText)
			return
		case errors.Is(err, ingest.ErrChunkTooLarge):
			writeErrorText(w, http.StatusUnprocessableEntity, errChunkTooLarge, err.Error())
			return
		case err != nil:
			logger.Error("restore version failed", "document_id", docID, "version", versionNumber, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// documentVersionsPurgeHandler serves DELETE /api/v1/documents/{id}/versions:
// permanently removes the document's archived versions — all of them, or with
// ?up_to=N those numbered N and below. Admin/supervisor only. The live
// document stays. Removing zero versions is not an error.
func documentVersionsPurgeHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var upTo *int
		if raw := r.URL.Query().Get("up_to"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				writeError(w, http.StatusBadRequest, errVersionNumberInvalid)
				return
			}
			upTo = &n
		}
		purgeVersions(w, r, svc, logger, nil, upTo, false)
	}
}

// documentVersionPurgeHandler serves DELETE /api/v1/documents/{id}/versions/{version}:
// permanently removes that one archived version. 404 when it does not exist.
func documentVersionPurgeHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		versionNumber, ok := parseVersionNumber(r)
		if !ok {
			writeError(w, http.StatusBadRequest, errVersionNumberInvalid)
			return
		}
		purgeVersions(w, r, svc, logger, &versionNumber, &versionNumber, true)
	}
}

// purgeVersions is the shared tail of the two purge handlers. mustExist makes a
// purge that removed nothing a 404 (single-version form).
func purgeVersions(w http.ResponseWriter, r *http.Request, svc *ingest.Service, logger *slog.Logger, from, to *int, mustExist bool) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		unauthorized(w)
		return
	}
	docID := r.PathValue("id")

	removed, err := svc.PurgeVersions(r.Context(), principal.ClaimsJSON, docID, from, to)
	switch {
	case errors.Is(err, ingest.ErrNotFound):
		writeError(w, http.StatusNotFound, errDocumentHidden)
		return
	case errors.Is(err, ingest.ErrPurgeForbidden):
		writeError(w, http.StatusForbidden, errVersionPurgeForbidden)
		return
	case err != nil:
		logger.Error("purge versions failed", "document_id", docID, "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
		return
	case mustExist && removed == 0:
		writeError(w, http.StatusNotFound, errVersionNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document_id": docID, "removed": removed})
}
