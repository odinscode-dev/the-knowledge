package notify

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

// Timing of the engine.
const (
	tickEvery = time.Minute
	// A problem is announced only after it has held this long, so a restart of one
	// service or a single failed check does not page anybody.
	debounce = 2 * time.Minute
	// A problem that lasts is mentioned again after this long.
	repeatAfter = 24 * time.Hour
	// A failed send is tried again after this long.
	retryAfter = 5 * time.Minute
	// The first look comes a little after the start: the services are still coming up.
	firstTickAfter = 30 * time.Second
)

// Check is one result of the health checks (database, backup, off-site copy, embedding
// service), the same lines the status endpoint reports.
type Check struct {
	Name    string
	OK      bool
	Skipped bool
	Detail  string
}

// Counts are what the document-related events look at.
type Counts struct {
	Waiting  int // drafts waiting for approval for longer than the threshold
	Expiring int // approved documents whose validity ends within the threshold
	Security int // accounts with a pattern of hidden hits
}

// DigestDepartment is one department's activity in the weekly overview.
type DigestDepartment struct {
	Name    string `json:"name"`
	New     int    `json:"new"`
	Changed int    `json:"changed"`
}

// Digest is what the weekly overview reports: numbers only, and the departments
// they belong to — never accounts or document titles.
type Digest struct {
	NewDocuments     int                `json:"new_documents"`
	ChangedDocuments int                `json:"changed_documents"`
	Expiring         int                `json:"expiring"`
	Waiting          int                `json:"waiting"`
	CuratorOpen      int                `json:"curator_open"`
	Departments      []DigestDepartment `json:"departments"`
}

// digestExpiringDays is how far ahead the overview looks for expiring documents.
const digestExpiringDays = 14

// digestMinGap keeps a channel from receiving two overviews in one week, also after
// a restart or a changed weekday.
const digestMinGap = 6 * 24 * time.Hour

// Sources are where the engine reads from; tests replace them.
type Sources struct {
	Checks   func(ctx context.Context) ([]Check, error)
	Counts   func(ctx context.Context, approvalsAfterHours, expiringWithinDays int) (Counts, error)
	Digest   func(ctx context.Context, since time.Time, expiringDays int) (Digest, error)
	Instance func(ctx context.Context) string
}

// condition is whether an event's problem holds right now.
type condition struct {
	firing  bool
	summary string
	details map[string]any
}

// Titles of the events as they read in a resolved message.
var eventTitles = map[string]string{
	EventBackup:    "Backups",
	EventOffsite:   "Off-site copy",
	EventDrill:     "Restore drill",
	EventHealth:    "Services",
	EventApprovals: "Documents waiting for approval",
	EventExpiring:  "Documents about to expire",
	EventSecurity:  "Security alerts",
}

// conditions turns the readings into one condition per subscribed event. An event whose
// source could not be read is left out: no reading is neither a problem nor its end.
func conditions(ctx context.Context, set Settings, src Sources, subscribed func(string) bool) (map[string]condition, []error) {
	out := map[string]condition{}
	var problems []error

	if subscribed(EventBackup) || subscribed(EventOffsite) || subscribed(EventDrill) || subscribed(EventHealth) {
		checks, err := src.Checks(ctx)
		if err != nil {
			problems = append(problems, fmt.Errorf("health checks: %w", err))
		} else {
			byName := map[string]Check{}
			for _, c := range checks {
				byName[c.Name] = c
			}
			if subscribed(EventBackup) {
				out[EventBackup] = fromCheck(byName["backup"], "Backups: ")
			}
			if subscribed(EventOffsite) {
				out[EventOffsite] = fromCheck(byName["offsite"], "Off-site copy: ")
			}
			if subscribed(EventDrill) {
				out[EventDrill] = fromCheck(byName["restore_drill"], "Restore drill: ")
			}
			if subscribed(EventHealth) {
				var down []string
				for _, name := range []string{"database", "embeddings"} {
					if c, ok := byName[name]; ok && !c.OK && !c.Skipped {
						down = append(down, name)
					}
				}
				cond := condition{}
				if len(down) > 0 {
					cond = condition{firing: true, summary: "Not answering: " + strings.Join(down, ", "), details: map[string]any{"services": down}}
				}
				out[EventHealth] = cond
			}
		}
	}

	if subscribed(EventApprovals) || subscribed(EventExpiring) || subscribed(EventSecurity) {
		counts, err := src.Counts(ctx, set.ApprovalsAfterHours, set.ExpiringWithinDays)
		if err != nil {
			problems = append(problems, fmt.Errorf("counts: %w", err))
		} else {
			if subscribed(EventApprovals) {
				out[EventApprovals] = fromCount(counts.Waiting,
					fmt.Sprintf("%d document(s) have been waiting for approval for more than %d hours", counts.Waiting, set.ApprovalsAfterHours))
			}
			if subscribed(EventExpiring) {
				out[EventExpiring] = fromCount(counts.Expiring,
					fmt.Sprintf("%d document(s) expire within %d days", counts.Expiring, set.ExpiringWithinDays))
			}
			if subscribed(EventSecurity) {
				out[EventSecurity] = fromCount(counts.Security,
					fmt.Sprintf("%d account(s) repeatedly searched for material they may not see", counts.Security))
			}
		}
	}
	return out, problems
}

func fromCheck(c Check, prefix string) condition {
	if c.OK || c.Skipped || c.Name == "" {
		return condition{}
	}
	return condition{firing: true, summary: prefix + c.Detail, details: map[string]any{"detail": c.Detail}}
}

func fromCount(n int, summary string) condition {
	if n <= 0 {
		return condition{}
	}
	return condition{firing: true, summary: summary, details: map[string]any{"count": n}}
}

// action is what the engine does about an event on this tick.
type action int

const (
	actNone action = iota
	actFiring
	actRepeat
	actResolved
)

// decide moves one event's state forward and says what to send. It is pure: the caller
// sends, then records the outcome with sent.
func decide(st State, firing bool, now time.Time) (State, action) {
	retryOK := st.LastErrorAt == nil || now.Sub(*st.LastErrorAt) >= retryAfter
	if firing {
		if st.FiringSince == nil {
			t := now
			st.FiringSince = &t
		}
		switch {
		case !st.ToldFiring && now.Sub(*st.FiringSince) >= debounce && retryOK:
			return st, actFiring
		case st.ToldFiring && st.LastSentAt != nil && now.Sub(*st.LastSentAt) >= repeatAfter && retryOK:
			return st, actRepeat
		}
		return st, actNone
	}
	st.FiringSince = nil
	if st.ToldFiring && retryOK {
		return st, actResolved
	}
	if !st.ToldFiring {
		st.LastErrorAt = nil
	}
	return st, actNone
}

// sent records how a send went.
func sent(st State, a action, ok bool, now time.Time) State {
	if !ok {
		t := now
		st.LastErrorAt = &t
		return st
	}
	t := now
	st.LastSentAt = &t
	st.LastErrorAt = nil
	st.ToldFiring = a != actResolved
	return st
}

// Store is where the engine keeps what it needs between ticks. The database implements
// it (NewStore); tests use a plain one in memory.
type Store interface {
	// Channels returns the configured channels that can be opened. An error comes with
	// whatever could be read: a channel whose secrets do not open must not silence the
	// other one.
	Channels(ctx context.Context) ([]Channel, error)
	States(ctx context.Context) (map[string]State, error)
	SaveState(ctx context.Context, s State) error
	DeleteState(ctx context.Context, key string) error
	AppendLog(ctx context.Context, e LogEntry) error
}

// dbStore is the Store over the database. Without a box (no KS_SECRETS_KEY) there is no
// channel to open, so the engine stays idle.
type dbStore struct {
	q   Querier
	box *backup.SecretBox
}

// NewStore returns the Store over the database.
func NewStore(q Querier, box *backup.SecretBox) Store { return dbStore{q: q, box: box} }

func (s dbStore) Channels(ctx context.Context) ([]Channel, error) {
	if s.box == nil {
		return nil, nil
	}
	return LoadChannels(ctx, s.q, s.box)
}
func (s dbStore) States(ctx context.Context) (map[string]State, error) { return LoadStates(ctx, s.q) }
func (s dbStore) SaveState(ctx context.Context, st State) error        { return SaveState(ctx, s.q, st) }
func (s dbStore) DeleteState(ctx context.Context, key string) error {
	return DeleteState(ctx, s.q, key)
}
func (s dbStore) AppendLog(ctx context.Context, e LogEntry) error { return AppendLog(ctx, s.q, e) }

// Engine watches the conditions and sends the messages.
type Engine struct {
	store  Store
	src    Sources
	client *Client
	logger *slog.Logger
	now    func() time.Time
}

// NewEngine returns an engine over the store.
func NewEngine(store Store, src Sources, logger *slog.Logger) *Engine {
	return &Engine{store: store, src: src, client: NewClient(), logger: logger, now: time.Now}
}

// Run ticks until the context ends.
func (e *Engine) Run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(firstTickAfter):
	}
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		if err := e.safeTick(ctx); err != nil && ctx.Err() == nil {
			e.logger.Error("notification run failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick looks at every subscribed event of every channel once and sends what is due.
func (e *Engine) Tick(ctx context.Context) error {
	channels, err := e.store.Channels(ctx)
	if err != nil {
		// What could be read is still served; the failure is for the log.
		e.logger.Warn("notifications: a channel cannot be opened (is KS_SECRETS_KEY the key it was saved with?)", "err", err)
	}
	states, serr := e.store.States(ctx)
	if serr != nil {
		return fmt.Errorf("reading the notification state: %w", serr)
	}
	instance := e.src.Instance(ctx)
	var firstErr error
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if err := e.tickChannel(ctx, ch, states, instance); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// tickChannel looks at one channel's events.
func (e *Engine) tickChannel(ctx context.Context, ch Channel, states map[string]State, instance string) error {
	// An event switched off forgets what it had been told, without saying "resolved".
	for _, event := range Events {
		key := StateKey(ch.Kind, event)
		if _, held := states[key]; held && !ch.Subscribed(event) {
			if err := e.store.DeleteState(ctx, key); err != nil {
				return err
			}
			delete(states, key)
		}
	}

	if ch.Subscribed(EventDigest) {
		if err := e.maybeSendDigest(ctx, ch, states, instance); err != nil {
			return err
		}
	}

	conds, problems := conditions(ctx, ch.Settings, e.src, ch.Subscribed)
	for _, p := range problems {
		e.logger.Warn("notifications: a reading failed, the events that depend on it are skipped", "channel", ch.Kind, "err", p)
	}

	events := make([]string, 0, len(conds))
	for k := range conds {
		events = append(events, k)
	}
	sort.Strings(events)
	now := e.now()
	for _, event := range events {
		cond := conds[event]
		key := StateKey(ch.Kind, event)
		st, ok := states[key]
		if !ok {
			st = State{Key: key}
		}
		next, act := decide(st, cond.firing, now)
		if act != actNone {
			p := payloadFor(event, act, cond, instance, now)
			res := e.client.Send(ctx, ch, p)
			next = sent(next, act, res.OK(), now)
			e.record(ctx, ch.Kind, event, p.State, res, now)
			if !res.OK() {
				e.logger.Warn("notifications: a message was not delivered", "channel", ch.Kind, "event", event, "state", p.State, "detail", res.Detail)
			}
		}
		if err := e.store.SaveState(ctx, next); err != nil {
			return fmt.Errorf("saving the notification state: %w", err)
		}
		states[key] = next
	}
	return nil
}

// maybeSendDigest sends the weekly overview when the channel's weekday and hour have
// come and none went out in the last six days. A failed send is tried again after
// retryAfter, within the same day.
func (e *Engine) maybeSendDigest(ctx context.Context, ch Channel, states map[string]State, instance string) error {
	if e.src.Digest == nil {
		return nil
	}
	now := e.now()
	weekday, hour := ch.Settings.DigestWeekday, DefaultDigestHour
	if weekday == 0 {
		weekday = DefaultDigestWeekday
	}
	if ch.Settings.DigestHour != nil {
		hour = *ch.Settings.DigestHour
	}
	iso := int(now.Weekday())
	if iso == 0 {
		iso = 7
	}
	if iso != weekday || now.Hour() < hour {
		return nil
	}
	key := StateKey(ch.Kind, EventDigest)
	st := states[key]
	st.Key = key
	if st.LastSentAt != nil && now.Sub(*st.LastSentAt) < digestMinGap {
		return nil
	}
	if st.LastErrorAt != nil && now.Sub(*st.LastErrorAt) < retryAfter {
		return nil
	}
	since := now.Add(-7 * 24 * time.Hour)
	d, err := e.src.Digest(ctx, since, digestExpiringDays)
	if err != nil {
		e.logger.Warn("notifications: the weekly overview cannot be read", "channel", ch.Kind, "err", err)
		return nil
	}
	p := Payload{
		Text: digestText(instance, d), Event: EventDigest, State: StateDigest, Instance: instance, Time: now.UTC(),
		Details: map[string]any{
			"since": since.UTC().Format(time.RFC3339), "new_documents": d.NewDocuments, "changed_documents": d.ChangedDocuments,
			"expiring": d.Expiring, "waiting": d.Waiting, "curator_open": d.CuratorOpen,
		},
	}
	res := e.client.Send(ctx, ch, p)
	e.record(ctx, ch.Kind, EventDigest, StateDigest, res, now)
	if res.OK() {
		st.LastSentAt, st.LastErrorAt = &now, nil
	} else {
		st.LastErrorAt = &now
		e.logger.Warn("notifications: the weekly overview was not delivered", "channel", ch.Kind, "detail", res.Detail)
	}
	if err := e.store.SaveState(ctx, st); err != nil {
		return fmt.Errorf("saving the notification state: %w", err)
	}
	states[key] = st
	return nil
}

// digestText is the overview as it reads in a message.
func digestText(instance string, d Digest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] Weekly overview: %d new and %d changed document(s) in the last 7 days.", instance, d.NewDocuments, d.ChangedDocuments)
	for _, dep := range d.Departments {
		fmt.Fprintf(&b, "\n- %s: %d new, %d changed", dep.Name, dep.New, dep.Changed)
	}
	fmt.Fprintf(&b, "\n%d document(s) expire within %d days, %d wait for approval, the curator has %d open finding(s).",
		d.Expiring, digestExpiringDays, d.Waiting, d.CuratorOpen)
	return b.String()
}

// record writes a send into the log; a log that cannot be written is only reported.
func (e *Engine) record(ctx context.Context, kind, event, state string, res Result, now time.Time) {
	err := e.store.AppendLog(ctx, LogEntry{At: now, Channel: kind, Event: event, State: state, OK: res.OK(), HTTPStatus: res.Status, Detail: res.Detail})
	if err != nil {
		e.logger.Error("notifications: cannot write the log", "err", err)
	}
}

// payloadFor builds the message for an event and an action.
func payloadFor(key string, act action, cond condition, instance string, now time.Time) Payload {
	p := Payload{Event: key, Instance: instance, Time: now.UTC(), Details: cond.details}
	switch act {
	case actResolved:
		p.State = StateResolved
		p.Text = fmt.Sprintf("[%s] Back in order: %s", instance, eventTitles[key])
		p.Details = nil
	case actRepeat:
		p.State, p.Repeat = StateFiring, true
		p.Text = fmt.Sprintf("[%s] Still open: %s", instance, cond.summary)
	default:
		p.State = StateFiring
		p.Text = fmt.Sprintf("[%s] %s", instance, cond.summary)
	}
	return p
}

// SendTest sends a test message to a channel and records it in the log, whether or not
// the channel is switched on: the admin presses the button to see that it works.
func (e *Engine) SendTest(ctx context.Context, ch Channel) Result {
	now := e.now()
	instance := e.src.Instance(ctx)
	how := "the webhook works"
	if ch.Kind == KindEmail {
		how = "the e-mail channel works"
	}
	res := e.client.Send(ctx, ch, Payload{
		Text:     fmt.Sprintf("[%s] Test message from The Knowledge: %s.", instance, how),
		Event:    "test",
		State:    StateTest,
		Instance: instance,
		Time:     now.UTC(),
	})
	e.record(ctx, ch.Kind, "test", StateTest, res, now)
	return res
}

// safeTick is Tick that turns a panic into an error: the engine runs in a
// goroutine of the server, and a panic there would take the whole process down
// for the sake of a notification.
func (e *Engine) safeTick(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("notification run panicked: %v", r)
		}
	}()
	return e.Tick(ctx)
}
