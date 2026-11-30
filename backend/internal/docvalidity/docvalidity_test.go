package docvalidity

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDateJSON(t *testing.T) {
	var body struct {
		From  Date `json:"from"`
		Until Date `json:"until"`
	}
	if err := json.Unmarshal([]byte(`{"until":"2027-03-31T23:59:59+02:00"}`), &body); err != nil {
		t.Fatal(err)
	}
	if body.From.Set {
		t.Error("an absent date must stay unset")
	}
	if !body.Until.Set || body.Until.Time == nil || !body.Until.Time.Equal(mustTime(t, "2027-03-31T21:59:59Z")) {
		t.Errorf("until = %+v", body.Until)
	}

	body = struct {
		From  Date `json:"from"`
		Until Date `json:"until"`
	}{}
	if err := json.Unmarshal([]byte(`{"until":null}`), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Until.Set || body.Until.Time != nil {
		t.Errorf("null must clear the date, got %+v", body.Until)
	}
}

func TestDateJSONRejects(t *testing.T) {
	for _, raw := range []string{`{"until":"2027-03-31"}`, `{"until":"morgen"}`, `{"until":42}`, `{"until":true}`} {
		var body struct {
			Until Date `json:"until"`
		}
		err := json.Unmarshal([]byte(raw), &body)
		var de DateError
		if !errors.As(err, &de) {
			t.Errorf("%s: err = %v, want a DateError", raw, err)
		}
	}
}

func TestChangeValidate(t *testing.T) {
	yes := true
	if err := (Change{}).Validate(); !errors.Is(err, ErrEmptyChange) {
		t.Errorf("empty change: %v", err)
	}
	if err := (Change{Reason: "x"}).Validate(); !errors.Is(err, ErrEmptyChange) {
		t.Errorf("a reason alone is no change: %v", err)
	}
	if err := (Change{Valid: &yes}).Validate(); err != nil {
		t.Errorf("valid alone: %v", err)
	}
	if err := (Change{Until: Clear()}).Validate(); err != nil {
		t.Errorf("clearing a date is a change: %v", err)
	}
	long := Change{Valid: &yes, Reason: strings.Repeat("ä", MaxReasonRunes+1)}
	if err := long.Validate(); !errors.Is(err, ErrReasonTooLong) {
		t.Errorf("long reason: %v", err)
	}
	ok := Change{Valid: &yes, Reason: strings.Repeat("ä", MaxReasonRunes)}
	if err := ok.Validate(); err != nil {
		t.Errorf("reason at the limit counts characters, not bytes: %v", err)
	}
}

func TestStateApply(t *testing.T) {
	from, until := mustTime(t, "2026-01-01T00:00:00Z"), mustTime(t, "2026-12-31T00:00:00Z")
	cur := State{Valid: true, From: &from, Until: &until}
	no := false

	if got := cur.Apply(Change{Valid: &no}); got.Valid || got.From != &from || got.Until != &until {
		t.Errorf("invalidate must leave the dates: %+v", got)
	}
	next := mustTime(t, "2027-12-31T00:00:00Z")
	got := cur.Apply(Change{Until: At(next)})
	if !got.Valid || got.From != &from || !got.Until.Equal(next) {
		t.Errorf("extend: %+v", got)
	}
	if got := cur.Apply(Change{Until: Clear()}); got.Until != nil || got.From != &from {
		t.Errorf("clear until: %+v", got)
	}
	if cur.Until != &until {
		t.Error("Apply must not modify the receiver")
	}
}

func TestStateCheck(t *testing.T) {
	a, b := mustTime(t, "2026-01-01T00:00:00Z"), mustTime(t, "2026-06-01T00:00:00Z")
	cases := []struct {
		name string
		s    State
		ok   bool
	}{
		{"no dates", State{Valid: true}, true},
		{"only from", State{From: &a}, true},
		{"only until", State{Until: &a}, true},
		{"until after from", State{From: &a, Until: &b}, true},
		{"until before from", State{From: &b, Until: &a}, false},
		{"until equals from", State{From: &a, Until: &a}, false},
	}
	for _, c := range cases {
		err := c.s.Check()
		if c.ok != (err == nil) {
			t.Errorf("%s: err = %v", c.name, err)
		}
		if !c.ok && !errors.Is(err, ErrRange) {
			t.Errorf("%s: err = %v, want ErrRange", c.name, err)
		}
	}
}

func TestStateSame(t *testing.T) {
	a := mustTime(t, "2026-06-01T12:00:00+02:00")
	b := mustTime(t, "2026-06-01T10:00:00Z")
	if !(State{Valid: true, Until: &a}).Same(State{Valid: true, Until: &b}) {
		t.Error("the same instant in another zone is the same state")
	}
	if (State{Valid: true, Until: &a}).Same(State{Valid: true}) {
		t.Error("a date against none differs")
	}
	if (State{Valid: true}).Same(State{Valid: false}) {
		t.Error("valid differs")
	}
}

func TestNewResultExpired(t *testing.T) {
	now := mustTime(t, "2026-09-30T10:00:00Z")
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	if !NewResult(State{Valid: true, Until: &past}, true, now).Expired {
		t.Error("a past until is expired")
	}
	if NewResult(State{Valid: true, Until: &future}, true, now).Expired {
		t.Error("a future until is not expired")
	}
	if NewResult(State{Valid: true}, true, now).Expired {
		t.Error("no until never expires")
	}
}
