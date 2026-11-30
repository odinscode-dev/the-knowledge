package ingest

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/docvalidity"
)

// auditValidity is the audit action for a validity change.
const auditValidity = "set_validity"

// SetValidity changes a document's validity: marks it valid or invalidated
// and moves or removes its valid_from / valid_until. A field the change
// leaves out stays as it is.
//
// The document's creator and an admin/supervisor may do this, the same people
// who may edit it (ErrNotOwner otherwise; ErrNotFound when the caller cannot
// see it). Validity is not content: it makes no new version and leaves
// changed_at / changed_by_name alone. The audit trail records what it was and
// what it became, and the reason when one was given. A request that leaves the
// stored state as it is writes nothing and reports Changed = false.
func (s *Service) SetValidity(ctx context.Context, claimsJSON, docID string, change docvalidity.Change) (docvalidity.Result, error) {
	if err := change.Validate(); err != nil {
		return docvalidity.Result{}, err
	}

	var (
		after   docvalidity.State
		changed bool
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var (
			mayWrite bool
			title    string
		)
		err := tx.QueryRow(ctx,
			`select knowledge.can_write_document(d.id), d.title from public.documents d where d.id = $1::uuid`,
			docID,
		).Scan(&mayWrite, &title)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !mayWrite {
			return ErrNotOwner
		}

		// Lock the row so two changes to one document apply one after the other
		// and each sees what the other left.
		var before docvalidity.State
		if err := tx.QueryRow(ctx,
			`select valid, valid_from, valid_until from public.documents where id = $1::uuid for update`,
			docID,
		).Scan(&before.Valid, &before.From, &before.Until); err != nil {
			return err
		}

		after = before.Apply(change)
		if err := after.Check(); err != nil {
			return err
		}
		if after.Same(before) {
			return nil
		}
		// Who, when and why a document was invalidated are set when valid
		// turns false and cleared when it turns true; a change of dates alone
		// leaves them. In the SET list, `valid` is still the old value.
		var reason *string
		if change.Reason != "" {
			reason = &change.Reason
		}
		if _, err := tx.Exec(ctx, `
			update public.documents set
			  valid = $2, valid_from = $3, valid_until = $4,
			  invalidated_at = case when $2 then null when valid then now() else invalidated_at end,
			  invalidated_by_name = case when $2 then null
			    when valid then (select coalesce(display_name, email, '') from public.profiles where user_id = auth.uid())
			    else invalidated_by_name end,
			  invalidated_reason = case when $2 then null when valid then $5::text else invalidated_reason end
			where id = $1::uuid`,
			docID, after.Valid, after.From, after.Until, reason,
		); err != nil {
			return err
		}
		changed = true

		// The title is the snapshot the audit list shows for the target.
		detail := map[string]any{"title": title, "before": auditState(before), "after": auditState(after)}
		if change.Reason != "" {
			detail["reason"] = change.Reason
		}
		return logAudit(ctx, tx, "document", docID, auditValidity, detail)
	})
	if err != nil {
		return docvalidity.Result{}, err
	}
	return docvalidity.NewResult(after, changed, time.Now()), nil
}

// auditState is a validity state as the audit trail keeps it: timestamps in
// RFC 3339 (UTC), nil for "none".
func auditState(s docvalidity.State) map[string]any {
	return map[string]any{"valid": s.Valid, "valid_from": rfc3339(s.From), "valid_until": rfc3339(s.Until)}
}

func rfc3339(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}
