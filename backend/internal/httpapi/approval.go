package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// The outcomes of approving or rejecting a document, shared by the REST
// handlers and the MCP tools so both decide exactly alike.
var (
	errApprovalDenied   = errors.New("only an admin or supervisor may approve or reject documents")
	errNotPendingDoc    = errors.New("no such document, or it is already approved")
	errNotRejectableDoc = errors.New("no such document, or it is not waiting for approval")
	errReasonBlank      = errors.New("a reason is required to reject a document")
	errReasonOverlong   = errors.New("the reason is too long")
)

// approveDocument approves a document that is not approved yet — admin/supervisor
// only (the documents_update policy would also let the creator write the row, so
// the caller must be can_see_all() explicitly). A rejected document may be
// approved as it is: whether it is ready is for the people revising it to settle,
// not for the software. Approving clears the rejection; the audit log keeps
// it. Returns the document's title.
func approveDocument(ctx context.Context, database *db.DB, claimsJSON, docID string) (string, error) {
	var (
		mayApprove bool
		title      string
		updated    bool
	)
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select knowledge.can_see_all()`).Scan(&mayApprove); err != nil {
			return err
		}
		if !mayApprove {
			return nil
		}
		var wasRejected bool
		err := tx.QueryRow(ctx, `
			update public.documents d
			set approved_at = now(),
			    approved_by_name = (select coalesce(display_name, email, '')
			                        from public.profiles where user_id = auth.uid()),
			    rejected_at = null, rejected_by_name = null, rejected_reason = null
			from (select id, rejected_at is not null as was_rejected
			      from public.documents where id = $1::uuid and approved_at is null for update) o
			where d.id = o.id
			returning d.title, o.was_rejected
		`, docID).Scan(&title, &wasRejected)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		updated = true
		detail, err := json.Marshal(map[string]any{"title": title, "after_rejection": wasRejected})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `select audit.log_event('document', $1::uuid, 'approve', $2::jsonb)`, docID, detail)
		return err
	})
	switch {
	case err != nil:
		return "", err
	case !mayApprove:
		return "", errApprovalDenied
	case !updated:
		return "", errNotPendingDoc
	}
	return title, nil
}

// rejectDocument rejects a document that awaits approval, with a reason —
// admin/supervisor only. The reason goes to the audit log in the same
// transaction, so it is kept after a revision clears the mark. Returns the title.
func rejectDocument(ctx context.Context, database *db.DB, claimsJSON, docID, reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case reason == "":
		return "", errReasonBlank
	case utf8.RuneCountInString(reason) > maxRejectReasonRunes:
		return "", errReasonOverlong
	}
	var (
		mayReject bool
		title     string
		updated   bool
	)
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select knowledge.can_see_all()`).Scan(&mayReject); err != nil {
			return err
		}
		if !mayReject {
			return nil
		}
		err := tx.QueryRow(ctx, `
			update public.documents
			set rejected_at = now(),
			    rejected_by_name = (select coalesce(display_name, email, '')
			                        from public.profiles where user_id = auth.uid()),
			    rejected_reason = $2
			where id = $1::uuid and approved_at is null and rejected_at is null
			returning title
		`, docID, reason).Scan(&title)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		updated = true
		detail, err := json.Marshal(map[string]any{"title": title, "reason": reason})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `select audit.log_event('document', $1::uuid, 'reject', $2::jsonb)`, docID, detail)
		return err
	})
	switch {
	case err != nil:
		return "", err
	case !mayReject:
		return "", errApprovalDenied
	case !updated:
		return "", errNotRejectableDoc
	}
	return title, nil
}
