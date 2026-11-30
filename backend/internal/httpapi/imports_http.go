package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/scanimport"
	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// Scan import: the web interface uploads the files of one work, watches them
// being read, corrects pages and stores the result as a document. Agents use the MCP
// tools. Rights come from migration 0066 (owner only).

// maxImportBytes caps one import upload, all files together.
const maxImportBytes = 256 << 20

type importMeta struct {
	Title       string       `json:"title"`
	Book        *source.Book `json:"book"`
	FirstPage   int          `json:"first_page"`
	Departments []string     `json:"departments"`
}

func importCreateHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		limitBody(w, r, maxImportBytes+multipartSlack)
		mr, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, errImportInvalid, errParams{"reason": "expected a multipart upload with meta and files"})
			return
		}
		var ni scanimport.NewImport
		var total int64
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				writeError(w, http.StatusRequestEntityTooLarge, errUploadTooLarge, errParams{"max": maxImportBytes >> 20})
				return
			}
			switch part.FormName() {
			case "meta":
				var m importMeta
				if err := json.NewDecoder(io.LimitReader(part, 1<<20)).Decode(&m); err != nil {
					writeError(w, http.StatusBadRequest, errImportInvalid, errParams{"reason": "meta is not valid JSON"})
					return
				}
				ni.Title, ni.Book, ni.FirstPage, ni.Departments = m.Title, m.Book, m.FirstPage, m.Departments
			case "files":
				data, err := io.ReadAll(io.LimitReader(part, scanimport.MaxFileBytes+1))
				if err != nil {
					writeError(w, http.StatusRequestEntityTooLarge, errUploadTooLarge, errParams{"max": maxImportBytes >> 20})
					return
				}
				total += int64(len(data))
				ni.Files = append(ni.Files, scanimport.File{Name: part.FileName(), ContentType: part.Header.Get("Content-Type"), Data: data})
			}
			part.Close()
		}
		sm, err := svc.Create(r.Context(), p.ClaimsJSON, ni)
		if err != nil {
			writeImportError(w, logger, "create", err)
			return
		}
		logger.Info("scan import uploaded", "import_id", sm.ID, "files", len(ni.Files), "bytes", total)
		writeJSON(w, http.StatusCreated, sm)
	}
}

func importsListHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		list, err := svc.List(r.Context(), p.ClaimsJSON)
		if err != nil {
			writeImportError(w, logger, "list", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"imports": list, "accepted_types": scanimport.AcceptedTypes()})
	}
}

func importGetHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		d, err := svc.Get(r.Context(), p.ClaimsJSON, r.PathValue("id"))
		if err != nil {
			writeImportError(w, logger, "read", err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	}
}

func importConfigureHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		var c scanimport.Settings
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&c); err != nil {
			writeError(w, http.StatusBadRequest, errImportInvalid, errParams{"reason": "invalid JSON"})
			return
		}
		sm, err := svc.Configure(r.Context(), p.ClaimsJSON, r.PathValue("id"), c)
		if err != nil {
			writeImportError(w, logger, "configure", err)
			return
		}
		writeJSON(w, http.StatusOK, sm)
	}
}

func pagePosition(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		writeError(w, http.StatusNotFound, errImportNotFound)
		return 0, false
	}
	return n, true
}

func importImageHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		n, ok := pagePosition(w, r)
		if !ok {
			return
		}
		rc, ct, err := svc.Image(r.Context(), p.ClaimsJSON, r.PathValue("id"), n)
		if err != nil {
			writeImportError(w, logger, "image", err)
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.Copy(w, rc)
	}
}

func importPageHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		n, ok := pagePosition(w, r)
		if !ok {
			return
		}
		var c scanimport.PageChange
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&c); err != nil {
			writeError(w, http.StatusBadRequest, errImportInvalid, errParams{"reason": "invalid JSON"})
			return
		}
		page, err := svc.UpdatePage(r.Context(), p.ClaimsJSON, r.PathValue("id"), n, c)
		if err != nil {
			writeImportError(w, logger, "update page", err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	}
}

func importTextHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		text, _, err := svc.Text(r.Context(), p.ClaimsJSON, r.PathValue("id"))
		if err != nil {
			writeImportError(w, logger, "text", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"text": text})
	}
}

func importStoreHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		var body struct {
			Title       string   `json:"title"`
			Departments []string `json:"departments"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errImportInvalid, errParams{"reason": "invalid JSON"})
			return
		}
		res, err := svc.Store(r.Context(), p.ClaimsJSON, r.PathValue("id"), scanimport.Finish{Title: body.Title, Departments: body.Departments})
		if err != nil {
			if errors.Is(err, scanimport.ErrNotFound) || errors.Is(err, scanimport.ErrInvalid) || errors.Is(err, scanimport.ErrNotReady) {
				writeImportError(w, logger, "store", err)
				return
			}
			writeIngestError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusCreated, res)
	}
}

func importDeleteHandler(svc *scanimport.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		if err := svc.Delete(r.Context(), p.ClaimsJSON, r.PathValue("id")); err != nil {
			writeImportError(w, logger, "delete", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeImportError(w http.ResponseWriter, logger *slog.Logger, op string, err error) {
	switch {
	case errors.Is(err, scanimport.ErrNotFound):
		writeError(w, http.StatusNotFound, errImportNotFound)
	case errors.Is(err, scanimport.ErrNotReady):
		writeError(w, http.StatusConflict, errImportNotReady)
	case errors.Is(err, scanimport.ErrInvalid):
		writeError(w, http.StatusBadRequest, errImportInvalid, errParams{"reason": strings.TrimPrefix(err.Error(), scanimport.ErrInvalid.Error()+": ")})
	default:
		logger.Error("scan import "+op+" failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
	}
}

// mcpImportsAdapter implements mcp.ImportStore on internal/scanimport. The types share
// JSON shapes and are converted through JSON.
type mcpImportsAdapter struct {
	svc *scanimport.Service
}

func importErrForAgent(err error) error {
	var unknownDept ingest.UnknownDepartmentError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, scanimport.ErrNotFound):
		return mcp.ErrImportNotFound
	case errors.Is(err, scanimport.ErrNotReady):
		return mcp.ErrImportNotReady
	case errors.Is(err, scanimport.ErrInvalid):
		return mcp.SafeError{Msg: strings.TrimPrefix(err.Error(), scanimport.ErrInvalid.Error()+": ")}
	case errors.As(err, &unknownDept):
		return mcp.SafeError{Msg: unknownDept.Error()}
	case errors.Is(err, ingest.ErrDepartmentRequired):
		return mcp.SafeError{Msg: "a department is required: pass departments (see list_departments) and ask the user where the document belongs"}
	case errors.Is(err, ingest.ErrForbidden):
		return mcp.SafeError{Msg: "not allowed to create this document, or to file it under one of the given departments"}
	case errors.Is(err, ingest.ErrChunkTooLarge), errors.Is(err, ingest.ErrInvalidChunks):
		return mcp.SafeError{Msg: err.Error() + " — split the text read_import returns with assembled=true"}
	}
	return err
}

func (a mcpImportsAdapter) ListImports(ctx context.Context, claimsJSON string) ([]mcp.ImportSummary, error) {
	list, err := a.svc.List(ctx, claimsJSON)
	return convert[[]mcp.ImportSummary](list), importErrForAgent(err)
}

func (a mcpImportsAdapter) ReadImport(ctx context.Context, claimsJSON, id string) (mcp.ImportDetail, error) {
	d, err := a.svc.Get(ctx, claimsJSON, id)
	return convert[mcp.ImportDetail](d), importErrForAgent(err)
}

func (a mcpImportsAdapter) ImportText(ctx context.Context, claimsJSON, id string) (string, error) {
	text, _, err := a.svc.Text(ctx, claimsJSON, id)
	return text, importErrForAgent(err)
}

func (a mcpImportsAdapter) ImportImage(ctx context.Context, claimsJSON, id string, position int) ([]byte, string, error) {
	rc, ct, err := a.svc.Image(ctx, claimsJSON, id, position)
	if err != nil {
		return nil, "", importErrForAgent(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 16<<20))
	return data, ct, err
}

func (a mcpImportsAdapter) UpdateImportPage(ctx context.Context, claimsJSON, id string, position int, c mcp.ImportPageChange) (mcp.ImportPage, error) {
	p, err := a.svc.UpdatePage(ctx, claimsJSON, id, position, scanimport.PageChange{Text: c.Text, Printed: c.Printed, Skip: c.Skip})
	return convert[mcp.ImportPage](p), importErrForAgent(err)
}

func (a mcpImportsAdapter) StoreImport(ctx context.Context, claimsJSON, id string, f mcp.ImportFinish) (string, int, string, error) {
	res, err := a.svc.Store(ctx, claimsJSON, id, scanimport.Finish{
		Title: f.Title, Departments: f.Departments, Chunks: f.Chunks,
		GraphEntities: toRawEntities(f.Entities), GraphRelations: toRawRelations(f.Relations), GraphProvided: true,
	})
	if err != nil {
		return "", 0, "", importErrForAgent(err)
	}
	return res.DocumentID, res.Chunks, res.Status, nil
}
