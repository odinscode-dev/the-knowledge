package ingest

// Versions: archiving the replaced state, listing, reading, restoring and purging versions.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/odinscode-dev/the-knowledge/internal/chunk"
)

// archiveVersion inserts one row into document_versions holding the document
// state about to be overwritten (title/contentType/text/author as they stood
// just before this call), allocating the next version_number for docID
// within the same transaction, and — migration 0017
// — copies the CURRENT document_chunks rows verbatim into
// document_version_chunks, keyed to the new version. That snapshot is what
// lets RestoreVersion later replay this exact chunk split without deciding
// new chunk boundaries at all (no chunk.Split, no agent needed). Called by
// Update after the ownership check has already passed — document_versions'
// own insert policy is the identical predicate to documents_update's
// using-clause, so it can never fail here — but before document_chunks is
// touched, so both the archived chunk_count/text AND the chunk snapshot
// reflect the version being replaced, never the new one.
func archiveVersion(ctx context.Context, tx pgx.Tx, docID, oldTitle string, oldContentType, oldText, oldChangedBy, oldCreatedBy *string) (int, error) {
	var (
		chunkCount    int
		reconstructed string
	)
	if err := tx.QueryRow(ctx, `
		select count(*), coalesce(string_agg(content, E'\n\n' order by chunk_index), '')
		from public.document_chunks where document_id = $1::uuid
	`, docID).Scan(&chunkCount, &reconstructed); err != nil {
		return 0, err
	}

	// oldText is nil only for a document ingested before migration 0015 and
	// never updated since — reconstruct an approximate stand-in from its
	// current chunks (may contain duplicated overlap text) rather than
	// archiving nothing at all, but say so via text_is_approximate.
	archivedText := oldText
	approximate := false
	if archivedText == nil && reconstructed != "" {
		archivedText = &reconstructed
		approximate = true
	}

	author := oldCreatedBy
	if oldChangedBy != nil && *oldChangedBy != "" {
		author = oldChangedBy
	}

	// version_counter (migration 0032) is the highest number ever handed out, so a
	// purged version's number is never allocated twice; max() alone would reuse it.
	var nextVersion int
	if err := tx.QueryRow(ctx, `
		update public.documents
		set version_counter = greatest(
		  version_counter,
		  coalesce((select max(version_number) from public.document_versions where document_id = $1::uuid), 0)
		) + 1
		where id = $1::uuid
		returning version_counter
	`, docID).Scan(&nextVersion); err != nil {
		return 0, err
	}

	var contentTypeArg, textArg, authorArg any
	if oldContentType != nil {
		contentTypeArg = *oldContentType
	}
	if archivedText != nil {
		textArg = *archivedText
	}
	if author != nil {
		authorArg = *author
	}

	var versionID string
	if err := tx.QueryRow(ctx, `
		insert into public.document_versions
		  (document_id, version_number, title, content_type, text, text_is_approximate, chunk_count, changed_by_name)
		values ($1::uuid, $2, $3, $4, $5, $6, $7, $8)
		returning id::text
	`, docID, nextVersion, oldTitle, contentTypeArg, textArg, approximate, chunkCount, authorArg).Scan(&versionID); err != nil {
		return 0, err
	}

	if chunkCount == 0 {
		return nextVersion, nil
	}
	_, err := tx.Exec(ctx, `
		insert into public.document_version_chunks (version_id, chunk_index, content)
		select $1::uuid, chunk_index, content from public.document_chunks where document_id = $2::uuid
	`, versionID, docID)
	return nextVersion, err
}

// Version is one archived, superseded state of a document (migration 0015)
// — see document_versions and Service.Update. The
// current, live state is the document itself, never a row here.
type Version struct {
	VersionNumber     int       `json:"version_number"`
	Title             string    `json:"title"`
	ContentType       string    `json:"content_type,omitempty"`
	Text              string    `json:"text,omitempty"`
	TextIsApproximate bool      `json:"text_is_approximate"`
	ChunkCount        int       `json:"chunk_count"`
	ChangedByName     string    `json:"changed_by_name,omitempty"`
	SupersededAt      time.Time `json:"superseded_at"`
}

// ErrVersionNotFound means the requested version_number does not exist for
// this document — distinct from ErrNotFound, which means the document itself
// does not exist or is not visible to the caller.
var ErrVersionNotFound = errors.New("no such version of this document")

// ListVersions returns docID's archived versions, newest first (metadata
// only, no text — see GetVersion for that). Returns ErrNotFound if the
// document does not exist or is not visible to the caller, same reasoning as
// Delete/ListAttachments.
func (s *Service) ListVersions(ctx context.Context, claimsJSON, docID string) ([]Version, error) {
	var (
		visible bool
		out     []Version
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
			select version_number, title, content_type, text_is_approximate, chunk_count, changed_by_name, superseded_at
			from public.document_versions
			where document_id = $1::uuid
			order by version_number desc
		`, docID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				v                      Version
				contentType, changedBy *string
			)
			if err := rows.Scan(&v.VersionNumber, &v.Title, &contentType, &v.TextIsApproximate, &v.ChunkCount, &changedBy, &v.SupersededAt); err != nil {
				return err
			}
			if contentType != nil {
				v.ContentType = *contentType
			}
			if changedBy != nil {
				v.ChangedByName = *changedBy
			}
			out = append(out, v)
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

// GetVersion returns one archived version's full content, including its text.
// Returns ErrVersionNotFound if versionNumber does not exist for this
// document (which may still be perfectly visible/valid — it just never had
// that many edits, or was never edited at all).
func (s *Service) GetVersion(ctx context.Context, claimsJSON, docID string, versionNumber int) (Version, error) {
	var (
		visible bool
		found   bool
		v       Version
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

		var contentType, text, changedBy *string
		row := tx.QueryRow(ctx, `
			select version_number, title, content_type, text, text_is_approximate, chunk_count, changed_by_name, superseded_at
			from public.document_versions
			where document_id = $1::uuid and version_number = $2
		`, docID, versionNumber)
		err := row.Scan(&v.VersionNumber, &v.Title, &contentType, &text, &v.TextIsApproximate, &v.ChunkCount, &changedBy, &v.SupersededAt)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return err
		}
		found = true
		if contentType != nil {
			v.ContentType = *contentType
		}
		if text != nil {
			v.Text = *text
		}
		if changedBy != nil {
			v.ChangedByName = *changedBy
		}
		return nil
	})
	switch {
	case err != nil:
		return Version{}, err
	case !visible:
		return Version{}, ErrNotFound
	case !found:
		return Version{}, ErrVersionNotFound
	}
	return v, nil
}

// getVersionChunks returns versionNumber's snapshotted chunk contents, in
// order (migration 0017) — empty (not an error) if this version predates the
// snapshot or had zero chunks itself. Joins through document_versions rather
// than needing its own uuid threaded around; RLS (document_version_chunks'
// own policy) is the identical can_access_document predicate GetVersion's
// document existence check already passed under the same claims.
func (s *Service) getVersionChunks(ctx context.Context, claimsJSON, docID string, versionNumber int) ([]string, error) {
	var (
		out    []string
		exists bool
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// One statement, one snapshot: the version is read again with its chunks.
		// Purged since GetVersion, it must not look like a version without a
		// snapshot, which RestoreVersion would then split anew from the text it
		// already read.
		return tx.QueryRow(ctx, `
			select exists (select 1 from public.document_versions where document_id = $1::uuid and version_number = $2),
			       coalesce((select array_agg(dvc.content order by dvc.chunk_index)
			                 from public.document_version_chunks dvc
			                 join public.document_versions dv on dv.id = dvc.version_id
			                 where dv.document_id = $1::uuid and dv.version_number = $2), '{}')
		`, docID, versionNumber).Scan(&exists, &out)
	})
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrVersionNotFound
	}
	return out, nil
}

// RestoreVersion re-applies an archived version's title/content_type/text as
// the document's new current state — so a restore is itself non-destructive:
// whatever the document said right before the restore gets archived as a new
// version in turn, same as any other correction. There is deliberately no
// separate "restore" write path in the database beyond that: one single
// place, updateChunks, does the actual overwrite for both a normal edit and a
// restore, keeping the archiving guarantee airtight either way.
//
// If the version being restored has its own chunk snapshot (migration 0017 —
// every version archived since then has
// one), those exact chunks are replayed directly via updateChunks: no
// chunk.Split, no agent needed, only re-embedding. A version archived before
// that snapshot existed (or one with zero chunks to begin with) falls back
// to the pre-existing behavior: re-derive chunks from its text via the
// legacy algorithm (Update with chunks=nil) — a restore is not itself an
// agent action, so there is nothing else it could hand the server instead.
//
// Returns ErrEmpty if the requested version has no recoverable text (an
// approximate reconstruction that came up empty, or a version that only ever
// had a stored file with unsupported/failed extraction).
func (s *Service) RestoreVersion(ctx context.Context, claimsJSON, docID string, versionNumber int) (Result, error) {
	v, err := s.GetVersion(ctx, claimsJSON, docID, versionNumber)
	if err != nil {
		return Result{}, err
	}
	var contentType *string
	if v.ContentType != "" {
		contentType = &v.ContentType
	}
	meta := Meta{Title: v.Title, ContentType: contentType}

	auditDetail := map[string]any{"title": v.Title, "version": versionNumber}

	snapshot, err := s.getVersionChunks(ctx, claimsJSON, docID, versionNumber)
	if err != nil {
		return Result{}, err
	}
	if len(snapshot) > 0 {
		return s.updateChunks(ctx, claimsJSON, docID, meta, v.Text, snapshot, nil, "restore_version", auditDetail)
	}
	// nil: no snapshot for this version (archived before migration 0017, or it
	// had zero chunks) — fall back to the legacy split algorithm. Still recorded
	// as a restore (not a plain update), so the audit trail names the action
	// truthfully regardless of which path produced the chunks.
	legacy := chunk.Split(v.Text, s.size, s.overlap)
	if len(legacy) == 0 {
		return Result{}, ErrEmpty
	}
	return s.updateChunks(ctx, claimsJSON, docID, meta, v.Text, legacy, nil, "restore_version", auditDetail)
}

// ErrPurgeForbidden means the caller is not an admin/supervisor. Purging
// history is stricter than editing a document: a creator may correct their
// document, but only an admin/supervisor may erase what it used to say.
var ErrPurgeForbidden = errors.New("only an admin/supervisor may purge archived versions")

// PurgeVersions permanently removes archived versions of docID whose number
// lies in [from, to] (nil = unbounded on that side; both nil = every archived
// version) and returns how many were removed. The live document is untouched.
// Irreversible; the audit row names the removed numbers, never their content.
// The permission check and the deletion live in knowledge.purge_document_versions
// (migration 0032) — document_versions itself stays append-only for everyone.
//
// Returns ErrNotFound if the document does not exist or is not visible to the
// caller, ErrPurgeForbidden if the caller is not an admin/supervisor.
func (s *Service) PurgeVersions(ctx context.Context, claimsJSON, docID string, from, to *int) (int, error) {
	var (
		visible bool
		removed int
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.documents where id = $1::uuid)`, docID).Scan(&visible); err != nil || !visible {
			return err
		}
		return tx.QueryRow(ctx, `select knowledge.purge_document_versions($1::uuid, $2, $3)`, docID, from, to).Scan(&removed)
	})
	switch {
	case isRLSDenied(err):
		return 0, ErrPurgeForbidden
	case err != nil:
		return 0, err
	case !visible:
		return 0, ErrNotFound
	}
	return removed, nil
}
