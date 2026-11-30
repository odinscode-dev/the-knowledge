package httpapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
)

// documentFileHandler streams a document's original file back to the caller.
// Visibility is decided by the SAME documents RLS as search/ingest (a lookup
// under the caller's own RLS context): if the row is not visible, or has no
// stored file, this answers 404 either way — never leaking which case it was.
// This is the download path; the frontend additionally decides, from the
// content type, whether to also offer an inline preview (see the
// document viewer) rather than risk showing a
// format the browser cannot render faithfully.
func documentFileHandler(database *db.DB, files *storage.Client, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		if docID == "" {
			writeError(w, http.StatusBadRequest, errDocumentIDRequired)
			return
		}

		var (
			storagePath *string
			contentType *string
			filename    *string
		)
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				select storage_path, storage_content_type, storage_filename
				from public.documents
				where id = $1::uuid
			`, docID).Scan(&storagePath, &contentType, &filename)
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			writeError(w, http.StatusNotFound, errDocumentNotFound)
			return
		case err != nil:
			logger.Error("document lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		case storagePath == nil:
			writeError(w, http.StatusNotFound, errFileNotStored)
			return
		}

		body, err := files.Get(r.Context(), *storagePath)
		if errors.Is(err, storage.ErrNotFound) {
			logger.Error("document row references a missing storage object", "document_id", docID)
			writeError(w, http.StatusNotFound, errDocumentNotFound)
			return
		}
		if err != nil {
			logger.Error("file download failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer body.Close()

		setStoredFileHeaders(w, contentType, filename)
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, body); err != nil {
			logger.Error("file stream interrupted", "err", err)
		}
	}
}

// documentAttachmentFileHandler streams one of a document's attachments back to
// the caller. Same shape as documentFileHandler: the
// lookup runs under the caller's own RLS on public.document_attachments (whose
// policies key off the parent document's visibility), so an attachment the
// caller may not see — or one that does not belong to the document in the path —
// is a 404 either way, never a leak. The attachmentId is scoped to the document
// id in the path so a valid attachment id cannot be fetched through an unrelated
// document the caller happens to see.
func documentAttachmentFileHandler(database *db.DB, files *storage.Client, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		attachmentID := r.PathValue("attachmentId")
		if docID == "" || attachmentID == "" {
			writeError(w, http.StatusBadRequest, errDocumentAndAttachmentReq)
			return
		}

		var (
			storagePath string
			contentType *string
			filename    *string
		)
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				select storage_path, content_type, filename
				from public.document_attachments
				where id = $1::uuid and document_id = $2::uuid
			`, attachmentID, docID).Scan(&storagePath, &contentType, &filename)
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			writeError(w, http.StatusNotFound, errAttachmentNotFound)
			return
		case err != nil:
			logger.Error("attachment lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		body, err := files.Get(r.Context(), storagePath)
		if errors.Is(err, storage.ErrNotFound) {
			logger.Error("attachment row references a missing storage object", "attachment_id", attachmentID)
			writeError(w, http.StatusNotFound, errAttachmentNotFound)
			return
		}
		if err != nil {
			logger.Error("attachment download failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer body.Close()

		setStoredFileHeaders(w, contentType, filename)
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, body); err != nil {
			logger.Error("attachment stream interrupted", "err", err)
		}
	}
}

// documentPreviewHandler streams a document's RENDERED PDF preview — for a
// DOCX/XLSX/PPTX original the browser cannot show on its own (internal/convert,
// created at ingest time). Same RLS lookup and 404-either-way shape as
// documentFileHandler; always Content-Type: application/pdf, always inline
// (a preview is, by construction, always a valid PDF). The ORIGINAL file is
// still what downloads return — this endpoint is preview-only, never a
// substitute for it.
func documentPreviewHandler(database *db.DB, files *storage.Client, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		if docID == "" {
			writeError(w, http.StatusBadRequest, errDocumentIDRequired)
			return
		}

		var previewPath *string
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				select storage_preview_path from public.documents where id = $1::uuid
			`, docID).Scan(&previewPath)
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			writeError(w, http.StatusNotFound, errDocumentNotFound)
			return
		case err != nil:
			logger.Error("document lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		case previewPath == nil:
			writeError(w, http.StatusNotFound, errPreviewUnavailable)
			return
		}

		body, err := files.Get(r.Context(), *previewPath)
		if errors.Is(err, storage.ErrNotFound) {
			logger.Error("document row references a missing preview object", "document_id", docID)
			writeError(w, http.StatusNotFound, errDocumentNotFound)
			return
		}
		if err != nil {
			logger.Error("preview download failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer body.Close()

		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", pdfCSP)
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, body); err != nil {
			logger.Error("preview stream interrupted", "err", err)
		}
	}
}

// isInlineSafe reports whether this content type may be shown inline from the
// app's own origin. The content type of a stored file is whatever the uploader
// claimed, so this is an allowlist of types that cannot execute script: PDF
// (rendered by the viewer), plain text and markdown. Everything else —
// text/html and other active content, DOCX/XLSX/PPTX and any other binary
// format — is served as an attachment. text/* as a whole is NOT safe: an
// uploaded text/html would run in the app's origin with the viewer's session.
func isInlineSafe(contentType string) bool {
	media := contentType
	if i := strings.IndexByte(media, ';'); i >= 0 {
		media = media[:i]
	}
	media = strings.ToLower(strings.TrimSpace(media))
	return media == "application/pdf" || media == "text/plain" || media == "text/markdown"
}

// CSP for stored files. A PDF is drawn by the browser's viewer, which a
// sandbox or default-src 'none' policy would break, so it only gets the
// framing rule; everything else may not run script or load anything at all.
const (
	pdfCSP  = "frame-ancestors 'self'"
	fileCSP = "sandbox; default-src 'none'; frame-ancestors 'self'"
)

// setStoredFileHeaders sets the headers for streaming a stored file (original
// or attachment) back to the caller: the stored content type, inline vs
// attachment by isInlineSafe, the sanitized filename, and the headers that keep
// the browser from sniffing or executing the bytes.
func setStoredFileHeaders(w http.ResponseWriter, contentType, filename *string) {
	disposition := "attachment"
	csp := fileCSP
	if contentType != nil && *contentType != "" {
		w.Header().Set("Content-Type", *contentType)
		if isInlineSafe(*contentType) {
			disposition = "inline"
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(*contentType)), "application/pdf") {
			csp = pdfCSP
		}
	}
	if filename != nil && *filename != "" {
		disposition += `; filename="` + sanitizeHeaderValue(*filename) + `"`
	}
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", csp)
}

// sanitizeHeaderValue strips characters that would break out of the quoted
// Content-Disposition filename parameter (a stored filename is user input).
func sanitizeHeaderValue(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r == '"' || r == '\r' || r == '\n' {
			continue
		}
		out = append(out, r)
	}
	return string(out)
}
