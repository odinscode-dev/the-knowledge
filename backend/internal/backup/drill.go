package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// The restore drill (scripts/restore-drill.sh) restores the newest set into
// a scratch database and checks the result. It runs on the host (it starts
// containers), so the container and the backend only read what it wrote:
// drill-status.json next to status.json.

// DrillStatusFile is written by scripts/restore-drill.sh after every run.
const DrillStatusFile = "drill-status.json"

// DefaultDrillStaleAfter is how old the last drill may get before the dashboard
// asks for a new one: a weekly job plus a margin of four weeks.
const DefaultDrillStaleAfter = 35 * 24 * time.Hour

// DrillCheck is one line of the drill's report. Status is "ok", "FAIL" or "note".
type DrillCheck struct {
	Status string `json:"status"`
	Text   string `json:"text"`
}

// DrillStatus is the outcome of the most recent drill, as the script wrote it.
type DrillStatus struct {
	At         time.Time `json:"at"`
	Set        string    `json:"set"`
	Passed     bool      `json:"passed"`
	DurationMS int64     `json:"duration_ms"`
	// Reason is empty on success and says why the drill stopped when it could not
	// finish its checks.
	Reason string       `json:"reason,omitempty"`
	Checks []DrillCheck `json:"checks"`
}

// States of the drill as the dashboard shows them.
const (
	DrillNever  = "never"  // no drill has run
	DrillOK     = "ok"     // the last drill passed and is recent
	DrillStale  = "stale"  // it passed, but longer ago than DefaultDrillStaleAfter
	DrillFailed = "failed" // the last drill failed or its report cannot be read
)

// DrillView is the drill part of the overview.
type DrillView struct {
	State      string     `json:"state"`
	At         *time.Time `json:"at,omitempty"`
	Set        string     `json:"set,omitempty"`
	DurationMS int64      `json:"duration_ms,omitempty"`
	// Failures are the lines that failed, and Reason why the drill stopped early.
	Failures []string `json:"failures"`
	Reason   string   `json:"reason,omitempty"`
}

// ReadDrillStatus reads drill-status.json; os.ErrNotExist means no drill ever ran.
func ReadDrillStatus(dir string) (DrillStatus, error) {
	raw, err := os.ReadFile(filepath.Join(dir, DrillStatusFile))
	if err != nil {
		return DrillStatus{}, err
	}
	var s DrillStatus
	return s, json.Unmarshal(raw, &s)
}

// BuildDrillView judges the last drill: never run, failed (also when its report
// cannot be read), too old, or fine.
func BuildDrillView(dir string, now time.Time, staleAfter time.Duration) DrillView {
	view := DrillView{State: DrillNever, Failures: []string{}}
	st, err := ReadDrillStatus(dir)
	if errors.Is(err, os.ErrNotExist) {
		return view
	}
	if err != nil {
		view.State = DrillFailed
		view.Reason = "the drill report cannot be read"
		return view
	}
	at := st.At
	view.At, view.Set, view.DurationMS, view.Reason = &at, st.Set, st.DurationMS, st.Reason
	for _, c := range st.Checks {
		if c.Status == "FAIL" {
			view.Failures = append(view.Failures, c.Text)
		}
	}
	switch {
	case !st.Passed:
		view.State = DrillFailed
	case now.Sub(st.At) > staleAfter:
		view.State = DrillStale
	default:
		view.State = DrillOK
	}
	return view
}
