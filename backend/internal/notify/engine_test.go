package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

func TestDecide_AnnouncesOnlyAfterTheDebounce(t *testing.T) {
	st := State{Key: EventBackup}
	st, a := decide(st, true, at(0))
	if a != actNone || st.FiringSince == nil {
		t.Fatalf("the first sighting only starts the clock: %v %+v", a, st)
	}
	if _, a = decide(st, true, at(time.Minute)); a != actNone {
		t.Errorf("after 1 minute still nothing, got %v", a)
	}
	if _, a = decide(st, true, at(debounce)); a != actFiring {
		t.Errorf("after the debounce the problem is announced, got %v", a)
	}
}

func TestDecide_ABlipThatEndsBeforeTheDebounceIsNeverAnnounced(t *testing.T) {
	st, _ := decide(State{Key: EventHealth}, true, at(0))
	st, a := decide(st, false, at(time.Minute))
	if a != actNone || st.FiringSince != nil {
		t.Fatalf("a problem that was never announced is not resolved either: %v %+v", a, st)
	}
}

func TestDecide_ResolvedOnlyAfterAnAnnouncement(t *testing.T) {
	told := State{Key: EventBackup, ToldFiring: true, LastSentAt: ptr(at(0))}
	if _, a := decide(told, false, at(time.Hour)); a != actResolved {
		t.Errorf("an announced problem that is gone is resolved, got %v", a)
	}
	if _, a := decide(State{Key: EventBackup}, false, at(time.Hour)); a != actNone {
		t.Errorf("nothing to resolve when nothing was announced, got %v", a)
	}
}

func TestDecide_RepeatsAfterADayNotBefore(t *testing.T) {
	told := State{Key: EventExpiring, FiringSince: ptr(at(0)), ToldFiring: true, LastSentAt: ptr(at(0))}
	if _, a := decide(told, true, at(23*time.Hour)); a != actNone {
		t.Errorf("no repeat before a day, got %v", a)
	}
	if _, a := decide(told, true, at(24*time.Hour)); a != actRepeat {
		t.Errorf("repeat after a day, got %v", a)
	}
}

func TestDecide_AFailedSendWaitsBeforeTheNextTry(t *testing.T) {
	st := State{Key: EventBackup, FiringSince: ptr(at(-time.Hour)), LastErrorAt: ptr(at(0))}
	if _, a := decide(st, true, at(retryAfter-time.Second)); a != actNone {
		t.Errorf("too early to retry, got %v", a)
	}
	if _, a := decide(st, true, at(retryAfter)); a != actFiring {
		t.Errorf("retry after the wait, got %v", a)
	}
}

func TestSent(t *testing.T) {
	st := sent(State{Key: "x"}, actFiring, true, at(0))
	if !st.ToldFiring || st.LastSentAt == nil || st.LastErrorAt != nil {
		t.Errorf("a delivered announcement is remembered: %+v", st)
	}
	st = sent(st, actResolved, true, at(time.Hour))
	if st.ToldFiring {
		t.Errorf("a delivered resolution clears it: %+v", st)
	}
	st = sent(State{Key: "x"}, actFiring, false, at(0))
	if st.ToldFiring || st.LastErrorAt == nil {
		t.Errorf("a failed send is not remembered as told: %+v", st)
	}
}

func ptr(t time.Time) *time.Time { return &t }

// --- the engine over an in-memory store and a real receiver ----------------------------

type memStore struct {
	mu     sync.Mutex
	chans  []Channel
	states map[string]State
	log    []LogEntry
}

func newMemStore(chans ...Channel) *memStore {
	return &memStore{chans: chans, states: map[string]State{}}
}

func (m *memStore) Channels(context.Context) ([]Channel, error) { return m.chans, nil }
func (m *memStore) States(context.Context) (map[string]State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]State{}
	for k, v := range m.states {
		out[k] = v
	}
	return out, nil
}
func (m *memStore) SaveState(_ context.Context, s State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[s.Key] = s
	return nil
}
func (m *memStore) DeleteState(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.states, key)
	return nil
}
func (m *memStore) AppendLog(_ context.Context, e LogEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.log = append(m.log, e)
	return nil
}

type receiver struct {
	mu     sync.Mutex
	got    []Payload
	heads  []http.Header
	status int
}

func newReceiver(t *testing.T, status int) (*receiver, *httptest.Server) {
	t.Helper()
	r := &receiver{status: status}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var p Payload
		_ = json.Unmarshal(body, &p)
		r.mu.Lock()
		r.got = append(r.got, p)
		r.heads = append(r.heads, req.Header.Clone())
		code := r.status
		r.mu.Unlock()
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	return r, srv
}

func (r *receiver) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.got) }

func (r *receiver) setStatus(s int) { r.mu.Lock(); r.status = s; r.mu.Unlock() }

type world struct {
	checks []Check
	counts Counts
}

func (w *world) sources() Sources {
	return Sources{
		Checks:   func(context.Context) ([]Check, error) { return w.checks, nil },
		Counts:   func(context.Context, int, int) (Counts, error) { return w.counts, nil },
		Instance: func(context.Context) string { return "Testfirma" },
	}
}

func healthyChecks() []Check {
	return []Check{
		{Name: "database", OK: true}, {Name: "backup", OK: true},
		{Name: "offsite", OK: true, Skipped: true}, {Name: "embeddings", OK: true},
	}
}

func newEngine(t *testing.T, srvURL string, events []string, w *world) (*Engine, *memStore, *time.Time) {
	t.Helper()
	ch := Channel{Kind: KindWebhook, Enabled: true,
		Settings: Settings{Events: events, ApprovalsAfterHours: 24, ExpiringWithinDays: 7},
		Secrets:  Secrets{URL: srvURL, SigningSecret: "s3cret"}}
	st := newMemStore(ch)
	e := NewEngine(st, w.sources(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := t0
	e.now = func() time.Time { return now }
	return e, st, &now
}

func TestEngine_AnnouncesOnceRepeatsAfterADayAndResolves(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	w := &world{checks: healthyChecks()}
	e, _, now := newEngine(t, srv.URL, []string{EventBackup}, w)
	ctx := context.Background()

	tick := func(d time.Duration) {
		t.Helper()
		*now = t0.Add(d)
		if err := e.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	tick(0)
	if rcv.count() != 0 {
		t.Fatalf("a healthy system sends nothing, got %d", rcv.count())
	}
	w.checks = []Check{{Name: "backup", Detail: "the last backup failed"}}
	tick(time.Minute)
	if rcv.count() != 0 {
		t.Fatalf("the debounce holds the first sighting back, got %d", rcv.count())
	}
	tick(time.Minute + debounce)
	if rcv.count() != 1 {
		t.Fatalf("announced after the debounce, got %d", rcv.count())
	}
	for i := 1; i <= 10; i++ {
		tick(time.Minute + debounce + time.Duration(i)*time.Minute)
	}
	if rcv.count() != 1 {
		t.Fatalf("a lasting problem is not announced every minute, got %d", rcv.count())
	}
	tick(time.Minute + debounce + 24*time.Hour)
	if rcv.count() != 2 || !rcv.got[1].Repeat {
		t.Fatalf("repeated after a day: %d %+v", rcv.count(), rcv.got)
	}
	w.checks = healthyChecks()
	tick(25*time.Hour + 10*time.Minute)
	if rcv.count() != 3 || rcv.got[2].State != StateResolved {
		t.Fatalf("the end is reported: %d %+v", rcv.count(), rcv.got)
	}
	tick(25*time.Hour + 20*time.Minute)
	if rcv.count() != 3 {
		t.Fatalf("nothing more once resolved, got %d", rcv.count())
	}
	first := rcv.got[0]
	if first.Event != EventBackup || first.State != StateFiring || first.Instance != "Testfirma" || first.Text == "" {
		t.Errorf("payload = %+v", first)
	}
}

func TestEngine_TheMessageIsSigned(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	w := &world{checks: []Check{{Name: "backup", Detail: "x"}}}
	e, _, now := newEngine(t, srv.URL, []string{EventBackup}, w)
	_ = e.Tick(context.Background())
	*now = t0.Add(debounce)
	_ = e.Tick(context.Background())
	if rcv.count() != 1 {
		t.Fatalf("got %d", rcv.count())
	}
	if h := rcv.heads[0].Get("X-TK-Signature"); h == "" || h[:2] != "t=" {
		t.Errorf("signature header = %q", h)
	}
	if rcv.heads[0].Get("X-TK-Event") != EventBackup {
		t.Errorf("event header = %q", rcv.heads[0].Get("X-TK-Event"))
	}
}

func TestEngine_AFailedSendIsRetriedAndThenRemembered(t *testing.T) {
	rcv, srv := newReceiver(t, 500)
	w := &world{checks: []Check{{Name: "backup", Detail: "x"}}}
	e, st, now := newEngine(t, srv.URL, []string{EventBackup}, w)
	ctx := context.Background()
	_ = e.Tick(ctx)
	*now = t0.Add(debounce)
	_ = e.Tick(ctx)
	if rcv.count() != 1 || st.states[EventBackup].ToldFiring {
		t.Fatalf("the first try failed and is not remembered as told: %d %+v", rcv.count(), st.states[EventBackup])
	}
	*now = t0.Add(debounce + time.Minute)
	_ = e.Tick(ctx)
	if rcv.count() != 1 {
		t.Errorf("no retry before the wait, got %d", rcv.count())
	}
	rcv.setStatus(200)
	*now = t0.Add(debounce + retryAfter)
	_ = e.Tick(ctx)
	if rcv.count() != 2 || !st.states[EventBackup].ToldFiring {
		t.Errorf("the retry goes through: %d %+v", rcv.count(), st.states[EventBackup])
	}
	if len(st.log) != 2 || st.log[0].OK || !st.log[1].OK {
		t.Errorf("both tries are logged: %+v", st.log)
	}
}

func TestEngine_OnlyTheSubscribedEventsAreWatched(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	w := &world{checks: healthyChecks(), counts: Counts{Waiting: 3, Expiring: 2, Security: 1}}
	e, _, now := newEngine(t, srv.URL, []string{EventExpiring}, w)
	_ = e.Tick(context.Background())
	*now = t0.Add(debounce)
	_ = e.Tick(context.Background())
	if rcv.count() != 1 || rcv.got[0].Event != EventExpiring {
		t.Fatalf("only the subscribed event is sent: %d %+v", rcv.count(), rcv.got)
	}
	if rcv.got[0].Details["count"] != float64(2) {
		t.Errorf("details = %+v", rcv.got[0].Details)
	}
}

func TestEngine_SwitchingAnEventOffForgetsItWithoutResolving(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	w := &world{checks: []Check{{Name: "backup", Detail: "x"}}}
	e, st, now := newEngine(t, srv.URL, []string{EventBackup}, w)
	ctx := context.Background()
	_ = e.Tick(ctx)
	*now = t0.Add(debounce)
	_ = e.Tick(ctx)
	st.chans[0].Settings.Events = nil
	*now = t0.Add(10 * time.Minute)
	_ = e.Tick(ctx)
	if rcv.count() != 1 {
		t.Errorf("no message when an event is switched off, got %d", rcv.count())
	}
	if _, kept := st.states[EventBackup]; kept {
		t.Error("the state of an event that was switched off must be dropped")
	}
}

func TestEngine_DisabledOrMissingChannelSendsNothing(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	w := &world{checks: []Check{{Name: "backup", Detail: "x"}}}
	e, st, now := newEngine(t, srv.URL, []string{EventBackup}, w)
	st.chans[0].Enabled = false
	_ = e.Tick(context.Background())
	*now = t0.Add(time.Hour)
	_ = e.Tick(context.Background())
	st.chans = nil
	_ = e.Tick(context.Background())
	if rcv.count() != 0 {
		t.Errorf("got %d messages", rcv.count())
	}
}

func TestEngine_AnUnreadableSourceNeitherAlarmsNorResolves(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	w := &world{checks: []Check{{Name: "backup", Detail: "x"}}}
	e, _, now := newEngine(t, srv.URL, []string{EventBackup}, w)
	ctx := context.Background()
	_ = e.Tick(ctx)
	*now = t0.Add(debounce)
	_ = e.Tick(ctx) // announced
	e.src.Checks = func(context.Context) ([]Check, error) { return nil, errors.New("boom") }
	*now = t0.Add(time.Hour)
	_ = e.Tick(ctx)
	if rcv.count() != 1 {
		t.Errorf("an unreadable source must not produce a message, got %d", rcv.count())
	}
}

func TestEngine_SendTest(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	e, st, _ := newEngine(t, srv.URL, nil, &world{})
	res := e.SendTest(context.Background(), st.chans[0])
	if !res.OK() || rcv.count() != 1 || rcv.got[0].State != StateTest {
		t.Fatalf("test message: %+v %+v", res, rcv.got)
	}
	if len(st.log) != 1 || st.log[0].Event != "test" {
		t.Errorf("the test is logged: %+v", st.log)
	}
}

func TestSafeTick_TurnsAPanicIntoAnError(t *testing.T) {
	ch := Channel{Kind: KindWebhook, Enabled: true, Settings: Settings{Events: []string{EventHealth}}}
	e := NewEngine(newMemStore(ch), Sources{}, slog.New(slog.NewTextHandler(io.Discard, nil))) // nil Checks: calling it panics
	if err := e.safeTick(context.Background()); err == nil {
		t.Fatal("a panic inside the run must come back as an error")
	}
}

// The restore drill is its own event: a failed or overdue drill is announced, one that never
// ran (a skipped check) is not.
func TestEngine_AnnouncesAFailedRestoreDrill(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	w := &world{checks: append(healthyChecks(), Check{Name: "restore_drill", OK: true, Skipped: true, Detail: "no restore drill has run yet"})}
	e, _, now := newEngine(t, srv.URL, []string{EventDrill}, w)
	ctx := context.Background()
	tick := func(d time.Duration) {
		t.Helper()
		*now = t0.Add(d)
		if err := e.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	tick(0)
	tick(time.Hour)
	if rcv.count() != 0 {
		t.Fatalf("a drill that never ran sends nothing, got %d", rcv.count())
	}
	w.checks = []Check{{Name: "restore_drill", Detail: "the last restore drill failed: pg_restore reported errors"}}
	tick(2 * time.Hour)
	tick(2*time.Hour + debounce)
	if rcv.count() != 1 || !(strings.Contains(rcv.got[0].Text, "Restore drill: the last restore drill failed") && rcv.got[0].Event == EventDrill) {
		t.Fatalf("a failed drill is announced: %d %+v", rcv.count(), rcv.got)
	}
}
