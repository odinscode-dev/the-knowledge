package mcp

import (
	"fmt"
	"time"
)

// rejectionNote says in words that an admin/supervisor rejected the document and
// why, and what puts it back on the way to approval; empty for a document that
// is not rejected.
func rejectionNote(d DocumentSummary) string {
	if !d.Rejected {
		return ""
	}
	note := "rejected"
	if d.RejectedAt != nil {
		note += " on " + d.RejectedAt.Format(time.RFC3339)
	}
	if d.RejectedByName != nil && *d.RejectedByName != "" {
		note += " by " + *d.RejectedByName
	}
	if d.RejectedReason != nil && *d.RejectedReason != "" {
		note += fmt.Sprintf(", reason: %q", *d.RejectedReason)
	}
	return note + ". Revise it (update_knowledge, its creator or an admin/supervisor): the revision puts it back to waiting for approval."
}

// draftMark is the short marker after a document that is not approved yet:
// "pending" while it waits for a decision, "rejected" once it was rejected.
func draftMark(d DocumentSummary) string {
	switch {
	case d.Approved:
		return ""
	case d.Rejected:
		return ", rejected"
	default:
		return ", pending"
	}
}

// resultMark is what a search hit says about its document's approval status,
// after the ids: nothing for an approved document, ", pending" while it waits for a
// decision, ", rejected" once it was rejected.
func resultMark(approved, rejected bool) string {
	return draftMark(DocumentSummary{Approved: approved, Rejected: rejected})
}

// statusNote tells the agent what a write's status means for the document:
// nothing for an approved one, the way forward for one that waits.
func statusNote(status string) string {
	if status == "pending" {
		return " It waits for approval by an admin or supervisor and is visible to its creator and to admins/supervisors until then."
	}
	return ""
}
