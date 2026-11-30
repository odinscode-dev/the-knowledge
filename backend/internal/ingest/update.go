package ingest

// Updating a document: replacing title, text and passages, archiving the state replaced.

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/jackc/pgx/v5"
	"github.com/odinscode-dev/the-knowledge/internal/chunk"
)

// Update replaces an existing document's title/content_type/text (a full
// replace, not a merge — the caller resubmits the corrected content, exactly
// like Ingest) and, if entities/relations are given, its graph edges too.
// Unlike Ingest, it never touches a document's departments (assign/unassign own
// that) or the stored file (a file upload can only be replaced by deleting and
// re-uploading — correcting one is out of scope here).
//
// Replaces ALL chunks and queues them for embedding, even if only the title changed — there is
// no cheap way to know whether text changed without re-chunking it first, and
// a full replace is simpler to reason about than a partial re-chunk/diff.
//
// Before overwriting anything, the state about to be replaced is archived into
// document_versions in the SAME transaction (migration 0015)
// — unless title/content_type/text are all
// unchanged from what's already stored, in which case there is nothing to
// lose and archiving would just be noise (e.g. a reindex-all sweep
// re-chunking the same text with a new chunking algorithm).
// A document whose text was never stored (ingested before migration 0015,
// never edited since) always archives once on its first edit through this
// function, reconstructed best-effort from its current chunks, since that is
// the last possible chance to keep any record of it at all.
// chunks is the caller's own split — see Ingest's
// identical parameter for the full explanation. nil falls back to the
// deterministic algorithm (chunk.Split), for callers with no agent in the loop.
func (s *Service) Update(ctx context.Context, claimsJSON, docID string, meta Meta, text string, chunks []string) (Result, error) {
	if chunks != nil {
		if err := chunk.ValidateChunks(text, chunks, s.maxChunkChars); err != nil {
			return Result{}, fmt.Errorf("%w: %s", ErrInvalidChunks, err)
		}
	} else {
		chunks = chunk.Split(text, s.size, s.overlap)
	}
	if len(chunks) == 0 {
		return Result{}, ErrEmpty
	}
	return s.updateChunks(ctx, claimsJSON, docID, meta, text, chunks, nil, "update", map[string]any{"title": meta.Title})
}

// updateChunks is Update's core, factored out so RestoreVersion (see below)
// can replay a version's own snapshotted document_version_chunks (migration
// 0017) directly — already known-good content that was itself live and valid
// at some point, not new external input — without running it through
// chunk.Split or chunk.ValidateChunks a second time. chunks must be non-empty
// and already decided by the caller; only embedding (a content-preserving,
// deterministic operation, never a chunking DECISION) still happens, later, in
// the index queue.
//
// With edits (a patch) text and chunks are not given: the new chunks are built
// from the stored ones inside the locked transaction (ApplyEdits), so two writers
// cannot patch the same old state, and an empty meta.Title / nil meta.ContentType
// keep the stored values.
func (s *Service) updateChunks(ctx context.Context, claimsJSON, docID string, meta Meta, text string, chunks []string, edits []ChunkEdit, auditAction string, auditDetail map[string]any) (Result, error) {
	if len(chunks) > MaxChunks {
		return Result{}, ErrTooManyChunks
	}

	var contentType any
	if meta.ContentType != nil {
		contentType = *meta.ContentType
	}

	var (
		visible  bool
		updated  bool
		approved bool
	)
	bookTitle, bookEdition := bookArgs(meta.Book)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// Two edits of one document at the same time would both read the same 'old'
		// state and archive it, so the first edit would drop out of the history. The
		// lock is per document and held to the end of this transaction.
		if err := lockDocument(ctx, tx, docID); err != nil {
			return err
		}
		if meta.SourceSync {
			if _, err := tx.Exec(ctx, `select set_config('ks.source_sync', 'on', true)`); err != nil {
				return err
			}
		}
		var (
			oldTitle                   string
			oldContentType, oldText    *string
			oldChangedBy, oldCreatedBy *string
			wasRejected                bool
		)
		row := tx.QueryRow(ctx, `
			select title, content_type, text, changed_by_name, created_by_name, rejected_at is not null
			from public.documents where id = $1::uuid
		`, docID)
		if err := row.Scan(&oldTitle, &oldContentType, &oldText, &oldChangedBy, &oldCreatedBy, &wasRejected); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		visible = true

		if edits != nil {
			var err error
			text, chunks, err = s.patchedChunks(ctx, tx, docID, oldText, edits)
			if err != nil {
				return err
			}
			if meta.Title == "" {
				meta.Title = oldTitle
			}
			if meta.ContentType == nil && oldContentType != nil {
				meta.ContentType = oldContentType
				contentType = *oldContentType
			}
			patched := make(map[string]any, len(auditDetail)+1)
			maps.Copy(patched, auditDetail)
			patched["title"] = meta.Title
			auditDetail = patched
		}

		tag, err := tx.Exec(ctx, `
			update public.documents
			set title = $1, content_type = $2, text = $3, changed_at = now(),
			    changed_by_name = (select coalesce(display_name, email, '') from public.profiles where user_id = auth.uid()),
			    rejected_at = null, rejected_by_name = null, rejected_reason = null,
			    book_title = case when $5::bool then $6 else book_title end,
			    book_edition = case when $5::bool then $7 else book_edition end
			where id = $4::uuid
		`, meta.Title, contentType, text, docID, meta.BookGiven, bookTitle, bookEdition)
		if err != nil {
			return err
		}
		updated = tag.RowsAffected() > 0
		if !updated {
			return nil
		}
		if err := tx.QueryRow(ctx, `select approved_at is not null from public.documents where id = $1::uuid`, docID).Scan(&approved); err != nil {
			return err
		}

		contentTypeChanged := (oldContentType == nil) != (meta.ContentType == nil) ||
			(oldContentType != nil && meta.ContentType != nil && *oldContentType != *meta.ContentType)
		textChanged := oldText == nil || *oldText != text
		detail := auditDetail
		if wasRejected {
			// A revision of a rejected document puts it back to waiting for approval;
			// the audit row of the rejection itself keeps the reason.
			detail = make(map[string]any, len(auditDetail)+2)
			maps.Copy(detail, auditDetail)
			detail["resubmitted_after_rejection"] = true
		}
		if oldTitle != meta.Title || contentTypeChanged || textChanged {
			archived, err := archiveVersion(ctx, tx, docID, oldTitle, oldContentType, oldText, oldChangedBy, oldCreatedBy)
			if err != nil {
				return fmt.Errorf("archive previous version: %w", err)
			}
			// The audit row names the version this change superseded, so the
			// admin's "view changes" finds the before-state without guessing.
			copied := make(map[string]any, len(detail)+1)
			maps.Copy(copied, detail)
			copied["archived_version"] = archived
			detail = copied
		}

		// The old chunks go and the new ones come; a new chunk whose text is
		// exactly that of an old one keeps the old vector, the rest come without
		// and the queued job (which supersedes any older one still pending,
		// migration 0055) embeds exactly those, so old vectors never sit next to
		// new text (a small change re-embeds only what changed).
		if err := replaceChunks(ctx, tx, docID, chunks); err != nil {
			return err
		}
		// replaceGraph: the text just changed, so stale entities/relations from
		// the previous version must not survive a correction that brings new ones.
		// Existing edges are only ever dropped once the NEW extraction is stored
		// (see enrichGraph), and an update without an extraction of its own keeps
		// them.
		if err := enqueueIndex(ctx, tx, docID, meta, true); err != nil {
			return err
		}
		return logAudit(ctx, tx, "document", docID, auditAction, detail)
	})
	switch {
	case err != nil:
		return Result{}, readOnlyErr(err)
	case !visible:
		return Result{}, ErrNotFound
	case !updated:
		return Result{}, ErrNotOwner
	}

	s.wakeIndexer()
	return s.writeResult(docID, approved, len(chunks)), nil
}
