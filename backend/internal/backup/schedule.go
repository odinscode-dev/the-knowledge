package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	// The container image has no zoneinfo of its own; a time zone chosen in the
	// dashboard must resolve anyway.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"
)

// Where a Schedule comes from.
const (
	ScheduleFromEnv       = "env"       // KS_BACKUP_AT and TZ of the container
	ScheduleFromDashboard = "dashboard" // app_settings.backup_at / backup_timezone
)

// ScheduleFile is written next to the sets by the backup container: when it will run
// next, and where that time comes from. The dashboard reads it there.
const ScheduleFile = "schedule.json"

// Schedule is when the daily backup runs.
type Schedule struct {
	Hour, Minute int
	// Zone is the time zone name the time is read in.
	Zone     string
	Location *time.Location
	// Source says whether at least one of the values was set in the dashboard.
	Source string
}

// At is the time as "HH:MM".
func (s Schedule) At() string { return fmt.Sprintf("%02d:%02d", s.Hour, s.Minute) }

// Next is the next run after now.
func (s Schedule) Next(now time.Time) time.Time {
	return NextRun(now.In(s.Location), s.Hour, s.Minute)
}

// Same reports whether two schedules run at the same moment each day and come from the same place.
func (s Schedule) Same(o Schedule) bool {
	return s.Hour == o.Hour && s.Minute == o.Minute && s.Zone == o.Zone && s.Source == o.Source
}

// ValidateSchedule checks the two values as a person enters them. Empty means "use the
// .env value" and is fine.
func ValidateSchedule(at, zone string) error {
	if at != "" {
		if _, _, err := ParseClock(at); err != nil {
			return err
		}
	}
	if zone != "" {
		if _, err := time.LoadLocation(zone); err != nil {
			return fmt.Errorf("unknown time zone %q (an IANA name such as Europe/Berlin)", zone)
		}
	}
	return nil
}

// EnvSchedule is the schedule the .env gives: KS_BACKUP_AT and the container's TZ.
func EnvSchedule(cfg Config) Schedule {
	zone := cfg.Timezone
	if zone == "" {
		zone = "UTC"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		zone, loc = "UTC", time.UTC
	}
	return Schedule{Hour: cfg.Hour, Minute: cfg.Minute, Zone: zone, Location: loc, Source: ScheduleFromEnv}
}

// ResolveSchedule lays the values saved in the dashboard over the .env schedule. A value
// that is empty or not usable falls back to the .env one, so a wrong entry never stops
// the backups.
func ResolveSchedule(cfg Config, at, zone string) Schedule {
	s := EnvSchedule(cfg)
	if at = strings.TrimSpace(at); at != "" {
		if h, m, err := ParseClock(at); err == nil {
			s.Hour, s.Minute, s.Source = h, m, ScheduleFromDashboard
		}
	}
	if zone = strings.TrimSpace(zone); zone != "" {
		if loc, err := time.LoadLocation(zone); err == nil {
			s.Zone, s.Location, s.Source = zone, loc, ScheduleFromDashboard
		}
	}
	return s
}

// LoadSchedule reads the dashboard values. A database that cannot be read leaves the
// .env schedule in place and is reported with it, so the caller can log it.
func LoadSchedule(ctx context.Context, q Querier, cfg Config) (Schedule, error) {
	var at, zone *string
	err := q.QueryRow(ctx, `select backup_at, backup_timezone from public.app_settings where id`).Scan(&at, &zone)
	if errors.Is(err, pgx.ErrNoRows) {
		return EnvSchedule(cfg), nil
	}
	if err != nil {
		return EnvSchedule(cfg), err
	}
	return ResolveSchedule(cfg, deref(at), deref(zone)), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ScheduleView is what the dashboard shows.
type ScheduleView struct {
	At       string    `json:"at"`
	Timezone string    `json:"timezone"`
	Source   string    `json:"source"`
	NextRun  time.Time `json:"next_run"`
}

// WriteScheduleFile records the schedule and the next run for the dashboard.
func WriteScheduleFile(dir string, s Schedule, next time.Time) error {
	raw, err := json.MarshalIndent(ScheduleView{At: s.At(), Timezone: s.Zone, Source: s.Source, NextRun: next.UTC()}, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, ScheduleFile+".tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, ScheduleFile))
}

// ReadScheduleFile returns nil when the container has not written one yet.
func ReadScheduleFile(dir string) (*ScheduleView, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ScheduleFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v ScheduleView
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return &v, nil
}
