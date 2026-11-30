package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/extract"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
)

// mcpFileAdapter implements mcp.FileReader: it looks the file up under the
// caller's rights, exactly as the download endpoints do, and reads it from storage.
type mcpFileAdapter struct {
	db        *db.DB
	files     *storage.Client
	extractor *extract.Extractor
	logger    *slog.Logger
}

func (a mcpFileAdapter) ReadFile(ctx context.Context, claimsJSON, docID, attachmentID string, withText bool) (mcp.StoredFile, error) {
	var (
		storagePath        *string
		contentType, fname *string
		size               int64
	)
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if attachmentID != "" {
			var path string
			if err := tx.QueryRow(ctx, `
				select storage_path, content_type, filename, size_bytes
				from public.document_attachments where id = $1::uuid and document_id = $2::uuid
			`, attachmentID, docID).Scan(&path, &contentType, &fname, &size); err != nil {
				return err
			}
			storagePath = &path
			return nil
		}
		return tx.QueryRow(ctx, `
			select storage_path, storage_content_type, storage_filename from public.documents where id = $1::uuid
		`, docID).Scan(&storagePath, &contentType, &fname)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows) && attachmentID != "":
		return mcp.StoredFile{}, errors.New("no such attachment on this document, or you cannot see it (list_attachments shows them)")
	case errors.Is(err, pgx.ErrNoRows):
		return mcp.StoredFile{}, errors.New("no such document, or you cannot see it")
	case err != nil:
		a.logger.Error("read_attachment lookup failed", "document_id", docID, "err", err)
		return mcp.StoredFile{}, errors.New("internal error while looking up the file")
	case storagePath == nil:
		return mcp.StoredFile{}, errors.New("this document has no stored file (it was added as text)")
	}

	body, err := a.files.Get(ctx, *storagePath)
	if errors.Is(err, storage.ErrNotFound) {
		return mcp.StoredFile{}, errors.New("the file is missing from storage")
	}
	if err != nil {
		a.logger.Error("read_attachment fetch failed", "document_id", docID, "err", err)
		return mcp.StoredFile{}, errors.New("internal error while reading the file")
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, ingest.MaxAttachmentBytes+1))
	if err != nil {
		a.logger.Error("read_attachment read failed", "document_id", docID, "err", err)
		return mcp.StoredFile{}, errors.New("internal error while reading the file")
	}

	f := mcp.StoredFile{Data: data, SizeBytes: int64(len(data))}
	if contentType != nil {
		f.ContentType = *contentType
	}
	if fname != nil {
		f.Filename = *fname
	}
	if withText && a.extractor != nil && f.ContentType != "" {
		text, err := a.extractor.Text(ctx, baseContentType(f.ContentType), data)
		switch {
		case err == nil && strings.TrimSpace(text) != "":
			f.Text, f.HasText = text, true
		case err == nil, errors.Is(err, extract.ErrUnsupported), errors.Is(err, extract.ErrNotText), errors.Is(err, ingest.ErrEmpty):
			// Nothing readable: the caller gets the raw bytes.
		default:
			a.logger.Error("read_attachment extraction failed", "document_id", docID, "err", err)
		}
	}
	return f, nil
}

// baseContentType drops parameters such as "; charset=utf-8".
func baseContentType(ct string) string {
	base, _, _ := strings.Cut(ct, ";")
	return strings.TrimSpace(base)
}
