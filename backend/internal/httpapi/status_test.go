package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

const testMonitorToken = "0123456789abcdef0123456789abcdef0123456789abcdef"

var statusNow = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)

func healthyBackup() backup.Overview {
	ok := statusNow.Add(-3 * time.Hour)
	return backup.Overview{
		Health:  backup.HealthOK,
		Status:  &backup.Status{OK: true, LastSuccessAt: &ok},
		Offsite: backup.OffsiteView{State: backup.OffsiteOK, LastSuccessAt: &ok},
	}
}

// healthySources answers every check with "in order"; a test breaks exactly one.
func healthySources() statusSources {
	return statusSources{
		Ping:        func(context.Context) error { return nil },
		Backup:      func(context.Context) (backup.Overview, error) { return healthyBackup(), nil },
		BackupSetUp: true,
		EmbedHealth: func(context.Context) error { return nil },
		Now:         func() time.Time { return statusNow },
	}
}

func getStatus(t *testing.T, token string, src statusSources, header string) (int, statusReport, *httptest.ResponseRecorder) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	statusHandler(token, src).ServeHTTP(rec, req)
	var rep statusReport
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	return rec.Code, rep, rec
}

func checkNamed(t *testing.T, rep statusReport, name string) statusCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, rep.Checks)
	return statusCheck{}
}

func TestStatus_NoTokenConfigured_EndpointDoesNotExist(t *testing.T) {
	code, _, _ := getStatus(t, "", healthySources(), "Bearer anything")
	if code != http.StatusNotFound {
		t.Errorf("without KS_MONITOR_TOKEN the endpoint must answer 404, got %d", code)
	}
}

func TestStatus_RejectsMissingAndWrongToken(t *testing.T) {
	for name, header := range map[string]string{
		"no header":      "",
		"wrong token":    "Bearer " + strings.Repeat("x", len(testMonitorToken)),
		"prefix of it":   "Bearer " + testMonitorToken[:10],
		"token plus one": "Bearer " + testMonitorToken + "x",
		"other scheme":   "Basic " + testMonitorToken,
		"empty bearer":   "Bearer ",
	} {
		t.Run(name, func(t *testing.T) {
			code, rep, rec := getStatus(t, testMonitorToken, healthySources(), header)
			if code != http.StatusUnauthorized {
				t.Errorf("got %d, want 401", code)
			}
			if len(rep.Checks) != 0 {
				t.Errorf("a refused request must not reveal any check: %s", rec.Body.String())
			}
		})
	}
}

func TestStatus_AllInOrder(t *testing.T) {
	code, rep, rec := getStatus(t, testMonitorToken, healthySources(), "Bearer "+testMonitorToken)
	if code != http.StatusOK || rep.Status != "ok" {
		t.Fatalf("got %d %q, want 200 ok: %s", code, rep.Status, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	var names []string
	for _, c := range rep.Checks {
		names = append(names, c.Name)
		if !c.OK {
			t.Errorf("check %s should be ok: %+v", c.Name, c)
		}
	}
	if strings.Join(names, ",") != "database,backup,offsite,restore_drill,embeddings" {
		t.Errorf("checks = %v", names)
	}
}

func TestStatus_EachFailureTurnsTheAnswerTo503(t *testing.T) {
	failing := func(ov backup.Overview) func(*statusSources) {
		return func(s *statusSources) {
			s.Backup = func(context.Context) (backup.Overview, error) { return ov, nil }
		}
	}
	old := statusNow.Add(-40 * time.Hour)
	cases := []struct {
		name   string
		check  string
		break_ func(*statusSources)
	}{
		{"database down", "database", func(s *statusSources) {
			s.Ping = func(context.Context) error { return errors.New("connection refused") }
		}},
		{"embeddings down", "embeddings", func(s *statusSources) {
			s.EmbedHealth = func(context.Context) error { return errors.New("503") }
		}},
		{"backup stale", "backup", failing(backup.Overview{Health: backup.HealthStale, Status: &backup.Status{LastSuccessAt: &old}})},
		{"backup failed", "backup", failing(backup.Overview{Health: backup.HealthFailed, Status: &backup.Status{Message: "pg_dump: out of space"}})},
		{"backup never ran", "backup", failing(backup.Overview{Health: backup.HealthNever})},
		{"backup status unreadable", "backup", func(s *statusSources) {
			s.Backup = func(context.Context) (backup.Overview, error) { return backup.Overview{}, errors.New("read error") }
		}},
		{"offsite stale", "offsite", failing(backup.Overview{Health: backup.HealthOK, Status: &backup.Status{LastSuccessAt: &old}, Offsite: backup.OffsiteView{State: backup.OffsiteStale, LastSuccessAt: &old}})},
		{"offsite failed", "offsite", failing(backup.Overview{Health: backup.HealthOK, Status: &backup.Status{LastSuccessAt: &old}, Offsite: backup.OffsiteView{State: backup.OffsiteFailed, Message: "403 forbidden"}})},
		{"drill failed", "restore_drill", failing(backup.Overview{Health: backup.HealthOK, Status: &backup.Status{LastSuccessAt: &statusNow}, Drill: backup.DrillView{State: backup.DrillFailed, Failures: []string{"pg_restore reported errors"}}})},
		{"drill overdue", "restore_drill", failing(backup.Overview{Health: backup.HealthOK, Status: &backup.Status{LastSuccessAt: &statusNow}, Drill: backup.DrillView{State: backup.DrillStale, At: &old}})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := healthySources()
			tc.break_(&src)
			code, rep, rec := getStatus(t, testMonitorToken, src, "Bearer "+testMonitorToken)
			if code != http.StatusServiceUnavailable || rep.Status != "failing" {
				t.Fatalf("got %d %q, want 503 failing: %s", code, rep.Status, rec.Body.String())
			}
			c := checkNamed(t, rep, tc.check)
			if c.OK || c.Detail == "" {
				t.Errorf("check %s must fail with a reason: %+v", tc.check, c)
			}
			for _, other := range rep.Checks {
				// An unreadable backup status fails the off-site line with it, by design.
				if other.Name != tc.check && !other.OK && tc.name != "backup status unreadable" {
					t.Errorf("only %s should fail, %s did too: %+v", tc.check, other.Name, other)
				}
			}
		})
	}
}

func TestStatus_NoBackupSetUp_IsSkippedNotFailed(t *testing.T) {
	src := healthySources()
	src.BackupSetUp = false
	src.Backup = func(context.Context) (backup.Overview, error) {
		return backup.Overview{Health: backup.HealthNoSetup, Offsite: backup.OffsiteView{State: backup.OffsiteNone}}, nil
	}
	code, rep, rec := getStatus(t, testMonitorToken, src, "Bearer "+testMonitorToken)
	if code != http.StatusOK {
		t.Fatalf("an instance without backups must not alarm: %d %s", code, rec.Body.String())
	}
	if c := checkNamed(t, rep, "backup"); !c.Skipped {
		t.Errorf("backup should be skipped: %+v", c)
	}
}

func TestStatus_BackupDirectoryMissingOnAnInstanceThatShouldHaveBackups_Fails(t *testing.T) {
	src := healthySources()
	src.BackupSetUp = true
	src.Backup = func(context.Context) (backup.Overview, error) {
		return backup.Overview{Health: backup.HealthNoSetup, Offsite: backup.OffsiteView{State: backup.OffsiteNone}}, nil
	}
	code, rep, _ := getStatus(t, testMonitorToken, src, "Bearer "+testMonitorToken)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("a configured but missing backup directory must alarm, got %d", code)
	}
	if c := checkNamed(t, rep, "backup"); c.OK || c.Skipped {
		t.Errorf("backup must fail: %+v", c)
	}
}

func TestStatus_OffsiteNotConfiguredOrPending_DoesNotAlarm(t *testing.T) {
	for _, state := range []string{backup.OffsiteNone, backup.OffsiteDisabled, backup.OffsitePending} {
		src := healthySources()
		ov := healthyBackup()
		ov.Offsite = backup.OffsiteView{State: state}
		src.Backup = func(context.Context) (backup.Overview, error) { return ov, nil }
		code, _, rec := getStatus(t, testMonitorToken, src, "Bearer "+testMonitorToken)
		if code != http.StatusOK {
			t.Errorf("off-site state %q must not alarm: %d %s", state, code, rec.Body.String())
		}
	}
}

func TestStatus_ChecksRunSideBySide_AHangingOneDoesNotBlockTheRest(t *testing.T) {
	src := healthySources()
	src.EmbedHealth = func(ctx context.Context) error {
		<-ctx.Done() // never answers; the per-check timeout cuts it
		return ctx.Err()
	}
	start := time.Now()
	code, rep, _ := getStatus(t, testMonitorToken, src, "Bearer "+testMonitorToken)
	if time.Since(start) > statusCheckTimeout+2*time.Second {
		t.Errorf("took %s, the per-check timeout is %s", time.Since(start), statusCheckTimeout)
	}
	if code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", code)
	}
	if c := checkNamed(t, rep, "embeddings"); c.OK {
		t.Errorf("the hanging check must fail: %+v", c)
	}
	if c := checkNamed(t, rep, "database"); !c.OK {
		t.Errorf("the other checks must still report: %+v", c)
	}
}

func TestStatus_BackupReadOnlyOnce(t *testing.T) {
	calls := 0
	src := healthySources()
	src.Backup = func(context.Context) (backup.Overview, error) { calls++; return healthyBackup(), nil }
	getStatus(t, testMonitorToken, src, "Bearer "+testMonitorToken)
	if calls != 1 {
		t.Errorf("the backup status is read %d times, want once for both lines", calls)
	}
}

func TestStatus_DetailNeverCarriesMoreThanAShortMessage(t *testing.T) {
	long := strings.Repeat("a", 5000)
	c := evaluateBackup(backup.Overview{Health: backup.HealthFailed, Status: &backup.Status{Message: long}}, nil, true, statusNow)
	if len(c.Detail) > 300 {
		t.Errorf("detail is %d characters, must stay short", len(c.Detail))
	}
}

func TestEmbedHealthURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://embeddings/embed":          "http://embeddings/health",
		"http://embeddings:8080/embed?x=1": "http://embeddings:8080/health",
		"https://tei.example.com/embed":    "https://tei.example.com/health",
	} {
		got, err := embedHealthURL(in)
		if err != nil || got != want {
			t.Errorf("embedHealthURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "embeddings/embed", "/embed"} {
		if _, err := embedHealthURL(bad); err == nil {
			t.Errorf("embedHealthURL(%q) must fail", bad)
		}
	}
}

func TestEmbedHealthCheck_AgainstAServer(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()
	if err := embedHealthCheck(ok.URL + "/embed")(context.Background()); err != nil {
		t.Errorf("a healthy service must pass: %v", err)
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer down.Close()
	if err := embedHealthCheck(down.URL + "/embed")(context.Background()); err == nil {
		t.Error("a 503 from the service must fail")
	}
	if err := embedHealthCheck("not a url")(context.Background()); err == nil {
		t.Error("an unusable KS_EMBED_URL must fail")
	}
}

func TestAgoText(t *testing.T) {
	at := func(d time.Duration) *time.Time { v := statusNow.Add(-d); return &v }
	for _, tc := range []struct {
		ago  time.Duration
		want string
	}{
		{30 * time.Minute, "last success 30 min ago"},
		{5 * time.Hour, "last success 5 h ago"},
		{3 * 24 * time.Hour, "last success 3 days ago"},
	} {
		if got := agoText("last success", at(tc.ago), statusNow); got != tc.want {
			t.Errorf("agoText(%s) = %q, want %q", tc.ago, got, tc.want)
		}
	}
	if got := agoText("last success", nil, statusNow); got != "no success recorded" {
		t.Errorf("nil time = %q", got)
	}
}
