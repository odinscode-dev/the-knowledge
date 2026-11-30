// Package docfilter is the one definition of the document filters the list
// (internal/doclist) and the search (internal/search) share: a
// document's approval status, its validity and whether it has attachments.
// Both packages build their WHERE clause from Filter.SQL, so browsing and
// searching mean exactly the same by "awaiting approval" or "expiring", and a
// count taken from one matches the list shown by the other.
//
// A filter only ever narrows what row-level security already lets the caller
// see; it never widens it.
package docfilter

import (
	"errors"
	"fmt"
)

// Status filters by approval.
type Status string

const (
	// StatusAny applies no approval filter.
	StatusAny Status = ""
	// StatusApproved keeps approved documents.
	StatusApproved Status = "approved"
	// StatusPending keeps drafts awaiting approval — not the rejected ones, which
	// are waiting for their revision, not for a decision. Who sees a draft at all is
	// row-level security's business: its creator and admin/supervisor.
	StatusPending Status = "pending"
	// StatusRejected keeps drafts an admin/supervisor rejected and that still
	// await their revision. A revision puts a document back to pending.
	StatusRejected Status = "rejected"
)

// Validity filters by a document's validity.
type Validity string

const (
	// ValidityAny applies no validity filter.
	ValidityAny Validity = ""
	// ValidityCurrent keeps documents in force now: not invalidated by hand,
	// already valid, and not past their valid_until.
	ValidityCurrent Validity = "current"
	// ValidityExpiring keeps documents in force whose valid_until falls within
	// the next ExpiringDays days — the same set GET /documents/expiring returns
	// for that many days.
	ValidityExpiring Validity = "expiring"
	// ValidityExpired keeps documents past their valid_until.
	ValidityExpired Validity = "expired"
	// ValidityInvalid keeps documents invalidated by hand.
	ValidityInvalid Validity = "invalid"
	// ValidityLapsed keeps documents that no longer apply: past their valid_until or
	// invalidated by hand, either or both.
	ValidityLapsed Validity = "lapsed"
)

// ExpiringDays is how far ahead ValidityExpiring looks.
const ExpiringDays = 30

// Attachments filters by whether a document has attached files.
type Attachments string

const (
	// AttachmentsAny applies no attachment filter.
	AttachmentsAny Attachments = ""
	// AttachmentsWith keeps documents with at least one attachment.
	AttachmentsWith Attachments = "with"
	// AttachmentsWithout keeps documents without any.
	AttachmentsWithout Attachments = "without"
)

var (
	// ErrInvalidStatus is returned for a status other than the Status constants.
	ErrInvalidStatus = errors.New("invalid status filter")
	// ErrInvalidValidity is returned for a validity other than the Validity constants.
	ErrInvalidValidity = errors.New("invalid validity filter")
	// ErrInvalidAttachments is returned for a value other than the Attachments constants.
	ErrInvalidAttachments = errors.New("invalid attachments filter")
)

// Filter is the three filters together; the zero value filters nothing.
type Filter struct {
	Status      Status
	Validity    Validity
	Attachments Attachments
}

// Parse reads the three filters from their text form, as a caller sends them.
// Empty means no filter.
func Parse(status, validity, attachments string) (Filter, error) {
	f := Filter{Status: Status(status), Validity: Validity(validity), Attachments: Attachments(attachments)}
	switch f.Status {
	case StatusAny, StatusApproved, StatusPending, StatusRejected:
	default:
		return Filter{}, ErrInvalidStatus
	}
	switch f.Validity {
	case ValidityAny, ValidityCurrent, ValidityExpiring, ValidityExpired, ValidityInvalid, ValidityLapsed:
	default:
		return Filter{}, ErrInvalidValidity
	}
	switch f.Attachments {
	case AttachmentsAny, AttachmentsWith, AttachmentsWithout:
	default:
		return Filter{}, ErrInvalidAttachments
	}
	return f, nil
}

// SQL is the condition for the three filters on public.documents aliased d,
// reading them from three text parameters starting at $first (status,
// validity, attachments; ” for none). Pass Args() in the same position.
// The values are compared as parameters, never spliced into the text, so
// building the clause is not an injection path.
//
// The hybrid search runs in the database function knowledge.search_chunks
// (migrations/0039_search_function.sql), which holds a COPY of this condition
// with ExpiringDays written out. Change both together; the search filter tests
// in internal/rlstest (docfilter_test.go) run through the function.
func SQL(first int) string {
	s, v, a := first, first+1, first+2
	return fmt.Sprintf(`(
	  ($%[1]d::text = ''
	   or ($%[1]d::text = 'approved' and d.approved_at is not null)
	   or ($%[1]d::text = 'pending' and d.approved_at is null and d.rejected_at is null)
	   or ($%[1]d::text = 'rejected' and d.rejected_at is not null))
	  and ($%[2]d::text = ''
	   or ($%[2]d::text = 'current' and d.valid
	       and (d.valid_from is null or d.valid_from <= now())
	       and (d.valid_until is null or d.valid_until >= now()))
	   or ($%[2]d::text = 'expiring' and d.valid
	       and d.valid_until is not null
	       and d.valid_until >= now()
	       and d.valid_until <= now() + make_interval(days => %[4]d))
	   or ($%[2]d::text = 'expired' and d.valid_until is not null and d.valid_until < now())
	   or ($%[2]d::text = 'invalid' and not d.valid)
	   or ($%[2]d::text = 'lapsed' and (not d.valid or (d.valid_until is not null and d.valid_until < now()))))
	  and ($%[3]d::text = ''
	   or ($%[3]d::text = 'with' and exists (
	       select 1 from public.document_attachments da where da.document_id = d.id))
	   or ($%[3]d::text = 'without' and not exists (
	       select 1 from public.document_attachments da where da.document_id = d.id)))
	)`, s, v, a, ExpiringDays)
}

// Args are the three parameter values SQL reads, in its order.
func (f Filter) Args() []any {
	return []any{string(f.Status), string(f.Validity), string(f.Attachments)}
}

// StatusOf names where a document stands: approved, rejected (an admin/supervisor
// sent it back and it awaits revision) or pending (waits for a decision). The
// one word every API and tool reports.
func StatusOf(approved, rejected bool) Status {
	switch {
	case approved:
		return StatusApproved
	case rejected:
		return StatusRejected
	default:
		return StatusPending
	}
}
