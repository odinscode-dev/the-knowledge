// Package backup is the backup engine behind the `backup` container and the
// read side the admin dashboard uses to show its state.
//
// A backup set is one timestamped directory holding everything needed to bring
// an installation back: a dump of the main database (users, documents, audit
// trail, storage metadata), a dump of the graph database, the stored document
// files (with the extended attributes Supabase Storage keeps their content type
// in), and the deployment's .env. Sets are written to a ".partial" directory,
// verified, and only then renamed into place, so a set that exists is a set
// that was checked. Old sets are thinned out by a grandfather-father-son rule.
package backup

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Config is the backup engine's configuration, read from the environment
// (ConfigFromEnv) so the compose file is the single place it is set.
type Config struct {
	// Dir is where backup sets are written (KS_BACKUP_DIR).
	Dir string
	// DatabaseURL is the main Postgres (KS_BACKUP_DATABASE_URL), the only source of
	// truth for users, documents and the audit trail.
	DatabaseURL string
	// GraphDatabaseURL is the Apache AGE instance (KS_BACKUP_GRAPH_DATABASE_URL). It is
	// derived data, but restoring it beats re-deriving it; empty skips it.
	GraphDatabaseURL string
	// StorageDir is the Supabase Storage file tree (KS_BACKUP_STORAGE_DIR);
	// empty skips the files.
	StorageDir string
	// DBConfigDir is the database container's /etc/postgresql-custom volume
	// (KS_BACKUP_DBCONFIG_DIR): it holds the pgsodium root key, without which
	// anything Supabase Vault encrypted cannot be read after a restore. Empty
	// skips it.
	DBConfigDir string
	// GraphDumpBin is the pg_dump used for the graph database (KS_BACKUP_GRAPH_PG_DUMP,
	// default "pg_dump"): it must match the graph server's major version, or the
	// archive will not restore cleanly into it.
	GraphDumpBin string
	// EnvFile is the deployment's .env with the secrets a restored stack needs
	// (KS_BACKUP_ENV_FILE); empty skips it.
	EnvFile string

	// SecretsKey opens the stored off-site credentials (KS_SECRETS_KEY, base64 of
	// 32 bytes); empty means no off-site copy can be made.
	SecretsKey string
	// SealKey seals the secrets inside a set (KS_BACKUP_KEY, base64 of 32 bytes).
	// Required as soon as the .env or the database config is backed up.
	SealKey string
	// RcloneBin is the rclone program for off-site copies (KS_BACKUP_RCLONE,
	// default "rclone").
	RcloneBin string

	// Hour and Minute are the daily run time in the container's local time
	// (KS_BACKUP_AT, "HH:MM").
	Hour, Minute int
	// Timezone is the zone that time is read in (TZ of the container, default UTC). The
	// dashboard can override both (schedule.go).
	Timezone string

	// Retention: how many days, ISO weeks and months to keep one set for.
	KeepDaily, KeepWeekly, KeepMonthly int
}

// ConfigFromEnv reads the configuration through getenv (os.Getenv in
// production) and validates it.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Dir:              getenv("KS_BACKUP_DIR"),
		DatabaseURL:      getenv("KS_BACKUP_DATABASE_URL"),
		GraphDatabaseURL: getenv("KS_BACKUP_GRAPH_DATABASE_URL"),
		StorageDir:       getenv("KS_BACKUP_STORAGE_DIR"),
		EnvFile:          getenv("KS_BACKUP_ENV_FILE"),
		GraphDumpBin:     getenv("KS_BACKUP_GRAPH_PG_DUMP"),
		DBConfigDir:      getenv("KS_BACKUP_DBCONFIG_DIR"),
		SecretsKey:       getenv("KS_SECRETS_KEY"),
		SealKey:          getenv("KS_BACKUP_KEY"),
		RcloneBin:        getenv("KS_BACKUP_RCLONE"),
		Timezone:         strings.TrimSpace(getenv("TZ")),
		Hour:             3,
		KeepDaily:        7,
		KeepWeekly:       4,
		KeepMonthly:      6,
	}
	if at := strings.TrimSpace(getenv("KS_BACKUP_AT")); at != "" {
		h, m, err := ParseClock(at)
		if err != nil {
			return Config{}, fmt.Errorf("KS_BACKUP_AT: %w", err)
		}
		c.Hour, c.Minute = h, m
	}
	for _, k := range []struct {
		env string
		dst *int
	}{
		{"KS_BACKUP_KEEP_DAILY", &c.KeepDaily},
		{"KS_BACKUP_KEEP_WEEKLY", &c.KeepWeekly},
		{"KS_BACKUP_KEEP_MONTHLY", &c.KeepMonthly},
	} {
		if v := strings.TrimSpace(getenv(k.env)); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return Config{}, fmt.Errorf("%s must be a non-negative integer, got %q", k.env, v)
			}
			*k.dst = n
		}
	}
	if c.KeepDaily < 1 {
		return Config{}, fmt.Errorf("KS_BACKUP_KEEP_DAILY must be at least 1: the newest backup is always kept")
	}
	if c.Dir == "" {
		return Config{}, fmt.Errorf("KS_BACKUP_DIR is required")
	}
	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("KS_BACKUP_DATABASE_URL is required")
	}
	return c, nil
}

// ParseClock parses "HH:MM" (24 hours).
func ParseClock(s string) (hour, minute int, err error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, 0, fmt.Errorf("expected HH:MM, got %q", s)
	}
	return t.Hour(), t.Minute(), nil
}
