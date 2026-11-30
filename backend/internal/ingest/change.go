package ingest

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// State is a document as it stood at one moment: what the audit log's "view
// changes" sets side by side.
type State struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	// TextIsApproximate: the text was put together from the chunks (a document
	// from before migration 0015 has no stored raw text), so it may repeat
	// overlap text and lose paragraph breaks.
	TextIsApproximate bool `json:"text_is_approximate"`
	// Version is the archived version this state is, 0 for the live document.
	Version int `json:"version,omitempty"`
}

// Change is what one audited write did to a document.
type Change struct {
	// Before is nil for a creation: there was nothing before.
	Before *State `json:"before"`
	After  State  `json:"after"`
	// AfterIsCurrent: After is the document as it is now (no later change has
	// superseded it yet), not an archived version.
	AfterIsCurrent bool `json:"after_is_current"`
}

// ErrNoChangeRecorded means no archived version stands for the write: it left
// the content as it was (a re-save without changes), or it is older than the
// versioning itself.
var ErrNoChangeRecorded = errors.New("no version records this change")

// ChangeOf resolves what the write audited as (action, occurredAt) did to the
// document, under the caller's RLS context. archived is the version number the
// audit row names (its detail "archived_version"), or 0 for a row written before
// that was recorded — then the version is found by time: an audit row and the
// version it archived are written in one transaction and carry the same
// timestamp.
//
// The state before a change is the version it archived. The state after is the
// next version (the state the next change superseded) or, when there is none,
// the live document. A creation has no before; its after is the first version
// (the state the first edit superseded) or the live document.
//
// Returns ErrNotFound when the document is gone or not visible,
// ErrNoChangeRecorded when no version stands for the write.
func (s *Service) ChangeOf(ctx context.Context, claimsJSON, docID, action string, occurredAt time.Time, archived int) (Change, error) {
	var (
		visible bool
		change  Change
		noneErr error
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.documents where id = $1::uuid)`, docID).Scan(&visible); err != nil || !visible {
			return err
		}

		switch action {
		case "create":
			first, err := versionState(ctx, tx, docID, 1)
			if err != nil {
				return err
			}
			if first != nil {
				change.After = *first
				return nil
			}
			if purged, err := versionsPurgedPast(ctx, tx, docID, 0); err != nil || purged {
				noneErr = ErrNoChangeRecorded
				return err
			}
			live, err := liveState(ctx, tx, docID)
			if err != nil {
				return err
			}
			change.After, change.AfterIsCurrent = live, true
			return nil
		case "update", "patch", "restore_version":
			if archived == 0 {
				err := tx.QueryRow(ctx, `
					select version_number from public.document_versions
					where document_id = $1::uuid and superseded_at = $2
				`, docID, occurredAt).Scan(&archived)
				if errors.Is(err, pgx.ErrNoRows) {
					noneErr = ErrNoChangeRecorded
					return nil
				}
				if err != nil {
					return err
				}
			}
			before, err := versionState(ctx, tx, docID, archived)
			if err != nil {
				return err
			}
			if before == nil {
				noneErr = ErrNoChangeRecorded
				return nil
			}
			change.Before = before
			after, err := versionState(ctx, tx, docID, archived+1)
			if err != nil {
				return err
			}
			if after != nil {
				change.After = *after
				return nil
			}
			if purged, err := versionsPurgedPast(ctx, tx, docID, archived); err != nil || purged {
				noneErr = ErrNoChangeRecorded
				return err
			}
			live, err := liveState(ctx, tx, docID)
			if err != nil {
				return err
			}
			change.After, change.AfterIsCurrent = live, true
			return nil
		}
		noneErr = ErrNoChangeRecorded
		return nil
	})
	switch {
	case err != nil:
		return Change{}, err
	case !visible:
		return Change{}, ErrNotFound
	case noneErr != nil:
		return Change{}, noneErr
	}
	return change, nil
}

// versionsPurgedPast reports whether a version numbered above n was once
// archived but no longer exists (PurgeVersions, migration 0032). version_counter
// is the highest number ever allocated, so a missing version n+1 is the live
// document only when nothing above n was ever allocated; otherwise the state
// after the change was purged and showing the live document instead would be false.
func versionsPurgedPast(ctx context.Context, tx pgx.Tx, docID string, n int) (bool, error) {
	var counter int
	if err := tx.QueryRow(ctx, `select version_counter from public.documents where id = $1::uuid`, docID).Scan(&counter); err != nil {
		return false, err
	}
	return counter > n, nil
}

// versionState reads one archived version, nil when there is none.
func versionState(ctx context.Context, tx pgx.Tx, docID string, number int) (*State, error) {
	var (
		st   State
		text *string
	)
	err := tx.QueryRow(ctx, `
		select title, text, text_is_approximate from public.document_versions
		where document_id = $1::uuid and version_number = $2
	`, docID, number).Scan(&st.Title, &text, &st.TextIsApproximate)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if text != nil {
		st.Text = *text
	}
	st.Version = number
	return &st, nil
}

// liveState reads the document as it is now; a document without a stored raw
// text (from before migration 0015) is put together from its chunks.
func liveState(ctx context.Context, tx pgx.Tx, docID string) (State, error) {
	var (
		st   State
		text *string
	)
	if err := tx.QueryRow(ctx, `select title, text from public.documents where id = $1::uuid`, docID).Scan(&st.Title, &text); err != nil {
		return State{}, err
	}
	if text != nil {
		st.Text = *text
		return st, nil
	}
	if err := tx.QueryRow(ctx, `
		select coalesce(string_agg(content, E'\n\n' order by chunk_index), '')
		from public.document_chunks where document_id = $1::uuid
	`, docID).Scan(&st.Text); err != nil {
		return State{}, err
	}
	st.TextIsApproximate = st.Text != ""
	return st, nil
}
