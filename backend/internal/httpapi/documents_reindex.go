package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/extract"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
)

// errNoStoredFile means the document has no original file to re-extract from
// (a JSON-body ingest, or a file whose storage upload never completed).
var errNoStoredFile = errors.New("document has no stored file to re-extract")

// reindexOne re-runs extraction against a document's already-stored original
// file and replaces its chunks via ingest.Service.Update — the fix for a
// document that was uploaded before its content type had an extractor (the
// original scanned-image case, before OCR existed: stored, but 0 chunks). Title and
// content type are read back from the document itself, not resupplied by the
// caller, since nothing about them changed — only the extraction result did.
func reindexOne(ctx context.Context, svc *ingest.Service, database *db.DB, files *storage.Client, extractor *extract.Extractor, claimsJSON, docID string) (ingest.Result, error) {
	var title string
	var contentType, storagePath, storageContentType *string
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select title, content_type, storage_path, storage_content_type
			from public.documents where id = $1::uuid
		`, docID).Scan(&title, &contentType, &storagePath, &storageContentType)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ingest.Result{}, ingest.ErrNotFound
	case err != nil:
		return ingest.Result{}, err
	}
	if storagePath == nil || storageContentType == nil {
		return ingest.Result{}, errNoStoredFile
	}

	rc, err := files.Get(ctx, *storagePath)
	if err != nil {
		return ingest.Result{}, fmt.Errorf("fetch stored file: %w", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxFileBytes+1))
	if err != nil {
		return ingest.Result{}, fmt.Errorf("read stored file: %w", err)
	}
	if len(data) > maxFileBytes {
		return ingest.Result{}, fmt.Errorf("stored file exceeds the %d MiB limit", maxFileBytes>>20)
	}

	text, err := extractor.Text(ctx, *storageContentType, data)
	if err != nil {
		return ingest.Result{}, err
	}

	meta := ingest.Meta{Title: title, ContentType: contentType}
	// nil: an admin-triggered repair sweep, no agent in the loop — falls back
	// to the algorithm.
	return svc.Update(ctx, claimsJSON, docID, meta, text, nil)
}

// documentReindexHandler re-extracts and re-chunks ONE document from its
// already-stored file — the document's creator or an admin/supervisor only
// (ingest.Service.Update / RLS, same rule as a normal edit). Typical use: a
// scanned image uploaded before OCR existed, now retried after the fact.
func documentReindexHandler(svc *ingest.Service, database *db.DB, files *storage.Client, extractor *extract.Extractor, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")

		res, err := reindexOne(r.Context(), svc, database, files, extractor, principal.ClaimsJSON, docID)
		switch {
		case errors.Is(err, ingest.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case errors.Is(err, ingest.ErrReadOnly):
			writeError(w, http.StatusConflict, errDocumentReadOnly)
			return
		case errors.Is(err, ingest.ErrNotOwner):
			writeError(w, http.StatusForbidden, errDocumentReindexForbidden)
			return
		case errors.Is(err, errNoStoredFile):
			writeError(w, http.StatusBadRequest, errNoStoredFileToExtract)
			return
		case errors.Is(err, extract.ErrUnsupported):
			writeErrorText(w, http.StatusUnsupportedMediaType, errExtractUnsupported, err.Error())
			return
		case errors.Is(err, extract.ErrNotText):
			writeErrorText(w, http.StatusBadRequest, errExtractNotText, err.Error())
			return
		case errors.Is(err, ingest.ErrEmpty):
			// Extraction ran but found nothing (a blank page, an image OCR
			// can't read) — a valid outcome, not a client error.
			writeJSON(w, http.StatusOK, map[string]any{"document_id": docID, "chunks": 0, "note": "extraction found no text"})
			return
		case errors.Is(err, ingest.ErrChunkTooLarge):
			writeErrorText(w, http.StatusUnprocessableEntity, errChunkTooLarge, err.Error())
			return
		case err != nil:
			logger.Error("reindex failed", "document_id", docID, "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// reindexOutcome is one document's result within a sweep.
type reindexOutcome struct {
	DocumentID string `json:"document_id"`
	Chunks     int    `json:"chunks"`
	Error      string `json:"error,omitempty"`
}

// reindexCandidateIDs gates on the caller's knowledge.can_see_all() (a sweep
// touches every matching document regardless of who created it, so it is
// never a per-document ownership decision) and, only if that holds, runs
// query to collect the candidate document ids. mayReindex is false whenever
// the gate failed, in which case ids and err are always zero-valued — the
// handler must check err first, then mayReindex.
func reindexCandidateIDs(ctx context.Context, database *db.DB, claimsJSON, query string, args ...any) (ids []string, mayReindex bool, err error) {
	err = database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select knowledge.can_see_all()`).Scan(&mayReindex); err != nil {
			return err
		}
		if !mayReindex {
			return nil
		}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, mayReindex, err
}

// runReindexSweep reindexes every given document id, collecting one outcome
// each — an error on one document never stops the rest. Runs synchronously:
// fine for the maintenance-sweep scale this is meant for, not built to scale
// to a background job queue this project doesn't otherwise have.
func runReindexSweep(ctx context.Context, svc *ingest.Service, database *db.DB, files *storage.Client, extractor *extract.Extractor, claimsJSON string, docIDs []string) []reindexOutcome {
	results := make([]reindexOutcome, 0, len(docIDs))
	for _, id := range docIDs {
		res, err := reindexOne(ctx, svc, database, files, extractor, claimsJSON, id)
		if err != nil {
			results = append(results, reindexOutcome{DocumentID: id, Error: err.Error()})
			continue
		}
		results = append(results, reindexOutcome{DocumentID: id, Chunks: res.Chunks})
	}
	return results
}

// documentsReindexUnindexedHandler finds every currently-valid document whose
// stored file is an OCR-eligible type (an image, or a PDF that may be a
// fully-scanned one) but has zero chunks (uploaded before OCR existed, or a
// PDF that predates the scanned-PDF fallback) and reindexes each — admin/
// supervisor only (see reindexCandidateIDs).
func documentsReindexUnindexedHandler(svc *ingest.Service, database *db.DB, files *storage.Client, extractor *extract.Extractor, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		docIDs, mayReindex, err := reindexCandidateIDs(r.Context(), database, principal.ClaimsJSON, `
			select d.id::text
			from public.documents d
			where d.storage_content_type = any($1::text[])
			  and d.valid
			  and not exists (select 1 from public.document_chunks c where c.document_id = d.id)
			order by d.id
		`, extract.ReindexCandidateTypes())
		if err != nil {
			logger.Error("reindex sweep query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !mayReindex {
			writeError(w, http.StatusForbidden, errReindexSweepForbidden)
			return
		}

		results := runReindexSweep(r.Context(), svc, database, files, extractor, principal.ClaimsJSON, docIDs)
		writeJSON(w, http.StatusOK, map[string]any{"found": len(docIDs), "results": results})
	}
}

// documentsReindexAllHandler re-extracts and re-chunks EVERY currently-valid
// document that has a stored original file, regardless of its current chunk
// count — admin/supervisor only (see reindexCandidateIDs). Meant for a
// chunking-algorithm change: re-embeds every such document from scratch, so expect it to
// take a while on a large corpus. A document ingested via the JSON-body path
// (no stored file — e.g. the MCP add_knowledge tool) is NOT covered: its
// original text is never preserved anywhere outside its current chunks, so there is nothing to re-extract from. Re-supplying that
// text via PUT /api/v1/documents/{id} re-chunks it with the current
// algorithm as a side effect, but that requires a human or agent to actually
// have the text to resupply.
func documentsReindexAllHandler(svc *ingest.Service, database *db.DB, files *storage.Client, extractor *extract.Extractor, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		docIDs, mayReindex, err := reindexCandidateIDs(r.Context(), database, principal.ClaimsJSON, `
			select id::text
			from public.documents
			where storage_path is not null
			  and valid
			order by id
		`)
		if err != nil {
			logger.Error("reindex-all sweep query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !mayReindex {
			writeError(w, http.StatusForbidden, errReindexSweepForbidden)
			return
		}

		results := runReindexSweep(r.Context(), svc, database, files, extractor, principal.ClaimsJSON, docIDs)
		writeJSON(w, http.StatusOK, map[string]any{"found": len(docIDs), "results": results})
	}
}
