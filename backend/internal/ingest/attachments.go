package ingest

// Attachments: files kept alongside a document.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// Attachment is one file attached to a document (migration 0014) — a
// supporting file kept alongside the document's own text/file: the original
// PDF of a paywalled paper the text was extracted from, a diagram, a scan.
// Unlike the document's own File, there can be any number of these.
type Attachment struct {
	ID            string    `json:"id"`
	DocumentID    string    `json:"document_id"`
	Filename      string    `json:"filename"`
	ContentType   string    `json:"content_type"`
	SizeBytes     int64     `json:"size_bytes"`
	CreatedByName string    `json:"created_by_name,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// ErrTooLarge means the attachment exceeds MaxAttachmentBytes.
var ErrTooLarge = fmt.Errorf("attachment exceeds the %d MiB limit", MaxAttachmentBytes>>20)

// UploadAttachment stores file under docID, visible/writable exactly like any
// other change to that document (can_access_document / can_write_document —
// same two-step shape as Update: check the document exists/is visible, then
// let RLS's WITH CHECK decide write access on the insert itself). The file is
// uploaded to storage BEFORE the database write, same tradeoff as Ingest: a
// write rejected by RLS leaves an orphaned blob rather than a DB row pointing
// at nothing — cheap and harmless compared to blocking the caller on a
// storage rollback that isn't needed for the common case.
func (s *Service) UploadAttachment(ctx context.Context, claimsJSON, docID, createdByName string, file File) (Attachment, error) {
	if len(file.Data) == 0 {
		return Attachment{}, ErrEmpty
	}
	if len(file.Data) > MaxAttachmentBytes {
		return Attachment{}, ErrTooLarge
	}

	attID, err := newUUIDv4()
	if err != nil {
		return Attachment{}, fmt.Errorf("generate attachment id: %w", err)
	}
	storagePath := attachmentStoragePrefix + attID
	sizeBytes := int64(len(file.Data))

	// Ask first whether this caller may attach to the document at all: storing up
	// to 100 MiB only for the insert below to be refused would let anyone who can
	// see a document fill the storage. The insert's own check stays as the last
	// word; this is the cheap early answer.
	var exists, mayWrite bool
	if err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select exists(select 1 from public.documents where id = $1::uuid), knowledge.can_write_document($1::uuid)
		`, docID).Scan(&exists, &mayWrite)
	}); err != nil {
		return Attachment{}, err
	}
	switch {
	case !exists:
		return Attachment{}, ErrNotFound
	case !mayWrite:
		return Attachment{}, ErrNotOwner
	}

	if err := s.files.Put(ctx, storagePath, file.ContentType, file.Data); err != nil {
		return Attachment{}, fmt.Errorf("store attachment: %w", err)
	}

	var createdBy any
	if createdByName != "" {
		createdBy = createdByName
	}
	var filename any
	if file.Filename != "" {
		filename = file.Filename
	}

	var visible bool
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.documents where id = $1::uuid)`, docID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		visible = true

		if _, err := tx.Exec(ctx, `
			insert into public.document_attachments
			  (id, document_id, filename, content_type, storage_path, size_bytes, created_by_name)
			values ($1::uuid, $2::uuid, $3, $4, $5, $6, $7)
		`, attID, docID, filename, file.ContentType, storagePath, sizeBytes, createdBy); err != nil {
			return err
		}
		return logAudit(ctx, tx, "document", docID, "attachment_upload",
			map[string]any{"attachment_id": attID, "filename": file.Filename})
	})
	switch {
	case err != nil:
		if !errors.Is(err, db.ErrCommitUncertain) {
			s.discardBlobs(storagePath)
		}
		if isRLSDenied(err) {
			return Attachment{}, ErrNotOwner
		}
		return Attachment{}, err
	case !visible:
		s.discardBlobs(storagePath)
		return Attachment{}, ErrNotFound
	}

	return Attachment{
		ID: attID, DocumentID: docID, Filename: file.Filename,
		ContentType: file.ContentType, SizeBytes: sizeBytes,
		CreatedByName: createdByName,
	}, nil
}

// ListAttachments returns docID's attachments, oldest first. Returns
// ErrNotFound if the document does not exist or is not visible to the caller
// (documents_read RLS) — same "cannot distinguish the two" reasoning as Delete.
func (s *Service) ListAttachments(ctx context.Context, claimsJSON, docID string) ([]Attachment, error) {
	var (
		visible bool
		out     []Attachment
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.documents where id = $1::uuid)`, docID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		visible = true

		rows, err := tx.Query(ctx, `
			select id, filename, content_type, size_bytes, created_by_name, created_at
			from public.document_attachments
			where document_id = $1::uuid
			order by created_at
		`, docID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				a                              Attachment
				filename, contentType, created *string
			)
			if err := rows.Scan(&a.ID, &filename, &contentType, &a.SizeBytes, &created, &a.CreatedAt); err != nil {
				return err
			}
			a.DocumentID = docID
			if filename != nil {
				a.Filename = *filename
			}
			if contentType != nil {
				a.ContentType = *contentType
			}
			if created != nil {
				a.CreatedByName = *created
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	switch {
	case err != nil:
		return nil, err
	case !visible:
		return nil, ErrNotFound
	}
	return out, nil
}

// DeleteAttachment permanently removes one attachment: its DB row and its
// stored blob (best-effort, after the DB row is gone — same ordering
// rationale as Service.Delete). attachmentID, not docID: the RLS policies on
// document_attachments key off the row's own document_id column, so no
// separate document lookup is needed here.
func (s *Service) DeleteAttachment(ctx context.Context, claimsJSON, attachmentID string) error {
	var (
		visible     bool
		deleted     bool
		storagePath *string
		docID       string
		filename    *string
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `select storage_path, document_id::text, filename from public.document_attachments where id = $1::uuid`, attachmentID)
		if err := row.Scan(&storagePath, &docID, &filename); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		visible = true

		tag, err := tx.Exec(ctx, `delete from public.document_attachments where id = $1::uuid`, attachmentID)
		if err != nil {
			return err
		}
		deleted = tag.RowsAffected() > 0
		if !deleted {
			return nil
		}
		name := ""
		if filename != nil {
			name = *filename
		}
		return logAudit(ctx, tx, "document", docID, "attachment_delete",
			map[string]any{"attachment_id": attachmentID, "filename": name})
	})
	switch {
	case err != nil:
		return err
	case !visible:
		return ErrNotFound
	case !deleted:
		return ErrNotOwner
	}

	if storagePath != nil {
		if err := s.files.Delete(ctx, *storagePath); err != nil {
			s.logger.Error("delete attachment file failed", "attachment_id", attachmentID, "err", err)
		}
	}
	return nil
}
