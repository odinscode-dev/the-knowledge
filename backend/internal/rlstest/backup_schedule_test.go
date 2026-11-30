package rlstest

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

// the time of the daily backup is a setting. An admin sets it, the backup
// container reads it, anything unusable is refused, and an empty value goes back to
// the .env.
func TestBackupSchedule_Setting(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	person := newUser(t, "user2")
	cfg := backup.Config{Hour: 3, Timezone: "UTC"}
	t.Cleanup(func() {
		_, _ = testDB.Pool().Exec(ctx(), `update public.app_settings set backup_at = null, backup_timezone = null where id`)
	})

	read := func() backup.Schedule {
		t.Helper()
		s, err := backup.LoadSchedule(context.Background(), testDB.Pool(), cfg)
		if err != nil {
			t.Fatalf("load schedule: %v", err)
		}
		return s
	}
	if s := read(); s.At() != "03:00" || s.Source != backup.ScheduleFromEnv {
		t.Fatalf("before: %+v", s)
	}

	if rec := call(admin, http.MethodPatch, "/api/v1/settings", `{"backup_at":"01:30","backup_timezone":"Europe/Berlin"}`); rec.Code != http.StatusOK {
		t.Fatalf("set = %d %s", rec.Code, rec.Body)
	}
	if s := read(); s.At() != "01:30" || s.Zone != "Europe/Berlin" || s.Source != backup.ScheduleFromDashboard {
		t.Fatalf("after: %+v", s)
	}
	if rec := call(person, http.MethodGet, "/api/v1/settings", ""); !strings.Contains(rec.Body.String(), `"backup_at":"01:30"`) {
		t.Errorf("settings read = %s", rec.Body)
	}

	for name, body := range map[string]string{
		"hour out of range": `{"backup_at":"24:00"}`,
		"no colon":          `{"backup_at":"0300"}`,
		"unknown zone":      `{"backup_timezone":"Europe/Atlantis"}`,
	} {
		if rec := call(admin, http.MethodPatch, "/api/v1/settings", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, rec.Code)
		}
	}
	if s := read(); s.At() != "01:30" {
		t.Errorf("a refused change moved the time: %+v", s)
	}
	if rec := call(person, http.MethodPatch, "/api/v1/settings", `{"backup_at":"05:00"}`); rec.Code != http.StatusForbidden {
		t.Errorf("a non-admin set the backup time = %d", rec.Code)
	}

	rows := auditRows(t, "settings", "")
	if len(rows) == 0 || !strings.Contains(rows[len(rows)-1], "backup_at") {
		t.Errorf("settings audit = %v", rows)
	}

	if rec := call(admin, http.MethodPatch, "/api/v1/settings", `{"backup_at":"","backup_timezone":""}`); rec.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body)
	}
	if s := read(); s.At() != "03:00" || s.Source != backup.ScheduleFromEnv {
		t.Fatalf("after the reset: %+v", s)
	}
}
