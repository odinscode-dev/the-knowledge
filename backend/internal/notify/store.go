package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

// Querier is what pgxpool.Pool and pgx.Tx have in common.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PublicChannel is the secret-free view the dashboard shows and edits.
type PublicChannel struct {
	Kind      string
	Settings  Settings
	Enabled   bool
	UpdatedAt time.Time
	// Target is where messages go: the webhook's scheme and host without path or query (see
	// Label), the mail server's host. Empty when the sealed URL could not be opened.
	Target string
	// HasSecret is whether a signing secret (webhook) or SMTP password (e-mail) is set;
	// only known when the box could open the secrets.
	HasSecret bool
}

// SaveChannel replaces the stored channel of its kind.
func SaveChannel(ctx context.Context, q Querier, box *backup.SecretBox, c Channel) error {
	if err := c.Normalize(); err != nil {
		return err
	}
	settings, err := json.Marshal(c.Settings)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(c.Secrets)
	if err != nil {
		return err
	}
	sealed, err := box.Seal(plain)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		insert into auth_admin.notification_channel (kind, enabled, settings, secrets, updated_at)
		values ($1, $2, $3, $4, now())
		on conflict (kind) do update set enabled = excluded.enabled, settings = excluded.settings,
			secrets = excluded.secrets, updated_at = now()`,
		c.Kind, c.Enabled, settings, sealed)
	return err
}

// LoadChannel reads and opens the channel of a kind; nil means none is configured.
func LoadChannel(ctx context.Context, q Querier, box *backup.SecretBox, kind string) (*Channel, error) {
	var c Channel
	var raw, sealed []byte
	err := q.QueryRow(ctx, `
		select kind, settings, secrets, enabled from auth_admin.notification_channel where kind = $1`, kind).
		Scan(&c.Kind, &raw, &sealed, &c.Enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &c.Settings); err != nil {
		return nil, err
	}
	plain, err := box.Open(sealed)
	if err != nil {
		return nil, err
	}
	return &c, json.Unmarshal(plain, &c.Secrets)
}

// LoadChannels reads and opens every configured channel; one that cannot be opened (the
// key changed) is left out and reported with the rest, so the others keep working.
func LoadChannels(ctx context.Context, q Querier, box *backup.SecretBox) ([]Channel, error) {
	var out []Channel
	var firstErr error
	for _, kind := range Kinds {
		ch, err := LoadChannel(ctx, q, box, kind)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s channel: %w", kind, err)
			}
			continue
		}
		if ch != nil {
			out = append(out, *ch)
		}
	}
	return out, firstErr
}

// LoadPublic reads a channel for the dashboard. With a box the target host is shown;
// without one (no KS_SECRETS_KEY) only the settings are.
func LoadPublic(ctx context.Context, q Querier, box *backup.SecretBox, kind string) (*PublicChannel, error) {
	var p PublicChannel
	var raw, sealed []byte
	err := q.QueryRow(ctx, `
		select kind, settings, secrets, enabled, updated_at from auth_admin.notification_channel where kind = $1`, kind).
		Scan(&p.Kind, &raw, &sealed, &p.Enabled, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &p.Settings); err != nil {
		return nil, err
	}
	if p.Settings.Mail != nil {
		p.Target = p.Settings.Mail.Host
	}
	if box != nil {
		if plain, openErr := box.Open(sealed); openErr == nil {
			var s Secrets
			if json.Unmarshal(plain, &s) == nil {
				if s.URL != "" {
					p.Target = Label(s.URL)
				}
				p.HasSecret = s.SigningSecret != "" || s.SMTPPassword != ""
			}
		}
	}
	return &p, nil
}

// DeleteChannel forgets a channel and what it had been told. The log stays: it is the
// record of what went out.
func DeleteChannel(ctx context.Context, q Querier, kind string) error {
	if _, err := q.Exec(ctx, `delete from auth_admin.notification_channel where kind = $1`, kind); err != nil {
		return err
	}
	if kind == KindWebhook {
		// The webhook's keys are the bare events; every other channel's have a prefix.
		_, err := q.Exec(ctx, `delete from auth_admin.notification_state where event_key not like '%:%'`)
		return err
	}
	_, err := q.Exec(ctx, `delete from auth_admin.notification_state where event_key like $1`, kind+":%")
	return err
}

// State is what the channel has been told about one event.
type State struct {
	Key         string
	FiringSince *time.Time
	ToldFiring  bool
	LastSentAt  *time.Time
	LastErrorAt *time.Time
}

// LoadStates reads every state row, by event key.
func LoadStates(ctx context.Context, q Querier) (map[string]State, error) {
	rows, err := q.Query(ctx, `select event_key, firing_since, told_firing, last_sent_at, last_error_at from auth_admin.notification_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]State{}
	for rows.Next() {
		var s State
		if err := rows.Scan(&s.Key, &s.FiringSince, &s.ToldFiring, &s.LastSentAt, &s.LastErrorAt); err != nil {
			return nil, err
		}
		out[s.Key] = s
	}
	return out, rows.Err()
}

// SaveState writes one state row.
func SaveState(ctx context.Context, q Querier, s State) error {
	_, err := q.Exec(ctx, `
		insert into auth_admin.notification_state (event_key, firing_since, told_firing, last_sent_at, last_error_at)
		values ($1, $2, $3, $4, $5)
		on conflict (event_key) do update set firing_since = excluded.firing_since, told_firing = excluded.told_firing,
			last_sent_at = excluded.last_sent_at, last_error_at = excluded.last_error_at`,
		s.Key, s.FiringSince, s.ToldFiring, s.LastSentAt, s.LastErrorAt)
	return err
}

// DeleteState forgets one event, used when it is switched off.
func DeleteState(ctx context.Context, q Querier, key string) error {
	_, err := q.Exec(ctx, `delete from auth_admin.notification_state where event_key = $1`, key)
	return err
}

// LogEntry is one send, as the dashboard lists it.
type LogEntry struct {
	At         time.Time `json:"at"`
	Channel    string    `json:"channel"`
	Event      string    `json:"event"`
	State      string    `json:"state"`
	OK         bool      `json:"ok"`
	HTTPStatus int       `json:"http_status,omitempty"`
	Detail     string    `json:"detail,omitempty"`
}

// keepLog is how many log rows are kept.
const keepLog = 200

// AppendLog records a send and drops the oldest rows beyond keepLog.
func AppendLog(ctx context.Context, q Querier, e LogEntry) error {
	var status *int
	if e.HTTPStatus != 0 {
		status = &e.HTTPStatus
	}
	channel := e.Channel
	if channel == "" {
		channel = KindWebhook
	}
	if _, err := q.Exec(ctx, `
		insert into auth_admin.notification_log (channel, event, state, ok, http_status, detail)
		values ($1, $2, $3, $4, $5, $6)`, channel, e.Event, e.State, e.OK, status, e.Detail); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `
		delete from auth_admin.notification_log
		where id <= (select max(id) from auth_admin.notification_log) - $1`, keepLog)
	return err
}

// ListLog returns the newest entries first.
func ListLog(ctx context.Context, q Querier, limit int) ([]LogEntry, error) {
	rows, err := q.Query(ctx, `
		select at, channel, event, state, ok, coalesce(http_status, 0), detail
		from auth_admin.notification_log order by id desc limit $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogEntry{}
	for rows.Next() {
		var e LogEntry
		if err := rows.Scan(&e.At, &e.Channel, &e.Event, &e.State, &e.OK, &e.HTTPStatus, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
