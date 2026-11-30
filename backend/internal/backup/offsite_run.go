package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

// OffsiteStatus is the outcome of the most recent copy to the target, kept in
// status.json next to the local sets' status. The dashboard reads it there; the
// backend cannot run rclone itself.
type OffsiteStatus struct {
	// TargetUpdatedAt is the version of the target settings this attempt used;
	// settings saved later are still "pending" until the next attempt.
	TargetUpdatedAt time.Time  `json:"target_updated_at"`
	LastAttemptAt   time.Time  `json:"last_attempt_at"`
	LastSuccessAt   *time.Time `json:"last_success_at,omitempty"`
	OK              bool       `json:"ok"`
	Message         string     `json:"message,omitempty"`
	// LastSet is the newest set known to be at the target.
	LastSet     string `json:"last_set,omitempty"`
	RemoteSets  int    `json:"remote_sets"`
	RemoteBytes int64  `json:"remote_bytes"`
}

// OffsiteRunner copies finished sets to the configured target.
type OffsiteRunner struct {
	B   *Backup
	Q   Querier
	Box *SecretBox // nil when KS_SECRETS_KEY is not set
	R   Rclone
}

// SyncNow copies to the target if one is configured and enabled, then records
// the outcome. A target that does not work is a recorded failure, not an error
// of the caller: the local backups are fine either way.
func (r *OffsiteRunner) SyncNow(ctx context.Context) error {
	dir := r.B.Cfg.Dir
	unlock, err := LockDir(dir)
	if err != nil {
		return err
	}
	defer unlock()

	pub, err := LoadPublic(ctx, r.Q)
	if err != nil {
		return fmt.Errorf("reading the off-site target: %w", err)
	}
	if err := ClearSyncRequest(ctx, r.Q); err != nil {
		r.B.Log.Warn("clearing the copy request failed", "err", err)
	}
	st, _ := ReadStatus(dir)
	if pub == nil || !pub.Enabled {
		if st.Offsite != nil {
			st.Offsite = nil
			return WriteStatus(dir, st)
		}
		return nil
	}

	prev := st.Offsite
	attempt := &OffsiteStatus{TargetUpdatedAt: pub.UpdatedAt, LastAttemptAt: r.B.Now().UTC()}
	if prev != nil {
		attempt.LastSuccessAt, attempt.LastSet = prev.LastSuccessAt, prev.LastSet
		attempt.RemoteSets, attempt.RemoteBytes = prev.RemoteSets, prev.RemoteBytes
	}
	res, err := r.sync(ctx)
	if err != nil {
		attempt.Message = err.Error()
		r.B.Log.Error("off-site copy failed", "err", err)
	} else {
		now := r.B.Now().UTC()
		attempt.OK, attempt.Message, attempt.LastSuccessAt = true, "", &now
		attempt.RemoteSets, attempt.RemoteBytes = res.RemoteSets, res.RemoteBytes
		if sets, _ := ListSets(dir); len(sets) > 0 {
			attempt.LastSet = sets[0].Name
		}
		r.B.Log.Info("off-site copy finished", "copied", res.Copied, "removed", res.Removed,
			"remote_sets", res.RemoteSets, "remote_bytes", res.RemoteBytes)
	}
	st, _ = ReadStatus(dir) // the local run may have written in between; we hold the lock, so this is current
	st.Offsite = attempt
	return WriteStatus(dir, st)
}

func (r *OffsiteRunner) sync(ctx context.Context) (OffsiteResult, error) {
	if r.Box == nil {
		return OffsiteResult{}, ErrNoSecretsKey
	}
	t, err := LoadTarget(ctx, r.Q, r.Box)
	if err != nil {
		return OffsiteResult{}, err
	}
	if t == nil {
		return OffsiteResult{}, errors.New("the off-site target was removed")
	}
	sets, err := ListSets(r.B.Cfg.Dir)
	if err != nil {
		return OffsiteResult{}, err
	}
	o := &Offsite{R: r.R, Cfg: r.B.Cfg}
	return o.Sync(ctx, t.Target, sets)
}

// Wanted reports whether a copy should run now: the admin asked for one, the
// saved settings were never tried, or the last success is older than the
// backup rhythm allows (a copy that failed overnight is retried).
func (r *OffsiteRunner) Wanted(ctx context.Context, now time.Time) (bool, error) {
	pub, err := LoadPublic(ctx, r.Q)
	if err != nil || pub == nil || !pub.Enabled {
		return false, err
	}
	var requested bool
	if err := r.Q.QueryRow(ctx, `select sync_requested from auth_admin.backup_target`).Scan(&requested); err != nil {
		return false, err
	}
	if requested {
		return true, nil
	}
	st, err := ReadStatus(r.B.Cfg.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if st.Offsite == nil || pub.UpdatedAt.After(st.Offsite.TargetUpdatedAt) {
		return true, nil
	}
	return !st.Offsite.OK && now.Sub(st.Offsite.LastAttemptAt) > offsiteRetryAfter, nil
}

// offsiteRetryAfter spaces the retries of a failing copy so a dead target is
// not hammered every poll.
const offsiteRetryAfter = 15 * time.Minute
