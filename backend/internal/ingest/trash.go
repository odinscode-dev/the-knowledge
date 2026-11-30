package ingest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// The trash (migration 0045). Deleting a document
// moves it aside: the row, its chunks, files and graph edges stay, and the
// document is invisible to everyone (admin and supervisor included) until it is
// restored or removed for good. Every statement that touches a trashed row goes
// through a SECURITY DEFINER function that checks the caller itself, because the
// read policy hides the row from the caller.

// ErrNotInTrash means the document is not in the trash, or is in somebody
// else's trash and the caller is not an admin/supervisor.
var ErrNotInTrash = errors.New("document not found in the trash")

// ErrNotAdmin means only an admin or supervisor may do this.
var ErrNotAdmin = errors.New("only an admin or supervisor may remove a document from the trash for good")

// TrashedDocument is one row of the trash as the caller may see it.
type TrashedDocument struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	ContentType   string    `json:"content_type"`
	CreatedByName *string   `json:"created_by_name"`
	DeletedAt     time.Time `json:"deleted_at"`
	DeletedByName *string   `json:"deleted_by_name"`
	PurgeAfter    time.Time `json:"purge_after"`
	ChunkCount    int       `json:"chunk_count"`
}

// Trash moves a document into the trash: the document's creator or an
// admin/supervisor only. ErrNotFound when it does not exist or the caller cannot
// see it, ErrNotOwner when they can see it but may not delete it. With a
// retention of 0 days the document is removed for good right away.
func (s *Service) Trash(ctx context.Context, claimsJSON, docID string) error {
	return s.trash(ctx, claimsJSON, docID, false)
}

// TrashSynced moves a mirrored document into the trash because its file was removed
// from the repository: the one deletion of such a document that is allowed.
func (s *Service) TrashSynced(ctx context.Context, claimsJSON, docID string) error {
	return s.trash(ctx, claimsJSON, docID, true)
}

func (s *Service) trash(ctx context.Context, claimsJSON, docID string, sourceSync bool) error {
	var (
		status    string
		retention int
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if sourceSync {
			if _, err := tx.Exec(ctx, `select set_config('ks.source_sync', 'on', true)`); err != nil {
				return err
			}
		}
		var title string
		var createdBy *string
		err := tx.QueryRow(ctx,
			`select title, created_by_name from public.documents where id = $1::uuid`, docID,
		).Scan(&title, &createdBy)
		if errors.Is(err, pgx.ErrNoRows) {
			status = "not_found"
			return nil
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `select knowledge.trash_document($1::uuid)`, docID).Scan(&status); err != nil {
			return err
		}
		if status != "ok" {
			return nil
		}
		if err := tx.QueryRow(ctx, `select trash_retention_days from public.app_settings where id`).Scan(&retention); err != nil {
			return err
		}
		detail := map[string]any{"title": title}
		if createdBy != nil {
			detail["created_by_name"] = *createdBy
		}
		return logAudit(ctx, tx, "document", docID, "trash", detail)
	})
	switch {
	case err != nil:
		return readOnlyErr(err)
	case status == "not_found":
		return ErrNotFound
	case status == "forbidden":
		return ErrNotOwner
	}
	if retention == 0 {
		s.PurgeExpired(ctx)
	}
	return nil
}

// Restore takes a document out of the trash: its creator or an admin/supervisor.
func (s *Service) Restore(ctx context.Context, claimsJSON, docID string) error {
	var status string
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var title string
		if err := tx.QueryRow(ctx, `select title from knowledge.list_trash() where id = $1::uuid`, docID).Scan(&title); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				status = "not_found"
				return nil
			}
			return err
		}
		if err := tx.QueryRow(ctx, `select knowledge.restore_document($1::uuid)`, docID).Scan(&status); err != nil {
			return err
		}
		if status != "ok" {
			return nil
		}
		return logAudit(ctx, tx, "document", docID, "restore", map[string]any{"title": title})
	})
	switch {
	case err != nil:
		return err
	case status != "ok":
		return ErrNotInTrash
	}
	return nil
}

// ListTrash returns the trash as the caller may see it: everything for an
// admin/supervisor, otherwise the caller's own documents.
func (s *Service) ListTrash(ctx context.Context, claimsJSON string) ([]TrashedDocument, error) {
	out := []TrashedDocument{}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select id::text, title, coalesce(content_type, ''), created_by_name, deleted_at, deleted_by_name, purge_after, chunk_count
			from knowledge.list_trash()`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d TrashedDocument
			if err := rows.Scan(&d.ID, &d.Title, &d.ContentType, &d.CreatedByName, &d.DeletedAt, &d.DeletedByName, &d.PurgeAfter, &d.ChunkCount); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// purgeBatch is how many documents one retention call removes at most.
const purgeBatch = 100

// removedDocument is what knowledge.purge_* return: what the backend must delete
// outside the database once the row is gone.
type removedDocument struct {
	id              string
	title           string
	createdByName   *string
	storagePath     *string
	previewPath     *string
	attachmentPaths []string
}

// PurgeTrashed removes a document in the trash for good: admin/supervisor only.
func (s *Service) PurgeTrashed(ctx context.Context, claimsJSON, docID string) error {
	var (
		status   string
		titleOut *string
		removed  removedDocument
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// Same order as every other writer of this document (lockJob, updateChunks).
		if err := lockDocument(ctx, tx, docID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `select status, title, created_by_name, storage_path, storage_preview_path, attachment_paths
			from knowledge.purge_trashed_document($1::uuid)`, docID,
		).Scan(&status, &titleOut, &removed.createdByName, &removed.storagePath, &removed.previewPath, &removed.attachmentPaths)
		if err != nil {
			return err
		}
		if status != "ok" {
			return nil
		}
		removed.id = docID
		removed.title = *titleOut
		return logPurge(ctx, tx, removed)
	})
	switch {
	case err != nil:
		return err
	case status == "forbidden":
		return ErrNotAdmin
	case status != "ok":
		return ErrNotInTrash
	}
	s.cleanup(ctx, removed)
	return nil
}

// PurgeExpired removes the documents that have been in the trash longer than the
// retention (app_settings.trash_retention_days), on the backend's own connection.
// It logs and carries on rather than failing: the next run retries. Returns the
// number removed.
func (s *Service) PurgeExpired(ctx context.Context) int {
	var removed []removedDocument
	err := pgx.BeginFunc(ctx, s.db.Pool(), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id::text, title, created_by_name, storage_path, storage_preview_path, attachment_paths
			from knowledge.purge_expired_trash($1)`, purgeBatch)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r removedDocument
			if err := rows.Scan(&r.id, &r.title, &r.createdByName, &r.storagePath, &r.previewPath, &r.attachmentPaths); err != nil {
				rows.Close()
				return err
			}
			removed = append(removed, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, r := range removed {
			if err := logPurge(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.logger.Error("purge expired trash failed", "err", err)
		return 0
	}
	for _, r := range removed {
		s.cleanup(ctx, r)
	}
	return len(removed)
}

func logPurge(ctx context.Context, tx pgx.Tx, r removedDocument) error {
	detail := map[string]any{"title": r.title}
	if r.createdByName != nil {
		detail["created_by_name"] = *r.createdByName
	}
	if err := logAudit(ctx, tx, "document", r.id, "purge", detail); err != nil {
		return fmt.Errorf("purge audit: %w", err)
	}
	return nil
}

// cleanup deletes what a removed document left outside the database: its stored
// file, preview, attachments and graph edges. Best effort and after the row is
// gone, as the old hard delete did: a stray blob or edge is a harmless failure
// compared to blocking the removal on a storage or graph hiccup.
func (s *Service) cleanup(ctx context.Context, r removedDocument) {
	if r.storagePath != nil {
		if err := s.files.Delete(ctx, *r.storagePath); err != nil {
			s.logger.Error("delete stored file failed", "document_id", r.id, "err", err)
		}
	}
	if r.previewPath != nil {
		if err := s.files.Delete(ctx, *r.previewPath); err != nil {
			s.logger.Error("delete stored preview failed", "document_id", r.id, "err", err)
		}
	}
	for _, p := range r.attachmentPaths {
		if err := s.files.Delete(ctx, p); err != nil {
			s.logger.Error("delete attachment file failed", "document_id", r.id, "path", p, "err", err)
		}
	}
	if err := s.graphClient.DeleteDocument(ctx, r.id); err != nil {
		s.logger.Error("delete graph edges failed", "document_id", r.id, "err", err)
	}
}

// RunTrashRetention removes what has been in the trash longer than the retention,
// once at start and then every hour, until ctx ends. A panic in one run is logged
// and the loop carries on.
func (s *Service) RunTrashRetention(ctx context.Context) {
	run := func() {
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("trash retention run panicked", "panic", r)
			}
		}()
		// A call takes at most purgeBatch; go on until one comes back short.
		for {
			n := s.PurgeExpired(ctx)
			if n > 0 {
				s.logger.Info("trash: removed documents past their retention", "count", n)
			}
			if n < purgeBatch {
				return
			}
		}
	}
	run()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
