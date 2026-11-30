package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeDrill(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, DrillStatusFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildDrillView(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-3 * 24 * time.Hour).Format(time.RFC3339)
	old := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	cases := []struct {
		name     string
		body     string // "" = no file
		state    string
		failures []string
		reason   string
	}{
		{"never run", "", DrillNever, nil, ""},
		{"passed recently", `{"at":"` + recent + `","set":"ks-1","passed":true,"duration_ms":5,"checks":[{"status":"ok","text":"fine"},{"status":"note","text":"no graph"}]}`, DrillOK, nil, ""},
		{"passed long ago", `{"at":"` + old + `","set":"ks-1","passed":true,"checks":[]}`, DrillStale, nil, ""},
		{"failed", `{"at":"` + recent + `","set":"ks-1","passed":false,"checks":[{"status":"ok","text":"a"},{"status":"FAIL","text":"pg_restore reported errors"}]}`, DrillFailed, []string{"pg_restore reported errors"}, ""},
		{"stopped early", `{"at":"` + recent + `","passed":false,"reason":"there is no backup set to restore","checks":[]}`, DrillFailed, nil, "there is no backup set to restore"},
		{"unreadable", `not json`, DrillFailed, nil, "the drill report cannot be read"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.body != "" {
				writeDrill(t, dir, c.body)
			}
			v := BuildDrillView(dir, now, DefaultDrillStaleAfter)
			if v.State != c.state {
				t.Fatalf("state = %q, want %q", v.State, c.state)
			}
			if len(v.Failures) != len(c.failures) {
				t.Fatalf("failures = %v, want %v", v.Failures, c.failures)
			}
			for i := range c.failures {
				if v.Failures[i] != c.failures[i] {
					t.Errorf("failure %d = %q, want %q", i, v.Failures[i], c.failures[i])
				}
			}
			if v.Reason != c.reason {
				t.Errorf("reason = %q, want %q", v.Reason, c.reason)
			}
		})
	}
}

// The overview carries the drill whatever the backups themselves look like.
func TestBuildOverview_CarriesTheDrill(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	writeDrill(t, dir, `{"at":"`+now.Add(-time.Hour).Format(time.RFC3339)+`","set":"ks-1","passed":true,"checks":[]}`)
	ov, err := BuildOverview(dir, now, DefaultStaleAfter)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Health != HealthNever || ov.Drill.State != DrillOK {
		t.Errorf("health %q, drill %q; want never and ok", ov.Health, ov.Drill.State)
	}
}
