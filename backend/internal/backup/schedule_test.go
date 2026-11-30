package backup

import (
	"testing"
	"time"
)

func TestResolveSchedule(t *testing.T) {
	cfg := Config{Hour: 3, Minute: 0, Timezone: "UTC"}
	cases := []struct {
		name, at, zone string
		want           string
		src            string
	}{
		{"nothing saved uses the .env", "", "", "03:00 UTC", ScheduleFromEnv},
		{"time only", "01:30", "", "01:30 UTC", ScheduleFromDashboard},
		{"zone only", "", "Europe/Berlin", "03:00 Europe/Berlin", ScheduleFromDashboard},
		{"both", "22:15", "America/New_York", "22:15 America/New_York", ScheduleFromDashboard},
		{"unusable time falls back", "25:99", "", "03:00 UTC", ScheduleFromEnv},
		{"unknown zone falls back", "", "Mars/Olympus", "03:00 UTC", ScheduleFromEnv},
	}
	for _, c := range cases {
		s := ResolveSchedule(cfg, c.at, c.zone)
		if got := s.At() + " " + s.Zone; got != c.want || s.Source != c.src {
			t.Errorf("%s: got %q (%s), want %q (%s)", c.name, got, s.Source, c.want, c.src)
		}
	}
}

func TestEnvScheduleBrokenZone(t *testing.T) {
	s := EnvSchedule(Config{Hour: 4, Timezone: "Not/AZone"})
	if s.Zone != "UTC" || s.Location != time.UTC {
		t.Errorf("a broken TZ must not stop the backups: %+v", s)
	}
}

func TestScheduleNextIsInItsOwnZone(t *testing.T) {
	berlin := ResolveSchedule(Config{Hour: 3, Timezone: "UTC"}, "03:00", "Europe/Berlin")
	// 22 Oct 2026 01:00 UTC = 03:00 CEST: the run is due now, so the next is tomorrow.
	now := time.Date(2026, 10, 22, 1, 0, 0, 0, time.UTC)
	next := berlin.Next(now)
	want := time.Date(2026, 10, 23, 3, 0, 0, 0, berlin.Location)
	if !next.Equal(want) {
		t.Errorf("next = %v, want %v", next, want)
	}
	// 30 Oct 2026 00:30 UTC = 01:30 CET after the change on 25 Oct: today 03:00 CET.
	now = time.Date(2026, 10, 30, 0, 30, 0, 0, time.UTC)
	if got, want := berlin.Next(now).UTC(), time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("after the clocks went back: %v, want %v", got, want)
	}
}

func TestValidateSchedule(t *testing.T) {
	for _, ok := range [][2]string{{"", ""}, {"00:00", ""}, {"23:59", "Europe/Berlin"}, {"", "UTC"}} {
		if err := ValidateSchedule(ok[0], ok[1]); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][2]string{{"24:00", ""}, {"3:00pm", ""}, {"", "Europe/Atlantis"}} {
		if err := ValidateSchedule(bad[0], bad[1]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestScheduleFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if v, err := ReadScheduleFile(dir); v != nil || err != nil {
		t.Fatalf("empty dir: %v %v", v, err)
	}
	s := ResolveSchedule(Config{Hour: 3, Timezone: "UTC"}, "02:30", "Europe/Berlin")
	next := time.Date(2026, 10, 23, 0, 30, 0, 0, time.UTC)
	if err := WriteScheduleFile(dir, s, next); err != nil {
		t.Fatal(err)
	}
	v, err := ReadScheduleFile(dir)
	if err != nil || v == nil || v.At != "02:30" || v.Timezone != "Europe/Berlin" || v.Source != ScheduleFromDashboard || !v.NextRun.Equal(next) {
		t.Fatalf("read back: %+v %v", v, err)
	}
}
