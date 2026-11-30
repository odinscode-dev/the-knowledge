package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// documentApproveHandler approves a document that is not approved yet — admin/supervisor
// only (see approveDocument).
func documentApproveHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		_, err := approveDocument(r.Context(), database, principal.ClaimsJSON, r.PathValue("id"))
		switch {
		case errors.Is(err, errApprovalDenied):
			writeError(w, http.StatusForbidden, errApproveForbidden)
		case errors.Is(err, errNotPendingDoc):
			writeError(w, http.StatusNotFound, errDocumentNotPending)
		case err != nil:
			logger.Error("approve failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			writeJSON(w, http.StatusOK, map[string]any{"approved": true})
		}
	}
}

// updateBody is the JSON body for PUT /api/v1/documents/{id}. Same shape as
// the JSON ingest body, minus visibility (a document's departments are managed
// separately) and any file (a file upload can only be replaced by delete +
// re-upload).
//
// Chunks, when given, is the passage split to keep: concatenated in order they
// must equal Text exactly. The web interface edits a document passage by
// passage and sends them here, so a correction keeps the boundaries an agent
// chose by hand instead of having the algorithm cut the text anew.
// Without it the text is split by the algorithm, as before.
type updateBody struct {
	Title       string              `json:"title"`
	Text        string              `json:"text"`
	ContentType string              `json:"content_type"`
	Chunks      []string            `json:"chunks"`
	Entities    []graph.RawEntity   `json:"entities"`
	Relations   []graph.RawRelation `json:"relations"`
}

// documentUpdateHandler replaces a document's title/text/content_type (a full
// replace, not a merge) and, if given, its graph edges — the document's
// creator or an admin/supervisor only (ingest.Service.Update / RLS).
func documentUpdateHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")

		var body updateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, maxUploadBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		if body.Title == "" {
			writeError(w, http.StatusBadRequest, errTitleRequired)
			return
		}

		var contentType *string
		if body.ContentType != "" {
			contentType = &body.ContentType
		}
		meta := ingest.Meta{
			Title: body.Title, ContentType: contentType,
			GraphEntities:  body.Entities,
			GraphRelations: body.Relations,
			// REST is not (yet) subject to the MCP layer's mandatory
			// entities/relations rule — a human
			// can upload a document through the web UI with no extraction to
			// give at all, so presence can only be inferred the same way it
			// always was: non-empty means the caller actually supplied one.
			GraphExtractionProvided: len(body.Entities) > 0 || len(body.Relations) > 0,
		}

		// Nil chunks fall back to the algorithm.
		res, err := svc.Update(r.Context(), principal.ClaimsJSON, docID, meta, body.Text, body.Chunks)
		switch {
		case errors.Is(err, ingest.ErrInvalidChunks):
			writeError(w, http.StatusUnprocessableEntity, errChunksInvalid, errParams{"detail": strings.TrimPrefix(err.Error(), ingest.ErrInvalidChunks.Error()+": ")})
			return
		case errors.Is(err, ingest.ErrEmpty):
			writeError(w, http.StatusBadRequest, errNoContentToStore)
			return
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case errors.Is(err, ingest.ErrReadOnly):
			writeError(w, http.StatusConflict, errDocumentReadOnly)
			return
		case errors.Is(err, ingest.ErrNotOwner):
			writeError(w, http.StatusForbidden, errDocumentUpdateForbidden)
			return
		case errors.Is(err, ingest.ErrChunkTooLarge):
			writeErrorText(w, http.StatusUnprocessableEntity, errChunkTooLarge, err.Error())
			return
		case err != nil:
			logger.Error("update failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// documentDeleteHandler moves a document into the trash (restorable until it is
// removed for good) — the document's creator
// or an admin/supervisor only (ingest.Service.Trash).
func documentDeleteHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")

		err := svc.Trash(r.Context(), principal.ClaimsJSON, docID)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case errors.Is(err, ingest.ErrReadOnly):
			writeError(w, http.StatusConflict, errDocumentReadOnly)
			return
		case errors.Is(err, ingest.ErrNotOwner):
			writeError(w, http.StatusForbidden, errDocumentDeleteForbidden)
			return
		case err != nil:
			logger.Error("delete failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// documentAttachmentUploadHandler attaches a file to an existing document via
// multipart/form-data (field "file"), reusing the exact same
// ingest.Service.UploadAttachment as the MCP upload_attachment tool. It
// exists so a REST caller (curl, or anything that isn't an MCP agent) can
// hand over a file directly from disk, instead of the MCP tool's only option:
// base64-encoding the whole file into the JSON tool-call payload, which for
// an agent means relaying bytes it never needed to see through its own
// context just to pass them through unchanged.
// Same visibility/ownership rule as the MCP tool (can_access_document, then
// can_write_document via RLS's WITH CHECK) — the document's creator or an
// admin/supervisor.
func documentAttachmentUploadHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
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

		limitBody(w, r, ingest.MaxAttachmentBytes+multipartSlack)
		if err := r.ParseMultipartForm(multipartMemory); err != nil {
			if isBodyTooLarge(err) {
				writeError(w, http.StatusRequestEntityTooLarge, errAttachmentTooLarge, errParams{"max": ingest.MaxAttachmentBytes >> 20})
				return
			}
			writeError(w, http.StatusBadRequest, errMultipartInvalid)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, errFileFieldMissing)
			return
		}
		defer file.Close()

		// +1: read one byte past the limit so an oversized file is reported as
		// ErrTooLarge below rather than silently truncated to exactly the limit.
		data, err := io.ReadAll(io.LimitReader(file, ingest.MaxAttachmentBytes+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, errFileUnreadable)
			return
		}

		contentType := r.FormValue("content_type")
		if contentType == "" {
			contentType = header.Header.Get("Content-Type")
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		att, err := svc.UploadAttachment(r.Context(), principal.ClaimsJSON, docID, "", ingest.File{
			ContentType: contentType, Filename: header.Filename, Data: data,
		})
		switch {
		case errors.Is(err, ingest.ErrEmpty):
			writeError(w, http.StatusBadRequest, errNoContentToStore)
			return
		case errors.Is(err, ingest.ErrTooLarge):
			writeError(w, http.StatusUnprocessableEntity, errAttachmentTooLarge, errParams{"max": ingest.MaxAttachmentBytes >> 20})
			return
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case errors.Is(err, ingest.ErrReadOnly):
			writeError(w, http.StatusConflict, errDocumentReadOnly)
			return
		case errors.Is(err, ingest.ErrNotOwner):
			writeError(w, http.StatusForbidden, errDocumentAttachForbidden)
			return
		case err != nil:
			logger.Error("attachment upload failed", "document_id", docID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, att)
	}
}

// documentAttachmentsListHandler lists a document's attachments — the read
// counterpart to the upload handler and the MCP list_attachments tool, added so
// the web UI can show and link them at all (before
// this the REST layer had only the write path). Same visibility rule as every
// other read: ListAttachments looks the document up under the caller's RLS, so
// an id they cannot see is a 404, never a leak.
func documentAttachmentsListHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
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

		atts, err := svc.ListAttachments(r.Context(), principal.ClaimsJSON, docID)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case err != nil:
			logger.Error("attachment list failed", "document_id", docID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		// A nil slice marshals to JSON null; zero attachments is an ordinary
		// result the frontend iterates over, so hand back [] (see the Go
		// nil-slice note in usersListHandler).
		if atts == nil {
			atts = []ingest.Attachment{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"attachments": atts})
	}
}

// documentAttachmentDeleteHandler permanently deletes one attachment of a
// document — the REST counterpart to the MCP delete_attachment tool, for the
// attachments tab of a document's page. Same rule: the document's
// creator or an admin/supervisor. An attachment that does not belong to the
// document in the path is not found, whatever the caller may do elsewhere.
func documentAttachmentDeleteHandler(svc *ingest.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		attachmentID := r.PathValue("attachmentId")

		atts, err := svc.ListAttachments(r.Context(), principal.ClaimsJSON, docID)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case err != nil:
			logger.Error("attachment list failed", "document_id", docID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !slices.ContainsFunc(atts, func(a ingest.Attachment) bool { return a.ID == attachmentID }) {
			writeError(w, http.StatusNotFound, errAttachmentNotFound)
			return
		}

		err = svc.DeleteAttachment(r.Context(), principal.ClaimsJSON, attachmentID)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errAttachmentNotFound)
			return
		case errors.Is(err, ingest.ErrReadOnly):
			writeError(w, http.StatusConflict, errDocumentReadOnly)
			return
		case errors.Is(err, ingest.ErrNotOwner):
			writeError(w, http.StatusForbidden, errAttachmentDeleteForbidden)
			return
		case err != nil:
			logger.Error("attachment delete failed", "attachment_id", attachmentID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
