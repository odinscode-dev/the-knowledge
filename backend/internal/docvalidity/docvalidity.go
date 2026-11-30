// Package docvalidity is the one definition of changing a document's validity:
// what a change may say, what the result must satisfy and how a date is
// read. The REST endpoint and the MCP tool both use it, so they cannot drift.
//
// A document has three validity fields: Valid (false = invalidated by hand),
// From (not in force before this instant) and Until (not in force after it,
// nil = unlimited). They are independent: expiry is a date passing, invalid is
// a decision.
package docvalidity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

// MaxReasonRunes caps the free-text reason a change may carry.
const MaxReasonRunes = 500

var (
	// ErrEmptyChange is returned for a change that names no field to change.
	ErrEmptyChange = errors.New("nothing to change: give valid, valid_from or valid_until")
	// ErrRange is returned when the result would end before it begins.
	ErrRange = errors.New("valid_until must be after valid_from")
	// ErrReasonTooLong is returned for a reason longer than MaxReasonRunes.
	ErrReasonTooLong = fmt.Errorf("reason is longer than %d characters", MaxReasonRunes)
)

// DateError reports a date that is not an RFC 3339 timestamp.
type DateError struct{ Value string }

func (e DateError) Error() string {
	return fmt.Sprintf("%q is not an RFC 3339 timestamp (for example 2027-03-31T23:59:59+02:00)", e.Value)
}

// Date is one date of a change. It tells apart the three things a JSON body can
// say about a field: absent (leave it), null (clear it) and a timestamp (set it).
type Date struct {
	// Set is true when the change names this date at all.
	Set bool
	// Time is the new date; nil clears it. Only meaningful when Set.
	Time *time.Time
}

// At returns a Date that sets the field to t.
func At(t time.Time) Date { return Date{Set: true, Time: &t} }

// Clear returns a Date that removes the field's value.
func Clear() Date { return Date{Set: true} }

// UnmarshalJSON reads null as "clear" and a string as an RFC 3339 timestamp.
// An absent field never reaches it, so Set stays false.
func (d *Date) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		*d = Clear()
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return DateError{Value: string(b)}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return DateError{Value: s}
	}
	*d = At(t)
	return nil
}

// Change is what a caller wants changed. A field left out stays as it is.
type Change struct {
	// Valid, when set, marks the document valid (true) or invalidated (false).
	Valid *bool
	From  Date
	Until Date
	// Reason is optional free text for the audit trail: why the document was
	// invalidated or its expiry moved.
	Reason string
}

// Empty reports whether the change names no field.
func (c Change) Empty() bool { return c.Valid == nil && !c.From.Set && !c.Until.Set }

// Validate checks what can be checked without the document: something is
// named and the reason is not too long.
func (c Change) Validate() error {
	if c.Empty() {
		return ErrEmptyChange
	}
	if utf8.RuneCountInString(c.Reason) > MaxReasonRunes {
		return ErrReasonTooLong
	}
	return nil
}

// State is a document's validity as stored.
type State struct {
	Valid bool       `json:"valid"`
	From  *time.Time `json:"valid_from"`
	Until *time.Time `json:"valid_until"`
}

// Apply returns the state after the change.
func (s State) Apply(c Change) State {
	if c.Valid != nil {
		s.Valid = *c.Valid
	}
	if c.From.Set {
		s.From = c.From.Time
	}
	if c.Until.Set {
		s.Until = c.Until.Time
	}
	return s
}

// Check reports whether the state is acceptable: a window that ends before it
// begins would never be in force.
func (s State) Check() error {
	if s.From != nil && s.Until != nil && !s.Until.After(*s.From) {
		return ErrRange
	}
	return nil
}

// Same reports whether two states are the same instant for instant.
func (s State) Same(o State) bool {
	return s.Valid == o.Valid && sameInstant(s.From, o.From) && sameInstant(s.Until, o.Until)
}

func sameInstant(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// Result is the outcome of a change: the state now in force.
type Result struct {
	State
	// Expired is true when Until has passed.
	Expired bool `json:"expired"`
	// Changed is false when the request left the stored state as it was.
	Changed bool `json:"changed"`
}

// NewResult builds the result for a state at a given moment.
func NewResult(s State, changed bool, now time.Time) Result {
	return Result{State: s, Expired: s.Until != nil && s.Until.Before(now), Changed: changed}
}

// Window is the validity a document is created with. The zero value means
// "in force from now, without an end".
type Window struct {
	From  *time.Time
	Until *time.Time
}

// Check reports whether the window is acceptable, see State.Check.
func (w Window) Check() error { return State{Valid: true, From: w.From, Until: w.Until}.Check() }
