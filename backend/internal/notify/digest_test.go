package notify

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// the weekly overview goes out once on the channel's weekday after its hour,
// not again within the week, again a week later, and a failed send is retried after
// the usual wait.
func TestEngine_WeeklyDigest(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	hour := 12
	ch := Channel{Kind: KindWebhook, Enabled: true,
		// t0 is a Saturday, 12:00.
		Settings: Settings{Events: []string{EventDigest}, ApprovalsAfterHours: 24, ExpiringWithinDays: 7, DigestWeekday: 6, DigestHour: &hour},
		Secrets:  Secrets{URL: srv.URL}}
	st := newMemStore(ch)
	reads := 0
	src := Sources{
		Checks: func(context.Context) ([]Check, error) { return nil, nil },
		Counts: func(context.Context, int, int) (Counts, error) { return Counts{}, nil },
		Digest: func(_ context.Context, since time.Time, days int) (Digest, error) {
			reads++
			if days != digestExpiringDays {
				t.Errorf("expiring days %d", days)
			}
			return Digest{NewDocuments: 3, ChangedDocuments: 2, Expiring: 1, Waiting: 4, CuratorOpen: 5,
				Departments: []DigestDepartment{{Name: "Technik", New: 2, Changed: 1}}}, nil
		},
		Instance: func(context.Context) string { return "Testfirma" },
	}
	e := NewEngine(st, src, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := t0.Add(-time.Hour) // Saturday 11:00: too early
	e.now = func() time.Time { return now }
	tick := func(at time.Time) {
		t.Helper()
		now = at
		if err := e.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	tick(t0.Add(-time.Hour))
	if rcv.count() != 0 {
		t.Fatal("nothing before the hour")
	}
	tick(t0)
	if rcv.count() != 1 {
		t.Fatalf("the overview goes out at the hour: %d", rcv.count())
	}
	got := rcv.got[0]
	if got.Event != EventDigest || got.State != StateDigest ||
		!strings.Contains(got.Text, "3 new and 2 changed") || !strings.Contains(got.Text, "- Technik: 2 new, 1 changed") ||
		!strings.Contains(got.Text, "4 wait for approval") || !strings.Contains(got.Text, "5 open finding") {
		t.Errorf("payload: %+v", got)
	}
	for _, d := range []time.Duration{time.Minute, time.Hour, 24 * time.Hour, 6 * 24 * time.Hour} {
		tick(t0.Add(d))
	}
	if rcv.count() != 1 {
		t.Fatalf("one overview per week: %d", rcv.count())
	}
	rcv.setStatus(500)
	tick(t0.Add(7 * 24 * time.Hour))
	if rcv.count() != 2 {
		t.Fatalf("next week's attempt: %d", rcv.count())
	}
	rcv.setStatus(200)
	tick(t0.Add(7*24*time.Hour + time.Minute))
	if rcv.count() != 2 {
		t.Fatal("a failed send waits before the next try")
	}
	tick(t0.Add(7*24*time.Hour + retryAfter))
	if rcv.count() != 3 || reads != 3 {
		t.Fatalf("retried after the wait: %d sends, %d reads", rcv.count(), reads)
	}
}

func TestNormalize_DigestSchedule(t *testing.T) {
	c := Channel{Kind: KindWebhook, Settings: Settings{Events: []string{EventDigest}}, Secrets: Secrets{URL: "https://example.com/hook"}}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.Settings.DigestWeekday != DefaultDigestWeekday || c.Settings.DigestHour == nil || *c.Settings.DigestHour != DefaultDigestHour {
		t.Errorf("defaults: %+v", c.Settings)
	}
	bad := 24
	c.Settings.DigestHour = &bad
	if err := c.Normalize(); err == nil {
		t.Error("hour 24 accepted")
	}
}
