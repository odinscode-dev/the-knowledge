package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

// minMonitorTokenLength is the shortest KS_MONITOR_TOKEN accepted. `openssl rand -hex 24`
// gives 48 characters; anything under half of that is too guessable for a bearer secret.
const minMonitorTokenLength = 24

// statusCheckTimeout bounds every single check, so one hanging dependency turns into a
// failed line in the answer and not into a monitor that times out without saying why.
const statusCheckTimeout = 4 * time.Second

// statusCheck is one line of the monitoring answer. Detail is a short reason in English
// for the operator who reads it in the monitor; it never carries document content, names
// or secrets.
type statusCheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Skipped bool   `json:"skipped,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// statusReport is the body of GET /api/v1/status.
type statusReport struct {
	// Status is "ok" when every check that ran passed, otherwise "failing".
	Status string        `json:"status"`
	Checks []statusCheck `json:"checks"`
}

// statusSources is what the checks look at. The server wires the real ones; tests replace them.
type statusSources struct {
	Ping        func(ctx context.Context) error
	Backup      func(ctx context.Context) (backup.Overview, error)
	BackupSetUp bool // KS_BACKUP_DIR is set: backups are part of this deployment
	EmbedHealth func(ctx context.Context) error
	Now         func() time.Time
}

// statusHandler serves GET /api/v1/status for an uptime monitor (Uptime Kuma and the like).
// It answers 200 when everything that matters is in order and 503 when something is not,
// with the reasons in the body. It is guarded by a token of its own (KS_MONITOR_TOKEN) that
// opens this one endpoint and nothing else; it is not a user account. Without a token the
// endpoint does not exist (404).
func statusHandler(token string, src statusSources) http.HandlerFunc {
	want := sha256.Sum256([]byte(token))
	return func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			writeError(w, http.StatusNotFound, errEndpointNotFound)
			return
		}
		got, ok := bearerToken(r)
		sum := sha256.Sum256([]byte(got))
		// Hashing first makes both sides the same length, so the comparison takes the
		// same time whatever was sent.
		if !ok || subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
			unauthorized(w)
			return
		}
		report := runStatusChecks(r.Context(), src)
		w.Header().Set("Cache-Control", "no-store")
		code := http.StatusOK
		if report.Status != "ok" {
			code = http.StatusServiceUnavailable
		}
		writeJSON(w, code, report)
	}
}

// runStatusChecks runs the checks side by side and keeps their order in the answer.
func runStatusChecks(ctx context.Context, src statusSources) statusReport {
	now := src.Now
	if now == nil {
		now = time.Now
	}
	// The backup and off-site lines come from the same reading; it is done once.
	var (
		once     sync.Once
		overview backup.Overview
		readErr  error
	)
	read := func(ctx context.Context) (backup.Overview, error) {
		once.Do(func() { overview, readErr = src.Backup(ctx) })
		return overview, readErr
	}
	runners := []func(context.Context) statusCheck{
		func(ctx context.Context) statusCheck {
			if err := src.Ping(ctx); err != nil {
				return statusCheck{Name: "database", Detail: "the database does not answer"}
			}
			return statusCheck{Name: "database", OK: true}
		},
		func(ctx context.Context) statusCheck {
			ov, err := read(ctx)
			return evaluateBackup(ov, err, src.BackupSetUp, now())
		},
		func(ctx context.Context) statusCheck {
			ov, err := read(ctx)
			if err != nil {
				return statusCheck{Name: "offsite", Detail: "the backup status cannot be read"}
			}
			return evaluateOffsite(ov.Offsite, now())
		},
		func(ctx context.Context) statusCheck {
			ov, err := read(ctx)
			if err != nil {
				return statusCheck{Name: "restore_drill", Detail: "the backup status cannot be read"}
			}
			return evaluateDrill(ov, now())
		},
		func(ctx context.Context) statusCheck {
			if err := src.EmbedHealth(ctx); err != nil {
				return statusCheck{Name: "embeddings", Detail: "the embedding service does not answer"}
			}
			return statusCheck{Name: "embeddings", OK: true}
		},
	}
	checks := make([]statusCheck, len(runners))
	var wg sync.WaitGroup
	for i, run := range runners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, statusCheckTimeout)
			defer cancel()
			checks[i] = run(cctx)
		}()
	}
	wg.Wait()
	report := statusReport{Status: "ok", Checks: checks}
	for _, c := range checks {
		if !c.OK && !c.Skipped {
			report.Status = "failing"
		}
	}
	return report
}

// evaluateBackup judges the local backups from what the backup container reported.
func evaluateBackup(ov backup.Overview, err error, setUp bool, now time.Time) statusCheck {
	const name = "backup"
	if err != nil {
		return statusCheck{Name: name, Detail: "the backup status cannot be read"}
	}
	switch ov.Health {
	case backup.HealthOK:
		return statusCheck{Name: name, OK: true, Detail: lastSuccessText(ov.Status, now)}
	case backup.HealthNoSetup:
		if !setUp {
			return statusCheck{Name: name, OK: true, Skipped: true, Detail: "backups are not part of this deployment"}
		}
		return statusCheck{Name: name, Detail: "the backup directory is missing"}
	case backup.HealthNever:
		return statusCheck{Name: name, Detail: "no backup has run yet"}
	case backup.HealthStale:
		return statusCheck{Name: name, Detail: "the last backup is too old: " + lastSuccessText(ov.Status, now)}
	case backup.HealthFailed:
		return statusCheck{Name: name, Detail: "the last backup failed" + messageSuffix(ov.Status)}
	default:
		return statusCheck{Name: name, Detail: "unknown backup state " + ov.Health}
	}
}

// evaluateOffsite judges the copy to the off-site target. No target, or one switched off, is
// not a failure: the operator chose it.
func evaluateOffsite(o backup.OffsiteView, now time.Time) statusCheck {
	const name = "offsite"
	switch o.State {
	case "", backup.OffsiteNone, backup.OffsiteDisabled:
		return statusCheck{Name: name, OK: true, Skipped: true, Detail: "no off-site copy configured"}
	case backup.OffsitePending:
		return statusCheck{Name: name, OK: true, Detail: "target saved, first copy still to come"}
	case backup.OffsiteOK:
		return statusCheck{Name: name, OK: true, Detail: agoText("last copy", o.LastSuccessAt, now)}
	case backup.OffsiteStale:
		return statusCheck{Name: name, Detail: "the last copy is too old: " + agoText("last copy", o.LastSuccessAt, now)}
	case backup.OffsiteFailed:
		return statusCheck{Name: name, Detail: "the last copy failed" + shortMessage(o.Message)}
	default:
		return statusCheck{Name: name, Detail: "unknown off-site state " + o.State}
	}
}

func lastSuccessText(st *backup.Status, now time.Time) string {
	if st == nil {
		return "no success recorded"
	}
	return agoText("last success", st.LastSuccessAt, now)
}

func messageSuffix(st *backup.Status) string {
	if st == nil {
		return ""
	}
	return shortMessage(st.Message)
}

func shortMessage(m string) string {
	if m == "" {
		return ""
	}
	if len(m) > 200 {
		m = m[:200] + "…"
	}
	return ": " + m
}

func agoText(label string, t *time.Time, now time.Time) string {
	if t == nil {
		return "no success recorded"
	}
	d := now.Sub(*t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%s %d min ago", label, int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%s %d h ago", label, int(d.Hours()))
	default:
		return fmt.Sprintf("%s %d days ago", label, int(d.Hours()/24))
	}
}

// embedHealthURL turns the /embed endpoint of the embedding service (KS_EMBED_URL) into its
// /health endpoint (Text Embeddings Inference answers 200 there once the model is loaded).
func embedHealthURL(embedURL string) (string, error) {
	u, err := url.Parse(embedURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("KS_EMBED_URL %q is not an absolute URL", embedURL)
	}
	u.Path, u.RawQuery, u.Fragment = "/health", "", ""
	return u.String(), nil
}

// embedHealthCheck returns the check that asks the embedding service whether it is ready.
func embedHealthCheck(embedURL string) func(ctx context.Context) error {
	healthURL, urlErr := embedHealthURL(embedURL)
	client := &http.Client{Timeout: statusCheckTimeout}
	return func(ctx context.Context) error {
		if urlErr != nil {
			return urlErr
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("embedding service answered %d", resp.StatusCode)
		}
		return nil
	}
}

// evaluateDrill judges the last restore drill (scripts/restore-drill.sh). A drill that
// never ran is not a failure: the weekly timer is the operator's choice. One that ran and then
// stopped, or failed, is.
func evaluateDrill(ov backup.Overview, now time.Time) statusCheck {
	const name = "restore_drill"
	if ov.Health == backup.HealthNoSetup {
		return statusCheck{Name: name, OK: true, Skipped: true, Detail: "backups are not part of this deployment"}
	}
	d := ov.Drill
	switch d.State {
	case "", backup.DrillNever:
		return statusCheck{Name: name, OK: true, Skipped: true, Detail: "no restore drill has run yet"}
	case backup.DrillOK:
		return statusCheck{Name: name, OK: true, Detail: agoText("last drill passed", d.At, now)}
	case backup.DrillStale:
		return statusCheck{Name: name, Detail: "the last restore drill is too old: " + agoText("it passed", d.At, now)}
	default:
		detail := d.Reason
		if len(d.Failures) > 0 {
			detail = d.Failures[0]
		}
		return statusCheck{Name: name, Detail: "the last restore drill failed" + shortMessage(detail)}
	}
}
