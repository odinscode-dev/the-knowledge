package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/notify"
)

// newStatusSources wires the checks of the status endpoint to the real database, backup
// directory and embedding service. The notification engine reads the same ones.
func newStatusSources(cfg config.Config, database *db.DB) statusSources {
	return statusSources{
		Ping: func(ctx context.Context) error { return database.Pool().Ping(ctx) },
		Backup: func(ctx context.Context) (backup.Overview, error) {
			return backupOverview(ctx, database, cfg.BackupDir)
		},
		BackupSetUp: cfg.BackupDir != "",
		EmbedHealth: embedHealthCheck(cfg.EmbedURL),
	}
}

// Accounts with at least this many hidden-hit events inside this window count as a
// pattern, the defaults of the security_alerts tool.
const (
	securityPatternHours     = 24
	securityPatternThreshold = 3
)

// NewNotifier builds the engine that tells the configured webhook about problems.
// The server runs it in the background; the admin API uses
// it to send the test message. Without KS_SECRETS_KEY there is no webhook to open, and
// the engine stays idle.
func NewNotifier(cfg config.Config, logger *slog.Logger, database *db.DB) *notify.Engine {
	box, err := backup.NewSecretBox(cfg.SecretsKey)
	if err != nil {
		box = nil
	}
	status := newStatusSources(cfg, database)
	src := notify.Sources{
		Checks: func(ctx context.Context) ([]notify.Check, error) {
			report := runStatusChecks(ctx, status)
			checks := make([]notify.Check, 0, len(report.Checks))
			for _, c := range report.Checks {
				checks = append(checks, notify.Check{Name: c.Name, OK: c.OK, Skipped: c.Skipped, Detail: c.Detail})
			}
			return checks, nil
		},
		Counts: func(ctx context.Context, approvalsAfterHours, expiringWithinDays int) (notify.Counts, error) {
			var c notify.Counts
			err := database.Pool().QueryRow(ctx,
				`select waiting, expiring, security from knowledge.notification_counts($1, $2, $3, $4)`,
				approvalsAfterHours, expiringWithinDays, securityPatternHours, securityPatternThreshold,
			).Scan(&c.Waiting, &c.Expiring, &c.Security)
			return c, err
		},
		Digest: func(ctx context.Context, since time.Time, expiringDays int) (notify.Digest, error) {
			var d notify.Digest
			var departments []byte
			err := database.Pool().QueryRow(ctx,
				`select new_documents, changed_documents, expiring, waiting, curator_open, departments from knowledge.digest_counts($1, $2)`,
				since, expiringDays,
			).Scan(&d.NewDocuments, &d.ChangedDocuments, &d.Expiring, &d.Waiting, &d.CuratorOpen, &departments)
			if err != nil {
				return d, err
			}
			return d, json.Unmarshal(departments, &d.Departments)
		},
		Instance: func(ctx context.Context) string {
			var name string
			err := database.Pool().QueryRow(ctx,
				`select coalesce(nullif(company_name, ''), 'The Knowledge') from public.app_settings where id`).Scan(&name)
			if err != nil || name == "" {
				return "The Knowledge"
			}
			return name
		},
	}
	return notify.NewEngine(notify.NewStore(database.Pool(), box), src, logger)
}
