package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// StatusFile is written next to the sets after every attempt.
const StatusFile = "status.json"

// DefaultStaleAfter is how old the last success may get before the dashboard
// calls the backups stale: a daily job plus a generous margin.
const DefaultStaleAfter = 36 * time.Hour

// Status is the outcome of the most recent backup attempt.
type Status struct {
	LastAttemptAt time.Time  `json:"last_attempt_at"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	OK            bool       `json:"ok"`
	// Message is empty on success and the reason on failure.
	Message    string `json:"message,omitempty"`
	LastSet    string `json:"last_set,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	SizeBytes  int64  `json:"size_bytes"`
	// Offsite is the state of the copy to the off-site target; nil when none is
	// configured.
	Offsite *OffsiteStatus `json:"offsite,omitempty"`
	// Sets is the list of finished sets, written by the backup container as the
	// last step of every attempt. The set directories themselves are private to
	// the container (mode 0700, they hold the .env), so the backend reads this
	// index instead of the directories.
	Sets []SetSummary `json:"sets"`
}

// WriteStatus replaces status.json atomically, so a reader never sees half a
// file.
func WriteStatus(dir string, s Status) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, StatusFile+".tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, StatusFile))
}

// ReadStatus reads status.json; os.ErrNotExist means no backup ever ran.
func ReadStatus(dir string) (Status, error) {
	raw, err := os.ReadFile(filepath.Join(dir, StatusFile))
	if err != nil {
		return Status{}, err
	}
	var s Status
	return s, json.Unmarshal(raw, &s)
}

// Health values of an Overview.
const (
	HealthOK      = "ok"
	HealthStale   = "stale"
	HealthFailed  = "failed"
	HealthNever   = "never"
	HealthNoSetup = "not_configured"
)

// Overview is what the admin dashboard shows about the backups.
type Overview struct {
	// Health is one of the Health* values.
	Health string       `json:"health"`
	Status *Status      `json:"status,omitempty"`
	Sets   []SetSummary `json:"sets"`
	// TotalBytes is the disk the sets occupy together.
	TotalBytes int64 `json:"total_bytes"`
	// Offsite is the copy to the off-site target (ApplyTarget).
	Offsite OffsiteView `json:"offsite"`
	// Drill is the last restore drill (scripts/restore-drill.sh).
	Drill DrillView `json:"drill"`
	// Schedule is when the daily backup runs next; nil until the container has said.
	Schedule *ScheduleView `json:"schedule,omitempty"`
}

// BuildOverview reads the backup directory. A missing directory means backups
// are not set up (the container was never added or the mount is absent); an
// empty one means none ran yet.
func BuildOverview(dir string, now time.Time, staleAfter time.Duration) (Overview, error) {
	ov := Overview{Sets: []SetSummary{}, Offsite: OffsiteView{State: OffsiteNone}, Drill: DrillView{State: DrillNever, Failures: []string{}}}
	if dir == "" {
		ov.Health = HealthNoSetup
		return ov, nil
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		ov.Health = HealthNoSetup
		return ov, nil
	} else if err != nil {
		return ov, err
	}
	ov.Drill = BuildDrillView(dir, now, DefaultDrillStaleAfter)
	if sched, err := ReadScheduleFile(dir); err == nil {
		ov.Schedule = sched
	}
	st, err := ReadStatus(dir)
	if errors.Is(err, os.ErrNotExist) {
		ov.Health = HealthNever
		return ov, nil
	}
	if err != nil {
		return ov, err
	}
	ov.Status = &st
	if st.Sets != nil {
		ov.Sets = st.Sets
	}
	for _, s := range ov.Sets {
		ov.TotalBytes += s.SizeBytes
	}
	switch {
	case !st.OK:
		ov.Health = HealthFailed
	case st.LastSuccessAt == nil || now.Sub(*st.LastSuccessAt) > staleAfter:
		ov.Health = HealthStale
	default:
		ov.Health = HealthOK
	}
	return ov, nil
}

// States of the off-site copy as the dashboard shows them.
const (
	OffsiteNone     = "none"     // no target configured
	OffsiteDisabled = "disabled" // configured but switched off
	OffsitePending  = "pending"  // saved, not tried yet
	OffsiteOK       = "ok"
	OffsiteStale    = "stale" // last success older than DefaultStaleAfter
	OffsiteFailed   = "failed"
)

// OffsiteView is the off-site part of the overview. It never carries settings
// beyond a short label, and no secrets.
type OffsiteView struct {
	State         string     `json:"state"`
	Kind          string     `json:"kind,omitempty"`
	Label         string     `json:"label,omitempty"`
	LastAttemptAt *time.Time `json:"last_attempt_at,omitempty"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	Message       string     `json:"message,omitempty"`
	LastSet       string     `json:"last_set,omitempty"`
	RemoteSets    int        `json:"remote_sets"`
	RemoteBytes   int64      `json:"remote_bytes"`
}

// ApplyTarget fills ov.Offsite from the configured target (nil = none) and the
// copy status the container recorded.
func (ov *Overview) ApplyTarget(pub *PublicTarget, now time.Time, staleAfter time.Duration) {
	ov.Offsite = OffsiteView{State: OffsiteNone}
	if pub == nil {
		return
	}
	ov.Offsite.Kind = pub.Kind
	ov.Offsite.Label = Target{Kind: pub.Kind, Settings: pub.Settings}.Label()
	if !pub.Enabled {
		ov.Offsite.State = OffsiteDisabled
		return
	}
	var st *OffsiteStatus
	if ov.Status != nil {
		st = ov.Status.Offsite
	}
	if st == nil || pub.UpdatedAt.After(st.TargetUpdatedAt) {
		ov.Offsite.State = OffsitePending
		return
	}
	attempt := st.LastAttemptAt
	ov.Offsite.LastAttemptAt, ov.Offsite.LastSuccessAt = &attempt, st.LastSuccessAt
	ov.Offsite.Message, ov.Offsite.LastSet = st.Message, st.LastSet
	ov.Offsite.RemoteSets, ov.Offsite.RemoteBytes = st.RemoteSets, st.RemoteBytes
	switch {
	case !st.OK:
		ov.Offsite.State = OffsiteFailed
	case st.LastSuccessAt == nil || now.Sub(*st.LastSuccessAt) > staleAfter:
		ov.Offsite.State = OffsiteStale
	default:
		ov.Offsite.State = OffsiteOK
	}
}
