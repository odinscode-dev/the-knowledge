// Package eval measures TK's search against the gold set.
// Check, here, looks after the gold set itself: is every expected document still there and
// still an answer, as far as the token can tell.
package eval

import (
	"context"
	"fmt"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/censor/gold"
	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
)

// DocState is what became of an expected document.
type DocState string

// The states. Gone, Invalid, Expired, NotInForce and Draft make a question orphaned: the gold
// set expects what is no answer any more, which is the gold set's fault, not the search's.
// NotVisible is the token's view: the document may be fine, the token may not read it.
const (
	DocOK         DocState = "ok"
	DocGone       DocState = "gone"
	DocInvalid    DocState = "invalid"
	DocExpired    DocState = "expired"
	DocNotInForce DocState = "not_in_force"
	DocDraft      DocState = "draft"
	DocNotVisible DocState = "not_visible"
)

// DocCheck is one expected document as the token sees it.
type DocCheck struct {
	ID    string   `json:"id"`
	State DocState `json:"state"`
	Title string   `json:"title,omitempty"`
	// Detail is the reason an admin gave when invalidating, the end of validity and so on.
	Detail string `json:"detail,omitempty"`
}

// QuestionState sums up a question's expected documents.
type QuestionState string

// The question states. A question is orphaned when none of its documents is an answer any
// more, partly orphaned when some are not; not visible when the token reads none of them.
const (
	QuestionOK           QuestionState = "ok"
	QuestionPartOrphaned QuestionState = "partly_orphaned"
	QuestionOrphaned     QuestionState = "orphaned"
	QuestionNotVisible   QuestionState = "not_visible"
)

// QuestionCheck is one question whose documents are not all fine.
type QuestionCheck struct {
	ID        string        `json:"id"`
	State     QuestionState `json:"state"`
	Documents []DocCheck    `json:"documents"`
}

// CheckReport is the state of a gold set against one instance.
type CheckReport struct {
	Instance string `json:"instance"`
	BaseURL  string `json:"base_url"`
	ReadsAs  string `json:"reads_as"`
	Role     string `json:"role"`
	// SeesAll is true for an admin or supervisor token: it tells a gone document from one it
	// may not read. Any other token cannot (TK answers both with the same 404).
	SeesAll   bool            `json:"sees_all"`
	CheckedAt time.Time       `json:"checked_at"`
	Questions int             `json:"questions"`
	Documents int             `json:"documents"`
	Problems  []QuestionCheck `json:"problems"`
}

// Clean reports whether every question's documents are fine.
func (r CheckReport) Clean() bool { return len(r.Problems) == 0 }

// Check reads every document the set expects, once each, and reports the questions whose
// documents are not all fine. It refuses a set written for another instance.
func Check(ctx context.Context, c *tk.Client, set gold.Set, now time.Time) (CheckReport, error) {
	if set.Instance != c.Instance() {
		return CheckReport{}, fmt.Errorf("the gold set is for %q, the client reads %q", set.Instance, c.Instance())
	}
	me, err := c.Me(ctx)
	if err != nil {
		return CheckReport{}, err
	}
	report := CheckReport{
		Instance: c.Instance(), BaseURL: c.BaseURL(), ReadsAs: me.UserID, Role: me.Role,
		SeesAll: me.Role == "admin" || me.Role == "supervisor", CheckedAt: now.UTC(),
		Questions: len(set.Questions), Problems: []QuestionCheck{},
	}
	docs := map[string]DocCheck{}
	for _, id := range set.Documents() {
		d, err := c.Document(ctx, id)
		switch {
		case tk.IsNotFound(err):
			state := DocNotVisible
			if report.SeesAll {
				state = DocGone
			}
			docs[id] = DocCheck{ID: id, State: state}
		case err != nil:
			return CheckReport{}, err
		default:
			docs[id] = judge(d, now)
		}
	}
	report.Documents = len(docs)
	for _, q := range set.Questions {
		if len(q.Expect) == 0 {
			continue
		}
		var checks []DocCheck
		ok, hidden := 0, 0
		for _, id := range q.Expect {
			d := docs[id]
			checks = append(checks, d)
			switch d.State {
			case DocOK:
				ok++
			case DocNotVisible:
				hidden++
			}
		}
		if ok == len(q.Expect) {
			continue
		}
		state := QuestionPartOrphaned
		switch {
		case hidden == len(q.Expect):
			state = QuestionNotVisible
		case ok == 0 && hidden == 0:
			state = QuestionOrphaned
		}
		report.Problems = append(report.Problems, QuestionCheck{ID: q.ID, State: state, Documents: checks})
	}
	return report, nil
}

// judge tells whether a document the token reads is still an answer. A pending or rejected
// draft is none: only its creator and the staff see it.
func judge(d doclist.Detail, now time.Time) DocCheck {
	c := DocCheck{ID: d.DocumentID, Title: d.Title, State: DocOK}
	switch {
	case !d.Valid:
		c.State = DocInvalid
		if d.InvalidatedReason != nil {
			c.Detail = *d.InvalidatedReason
		}
	case d.Expired:
		c.State = DocExpired
		if d.ValidUntil != nil {
			c.Detail = "valid until " + d.ValidUntil.UTC().Format(time.DateOnly)
		}
	case d.ValidFrom != nil && d.ValidFrom.After(now):
		c.State = DocNotInForce
		c.Detail = "valid from " + d.ValidFrom.UTC().Format(time.DateOnly)
	case d.Status != "approved":
		c.State = DocDraft
		c.Detail = d.Status
	}
	return c
}
