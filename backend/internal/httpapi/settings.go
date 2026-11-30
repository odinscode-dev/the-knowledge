package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// maxCompanyNameLength keeps the header a label, not a sentence — same
// reasoning as maxEntityNameLength (naming.go), a looser cap since a company
// name is free text, not an identifier.
const maxCompanyNameLength = 120

// maxTrashRetentionDays mirrors the check on app_settings.trash_retention_days.
const maxTrashRetentionDays = 3650

// minCuratorIntervalHours and maxCuratorIntervalHours mirror the check on
// app_settings.curator_interval_hours.
const (
	minCuratorIntervalHours = 1
	maxCuratorIntervalHours = 168
)

// settings mirrors public.app_settings — the installation-wide switches.
// CompanyName is "" when unset, meaning the frontend falls back to its own
// default header text.
type settings struct {
	ApprovalRequired bool   `json:"approval_required"`
	CompanyName      string `json:"company_name"`
	// DefaultLanguage is the interface language for everyone who has not picked
	// their own.
	DefaultLanguage string `json:"default_language"`
	// TrashRetentionDays is how long a deleted document stays in the trash before it
	// is removed for good; 0 removes it at once.
	TrashRetentionDays int `json:"trash_retention_days"`
	// BackupAt ("HH:MM") and BackupTimezone (an IANA name) set when the daily backup
	// runs; "" means what the .env says (KS_BACKUP_AT, TZ of the container).
	BackupAt       string `json:"backup_at"`
	BackupTimezone string `json:"backup_timezone"`
	// CuratorEnabled switches the curator on or off; CuratorIntervalHours is how often it
	// runs.
	CuratorEnabled       bool `json:"curator_enabled"`
	CuratorIntervalHours int  `json:"curator_interval_hours"`
}

// settingsGetHandler returns the current settings (readable by everyone, so the
// UI can reflect whether new uploads need approval).
func settingsGetHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		s, err := readSettings(r.Context(), database, principal.ClaimsJSON)
		if err != nil {
			logger.Error("settings read failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, s)
	}
}

// settingsUpdateBody is a partial patch: an absent field is left unchanged, so
// toggling approval_required does not wipe a company_name set moments earlier
// (and vice versa) — each caller sends only the field it changed.
type settingsUpdateBody struct {
	ApprovalRequired     *bool   `json:"approval_required"`
	CompanyName          *string `json:"company_name"`
	DefaultLanguage      *string `json:"default_language"`
	TrashRetentionDays   *int    `json:"trash_retention_days"`
	BackupAt             *string `json:"backup_at"`
	BackupTimezone       *string `json:"backup_timezone"`
	CuratorEnabled       *bool   `json:"curator_enabled"`
	CuratorIntervalHours *int    `json:"curator_interval_hours"`
}

// settingsUpdateHandler changes the settings — admin only (app_settings_update
// RLS). A non-admin's update matches no row, surfaced as 403.
func settingsUpdateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		var body settingsUpdateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		s, err := updateSettings(r.Context(), database, principal.ClaimsJSON, body)
		var tooLong settingsTooLongError
		switch {
		case errors.As(err, &tooLong):
			writeError(w, http.StatusBadRequest, errCompanyNameTooLong, errParams{"max": maxCompanyNameLength})
		case errors.Is(err, errSettingsRetention):
			writeError(w, http.StatusBadRequest, errTrashRetentionInvalid, errParams{"max": maxTrashRetentionDays})
		case errors.Is(err, errSettingsBackup):
			writeError(w, http.StatusBadRequest, errBackupScheduleInvalid, errParams{"reason": err.Error()})
		case errors.Is(err, errSettingsCuratorInterval):
			writeError(w, http.StatusBadRequest, errCuratorIntervalInvalid, errParams{"min": minCuratorIntervalHours, "max": maxCuratorIntervalHours})
		case errors.Is(err, errSettingsLanguage):
			writeError(w, http.StatusBadRequest, errLanguageInvalid, errParams{"allowed": strings.Join(supportedLanguages, ", ")})
		case errors.Is(err, errSettingsNotAdmin):
			writeError(w, http.StatusForbidden, errAdminOnly)
		case err != nil:
			logger.Error("settings update failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			writeJSON(w, http.StatusOK, s)
		}
	}
}

// settingsChanges names what an update actually changed, as "before → after"
// per setting; empty when nothing did (no event then).
func settingsChanges(before, after settings) map[string]any {
	changes := map[string]any{}
	if before.ApprovalRequired != after.ApprovalRequired {
		changes["approval_required"] = fmt.Sprintf("%t → %t", before.ApprovalRequired, after.ApprovalRequired)
	}
	if before.CompanyName != after.CompanyName {
		changes["company_name"] = fmt.Sprintf("%q → %q", before.CompanyName, after.CompanyName)
	}
	if before.DefaultLanguage != after.DefaultLanguage {
		changes["default_language"] = fmt.Sprintf("%s → %s", before.DefaultLanguage, after.DefaultLanguage)
	}
	if before.TrashRetentionDays != after.TrashRetentionDays {
		changes["trash_retention_days"] = fmt.Sprintf("%d → %d", before.TrashRetentionDays, after.TrashRetentionDays)
	}
	if before.BackupAt != after.BackupAt {
		changes["backup_at"] = fmt.Sprintf("%q → %q", before.BackupAt, after.BackupAt)
	}
	if before.BackupTimezone != after.BackupTimezone {
		changes["backup_timezone"] = fmt.Sprintf("%q → %q", before.BackupTimezone, after.BackupTimezone)
	}
	if before.CuratorEnabled != after.CuratorEnabled {
		changes["curator_enabled"] = fmt.Sprintf("%t → %t", before.CuratorEnabled, after.CuratorEnabled)
	}
	if before.CuratorIntervalHours != after.CuratorIntervalHours {
		changes["curator_interval_hours"] = fmt.Sprintf("%d → %d", before.CuratorIntervalHours, after.CuratorIntervalHours)
	}
	return changes
}

const settingsColumns = `approval_required, coalesce(company_name, ''), default_language, trash_retention_days,
	coalesce(backup_at, ''), coalesce(backup_timezone, ''), curator_enabled, curator_interval_hours`

func (s *settings) scanTargets() []any {
	return []any{&s.ApprovalRequired, &s.CompanyName, &s.DefaultLanguage, &s.TrashRetentionDays, &s.BackupAt, &s.BackupTimezone,
		&s.CuratorEnabled, &s.CuratorIntervalHours}
}

// readSettings reads the installation settings under the caller's rights.
func readSettings(ctx context.Context, database *db.DB, claimsJSON string) (settings, error) {
	var s settings
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select `+settingsColumns+` from public.app_settings where id`).Scan(s.scanTargets()...)
	})
	return s, err
}

// The refusals of updateSettings, for the callers to word.
var (
	errSettingsLanguage        = errors.New("unsupported language")
	errSettingsRetention       = errors.New("trash retention out of range")
	errSettingsNotAdmin        = errors.New("only an admin may change the settings")
	errSettingsCuratorInterval = errors.New("curator interval out of range")
	// errSettingsBackup wraps the reason (a bad time or an unknown time zone).
	errSettingsBackup = errors.New("backup time not usable")
)

// backupScheduleError carries what is wrong with the backup time for the caller to word.
type backupScheduleError struct{ reason string }

func (e backupScheduleError) Error() string      { return e.reason }
func (backupScheduleError) Is(target error) bool { return target == errSettingsBackup }

// settingsTooLongError: the company name exceeds maxCompanyNameLength.
type settingsTooLongError struct{}

func (settingsTooLongError) Error() string { return "the company name is too long" }

// updateSettings applies a partial update (an absent field stays as it is) —
// admin only through the app_settings_update policy — and writes what actually
// changed to the audit log. Shared by the REST endpoint and the MCP tool.
func updateSettings(ctx context.Context, database *db.DB, claimsJSON string, body settingsUpdateBody) (settings, error) {
	if body.CompanyName != nil {
		trimmed := strings.TrimSpace(*body.CompanyName)
		if len(trimmed) > maxCompanyNameLength {
			return settings{}, settingsTooLongError{}
		}
		body.CompanyName = &trimmed
	}
	if body.TrashRetentionDays != nil && (*body.TrashRetentionDays < 0 || *body.TrashRetentionDays > maxTrashRetentionDays) {
		return settings{}, errSettingsRetention
	}
	if body.CuratorIntervalHours != nil && (*body.CuratorIntervalHours < minCuratorIntervalHours || *body.CuratorIntervalHours > maxCuratorIntervalHours) {
		return settings{}, errSettingsCuratorInterval
	}
	if body.DefaultLanguage != nil && !validLanguage(*body.DefaultLanguage) {
		return settings{}, errSettingsLanguage
	}
	if body.BackupAt != nil {
		trimmed := strings.TrimSpace(*body.BackupAt)
		body.BackupAt = &trimmed
	}
	if body.BackupTimezone != nil {
		trimmed := strings.TrimSpace(*body.BackupTimezone)
		body.BackupTimezone = &trimmed
	}
	if err := backup.ValidateSchedule(ptrOrEmpty(body.BackupAt), ptrOrEmpty(body.BackupTimezone)); err != nil {
		return settings{}, backupScheduleError{reason: err.Error()}
	}

	var s settings
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var before settings
		if err := tx.QueryRow(ctx, `
			select `+settingsColumns+`
			from public.app_settings where id for update
		`).Scan(before.scanTargets()...); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			update public.app_settings set
			  approval_required = coalesce($1, approval_required),
			  company_name      = case when $2::bool then nullif($3, '') else company_name end,
			  default_language  = coalesce($4, default_language),
			  trash_retention_days = coalesce($5, trash_retention_days),
			  backup_at         = case when $6::bool then nullif($7, '') else backup_at end,
			  backup_timezone   = case when $8::bool then nullif($9, '') else backup_timezone end,
			  curator_enabled   = coalesce($10, curator_enabled),
			  curator_interval_hours = coalesce($11, curator_interval_hours),
			  updated_at        = now()
			where id
			returning `+settingsColumns+`
		`, body.ApprovalRequired, body.CompanyName != nil, ptrOrEmpty(body.CompanyName), body.DefaultLanguage, body.TrashRetentionDays,
			body.BackupAt != nil, ptrOrEmpty(body.BackupAt), body.BackupTimezone != nil, ptrOrEmpty(body.BackupTimezone),
			body.CuratorEnabled, body.CuratorIntervalHours,
		).Scan(s.scanTargets()...); err != nil {
			return err
		}
		if changes := settingsChanges(before, s); len(changes) > 0 {
			return auditEvent(ctx, tx, "settings", "", "update", changes)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return settings{}, errSettingsNotAdmin
	}
	return s, err
}
