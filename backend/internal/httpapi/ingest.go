package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
	"github.com/odinscode-dev/the-knowledge/internal/extract"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// maxUploadBytes caps a JSON request body (text, metadata).
const maxUploadBytes = 32 << 20 // 32 MiB

// maxFileBytes caps one uploaded file. The same limit as an attachment, and it
// must stay at or below the storage service's FILE_SIZE_LIMIT
// (supabase/docker-compose.yml), which refuses a larger object.
const maxFileBytes = ingest.MaxAttachmentBytes

// ingestBody is the JSON shape for programmatic ingest (agents via REST, or the
// frontend). For a file upload, multipart/form-data is used instead.
type ingestBody struct {
	Title              string     `json:"title"`
	Text               string     `json:"text"`
	ContentType        string     `json:"content_type"`
	Valid              *bool      `json:"valid"`
	ValidFrom          *time.Time `json:"valid_from"`
	ValidUntil         *time.Time `json:"valid_until"`
	HasPersonReference bool       `json:"has_person_reference"`
	CreatedByName      string     `json:"created_by_name"`
	// Departments to file the document under (id or name), resolved and assigned
	// in the same transaction as the insert.
	// Empty/omitted files it under `public`, unchanged.
	Departments []string `json:"departments"`
	// Entities/Relations, like add_knowledge's, are an optional caller-supplied
	// GraphRAG extraction — the same mechanism, now also available on file
	// uploads (a PDF/DOCX/etc. never reaches the MCP add_knowledge tool, since
	// that only takes text, so without this a file upload's content could
	// never enter the graph without a server-side ANTHROPIC_API_KEY).
	Entities  []graph.RawEntity   `json:"entities"`
	Relations []graph.RawRelation `json:"relations"`
	// ApproveNow: admin/supervisor only; true files the document as approved at
	// once, false as a draft awaiting approval.
	ApproveNow *bool `json:"approve_now"`
}

// ingestHandler accepts a document — a JSON body (text, indexed as usual) or a
// multipart file upload (stored and previewed
// only, never automatically extracted/chunked/indexed — see the isUpload
// branch below) — and runs the ingest pipeline under the caller's RLS
// context. A new document is filed under the departments the caller
// named; it needs at least one.
func ingestHandler(svc *ingest.Service, extractor *extract.Extractor, database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var (
			meta        ingest.Meta
			contentType string
			filename    string
			data        []byte
			isUpload    bool
			err         error
		)

		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			limitBody(w, r, maxFileBytes+multipartSlack)
			meta, contentType, filename, data, err = readMultipart(r)
			isUpload = true
		} else {
			limitBody(w, r, maxUploadBytes)
			meta, contentType, data, err = readJSON(r)
		}
		if err != nil {
			writeFailure(w, failureStatus(err, http.StatusBadRequest), err)
			return
		}
		if meta.Title == "" {
			writeError(w, http.StatusBadRequest, errTitleRequired)
			return
		}

		var text string
		var file *ingest.File
		if isUpload {
			// a browser upload has no agent behind it
			// to decide chunk boundaries, and chunking is no longer this
			// server's own decision to make (see internal/chunk.Split's doc
			// comment) — so this path no longer even tries. The file is still
			// stored byte-for-byte and previewed (DOCX/XLSX/PPTX -> PDF,
			// internal/convert, which works on the raw bytes and does not need
			// extracted text) exactly as before; it simply is not searchable
			// until an agent reads it and calls update_knowledge with its own
			// text/chunks. Running extraction here anyway (OCR, PDF/DOCX
			// parsing) would only burn CPU on a result nothing uses.
			file = &ingest.File{ContentType: contentType, Filename: filename, Data: data}
		} else {
			var err error
			text, err = extractor.Text(r.Context(), contentType, data)
			switch {
			case errors.Is(err, extract.ErrUnsupported):
				writeErrorText(w, http.StatusUnsupportedMediaType, errExtractUnsupported, err.Error())
				return
			case errors.Is(err, extract.ErrNotText):
				writeErrorText(w, http.StatusBadRequest, errExtractNotText, err.Error())
				return
			case err != nil:
				logger.Error("extraction failed", "err", err)
				writeError(w, http.StatusInternalServerError, errInternal)
				return
			}
		}

		// nil: this REST path (frontend upload, or a non-MCP caller) has no
		// chunk split of its own to give — falls back to the algorithm
		// (add_knowledge/update_knowledge over MCP
		// require an explicit split instead). For isUpload, text is always ""
		// above, so this yields zero chunks regardless.
		res, err := svc.Ingest(r.Context(), principal.ClaimsJSON, meta, text, nil, file)
		if err != nil {
			writeIngestError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusCreated, res)
	}
}

func readJSON(r *http.Request) (ingest.Meta, string, []byte, error) {
	var body ingestBody
	dec := json.NewDecoder(io.LimitReader(r.Body, maxUploadBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		if isBodyTooLarge(err) {
			return ingest.Meta{}, "", nil, newError(errUploadTooLarge, errParams{"max": maxUploadBytes >> 20})
		}
		return ingest.Meta{}, "", nil, newError(errInvalidJSON)
	}
	contentType := body.ContentType
	if contentType == "" {
		contentType = "text/plain"
	}
	// Only persist a logical content type when the caller actually declared
	// one — the "text/plain" default above is just for extraction routing,
	// not a claim worth recording on the document.
	var declaredContentType *string
	if body.ContentType != "" {
		declaredContentType = &body.ContentType
	}
	return ingest.Meta{
		Title:              body.Title,
		Valid:              body.Valid,
		ValidFrom:          body.ValidFrom,
		ValidUntil:         body.ValidUntil,
		HasPersonReference: body.HasPersonReference,
		CreatedByName:      body.CreatedByName,
		ContentType:        declaredContentType,
		Departments:        body.Departments,
		GraphEntities:      body.Entities,
		GraphRelations:     body.Relations,
		ApproveNow:         body.ApproveNow,
		// See documentUpdateHandler's identical comment: REST has no mandatory
		// entities/relations rule — inferred from
		// presence the same way it always was.
		GraphExtractionProvided: len(body.Entities) > 0 || len(body.Relations) > 0,
	}, contentType, []byte(body.Text), nil
}

func readMultipart(r *http.Request) (ingest.Meta, string, string, []byte, error) {
	if err := r.ParseMultipartForm(multipartMemory); err != nil {
		if isBodyTooLarge(err) {
			return ingest.Meta{}, "", "", nil, newError(errUploadTooLarge, errParams{"max": maxFileBytes >> 20})
		}
		return ingest.Meta{}, "", "", nil, newError(errMultipartInvalid)
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return ingest.Meta{}, "", "", nil, newError(errFileFieldMissing)
	}
	defer file.Close()

	// One byte past the limit tells an oversized file from one of exactly the
	// limit; a plain LimitReader would store it cut off as if it were whole.
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return ingest.Meta{}, "", "", nil, newError(errFileUnreadable)
	}
	if len(data) > maxFileBytes {
		return ingest.Meta{}, "", "", nil, newError(errUploadTooLarge, errParams{"max": maxFileBytes >> 20})
	}
	contentType := header.Header.Get("Content-Type")

	title := r.FormValue("title")
	if title == "" {
		title = header.Filename
	}
	meta := ingest.Meta{
		Title:              title,
		HasPersonReference: r.FormValue("has_person_reference") == "true",
		CreatedByName:      r.FormValue("created_by_name"),
		// One repeated `departments` form field per department (id or name);
		// empty/absent is refused (ErrDepartmentRequired). Blanks are dropped by
		// the ingest service.
		Departments: r.Form["departments"],
	}
	// entities/relations: same optional caller-supplied GraphRAG extraction as
	// add_knowledge, JSON-encoded because multipart form values are strings —
	// e.g. a caller who read the uploaded PDF's text can extract entities from
	// it and attach them to this same upload.
	if raw := strings.TrimSpace(r.FormValue("entities")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &meta.GraphEntities); err != nil {
			return ingest.Meta{}, "", "", nil, newError(errEntitiesInvalid)
		}
	}
	if raw := strings.TrimSpace(r.FormValue("relations")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &meta.GraphRelations); err != nil {
			return ingest.Meta{}, "", "", nil, newError(errRelationsInvalid)
		}
	}
	meta.GraphExtractionProvided = len(meta.GraphEntities) > 0 || len(meta.GraphRelations) > 0
	switch strings.TrimSpace(r.FormValue("approve_now")) {
	case "true":
		yes := true
		meta.ApproveNow = &yes
	case "false":
		no := false
		meta.ApproveNow = &no
	}
	return meta, contentType, header.Filename, data, nil
}

// writeIngestError answers a failed ingest.Service.Ingest with the matching refusal.
func writeIngestError(w http.ResponseWriter, logger *slog.Logger, err error) {
	var unknownDept ingest.UnknownDepartmentError
	switch {
	case errors.As(err, &unknownDept):
		writeError(w, http.StatusBadRequest, errUnknownDepartment, errParams{"ref": unknownDept.Ref})
	case errors.Is(err, ingest.ErrDepartmentRequired):
		writeError(w, http.StatusBadRequest, errDepartmentRequired)
	case errors.Is(err, ingest.ErrNoDepartments):
		writeError(w, http.StatusConflict, errNoDepartments)
	case errors.Is(err, ingest.ErrEmpty):
		writeError(w, http.StatusBadRequest, errNoContentToIngest)
	case errors.Is(err, ingest.ErrApproveNowForbidden):
		writeError(w, http.StatusForbidden, errApproveNowForbidden)
	case errors.Is(err, ingest.ErrForbidden):
		writeError(w, http.StatusForbidden, errDocumentCreateForbidden)
	case errors.Is(err, ingest.ErrChunkTooLarge):
		writeErrorText(w, http.StatusUnprocessableEntity, errChunkTooLarge, err.Error())
	case errors.Is(err, ingest.ErrInvalidChunks):
		writeError(w, http.StatusUnprocessableEntity, errChunksInvalid, errParams{"detail": strings.TrimPrefix(err.Error(), ingest.ErrInvalidChunks.Error()+": ")})
	case errors.Is(err, docvalidity.ErrRange):
		writeError(w, http.StatusUnprocessableEntity, errValidityRangeInvalid)
	case err != nil:
		logger.Error("ingest failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
	}
}
