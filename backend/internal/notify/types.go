// Package notify tells an operator, by webhook or e-mail, when something needs attention:
// the backup failed or is late, the off-site copy is
// stuck, a service stopped answering, documents wait for approval or are about to
// expire, accounts show a pattern of hidden hits.
//
// The engine looks at these conditions once a minute. A problem is announced once
// (after it has held for a couple of minutes), repeated after a day while it lasts,
// and reported as resolved when it is gone, so a monitor gets one message per change
// and not one per check. What the channel has been told is kept in the database, so a
// restart does not announce everything again.
package notify

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
)

// The channel kinds. Each is configured once per installation.
const (
	KindWebhook = "webhook"
	KindEmail   = "email"
)

// Kinds lists the channel kinds in the order the dashboard shows them.
var Kinds = []string{KindWebhook, KindEmail}

// StateKey is the key under which a channel's state of an event is kept: the webhook's is
// the bare event (as it was before there was a second channel), every other channel's
// has its kind in front.
func StateKey(kind, event string) string {
	if kind == KindWebhook {
		return event
	}
	return kind + ":" + event
}

// The events a channel can subscribe to.
const (
	EventBackup    = "backup"    // the local backup failed, never ran or is older than 36 hours
	EventOffsite   = "offsite"   // the copy to the off-site target failed or is too old
	EventDrill     = "drill"     // the last restore drill failed or is overdue (scripts/restore-drill.sh)
	EventHealth    = "health"    // the database or the embedding service does not answer
	EventApprovals = "approvals" // documents wait for approval for longer than the threshold
	EventExpiring  = "expiring"  // approved documents expire within the threshold
	EventSecurity  = "security"  // accounts with a pattern of hidden hits (security_alerts)
	EventDigest    = "digest"    // the weekly overview: not a problem, a scheduled message
)

// Events lists every event in the order the dashboard shows them.
var Events = []string{EventBackup, EventOffsite, EventDrill, EventHealth, EventApprovals, EventExpiring, EventSecurity, EventDigest}

// ValidEvent reports whether e is a known event.
func ValidEvent(e string) bool {
	for _, known := range Events {
		if e == known {
			return true
		}
	}
	return false
}

// Thresholds of the two count-based events, and their limits.
const (
	DefaultApprovalsAfterHours = 24
	DefaultExpiringWithinDays  = 7
	MaxApprovalsAfterHours     = 24 * 90
	MaxExpiringWithinDays      = 365
	DefaultDigestWeekday       = 1 // Monday
	DefaultDigestHour          = 8
)

// Errors a caller can turn into a message for the admin.
var (
	ErrURLInvalid    = errors.New("the webhook URL must be an http:// or https:// address")
	ErrEventUnknown  = errors.New("unknown event")
	ErrThresholdOver = errors.New("a threshold is out of range")
	ErrURLRequired   = errors.New("a webhook URL is required")

	ErrMailHostRequired = errors.New("an SMTP server is required")
	ErrMailPortInvalid  = errors.New("the SMTP port must be between 1 and 65535")
	ErrMailSecurity     = errors.New("the connection security must be starttls, tls or none")
	ErrMailFromInvalid  = errors.New("the sender is not a valid e-mail address")
	ErrMailToInvalid    = errors.New("the recipients must be one to ten valid e-mail addresses")
	ErrMailInsecureAuth = errors.New("a password is not sent over a connection without encryption")
)

// maxURLLength bounds what is stored; real webhook URLs are a few hundred characters.
const maxURLLength = 2000

// Connection security of the SMTP server.
const (
	SecurityStartTLS = "starttls" // plain connection, upgraded to TLS before anything is sent (port 587)
	SecurityTLS      = "tls"      // TLS from the first byte (port 465)
	SecurityNone     = "none"     // no encryption; only for a relay on a trusted network
)

// MailSettings say where an e-mail goes. None of it is secret (the password is), so it is
// shown again when the admin edits the channel.
type MailSettings struct {
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Security string   `json:"security"`
	Username string   `json:"username,omitempty"`
	From     string   `json:"from"`
	To       []string `json:"to"`
}

// maxRecipients bounds a channel's list: a few operators, not a mailing list.
const maxRecipients = 10

// Settings are the parts of a channel that are not secret.
type Settings struct {
	Events              []string `json:"events"`
	ApprovalsAfterHours int      `json:"approvals_after_hours"`
	ExpiringWithinDays  int      `json:"expiring_within_days"`
	// DigestWeekday (1 = Monday … 7 = Sunday, 0 = Monday) and DigestHour (0–23, nil =
	// 8) say when the weekly overview goes out, in the server's local time.
	DigestWeekday int  `json:"digest_weekday,omitempty"`
	DigestHour    *int `json:"digest_hour,omitempty"`
	// Mail is set for the e-mail channel only.
	Mail *MailSettings `json:"mail,omitempty"`
}

// Secrets are sealed in the database: Slack and Mattermost put the key into the URL,
// the signing secret proves to the receiver that a message is ours, and the SMTP
// password opens the mail server.
type Secrets struct {
	URL           string `json:"url,omitempty"`
	SigningSecret string `json:"signing_secret,omitempty"`
	SMTPPassword  string `json:"smtp_password,omitempty"`
}

// Channel is a webhook or an e-mail channel as configured.
type Channel struct {
	Kind     string
	Settings Settings
	Secrets  Secrets
	Enabled  bool
}

// Normalize checks the channel and puts it in its canonical form: events in the
// dashboard's order without duplicates, thresholds filled with their defaults.
func (c *Channel) Normalize() error {
	switch c.Kind {
	case KindWebhook:
		if err := c.normalizeWebhook(); err != nil {
			return err
		}
	case KindEmail:
		if err := c.normalizeMail(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown channel kind %q", c.Kind)
	}
	return c.normalizeEvents()
}

func (c *Channel) normalizeWebhook() error {
	c.Secrets.URL = strings.TrimSpace(c.Secrets.URL)
	if c.Secrets.URL == "" {
		return ErrURLRequired
	}
	u, err := url.Parse(c.Secrets.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		len(c.Secrets.URL) > maxURLLength || strings.ContainsAny(c.Secrets.URL, " \t\r\n") {
		return ErrURLInvalid
	}
	c.Settings.Mail = nil
	return nil
}

// defaultPort is the port a security mode conventionally uses.
func defaultPort(security string) int {
	switch security {
	case SecurityTLS:
		return 465
	case SecurityNone:
		return 25
	default:
		return 587
	}
}

func (c *Channel) normalizeMail() error {
	m := c.Settings.Mail
	if m == nil {
		return ErrMailHostRequired
	}
	m.Host = strings.TrimSpace(m.Host)
	if m.Host == "" || strings.ContainsAny(m.Host, " \t\r\n/@") || len(m.Host) > 253 {
		return ErrMailHostRequired
	}
	if m.Security == "" {
		m.Security = SecurityStartTLS
	}
	if m.Security != SecurityStartTLS && m.Security != SecurityTLS && m.Security != SecurityNone {
		return ErrMailSecurity
	}
	if m.Port == 0 {
		m.Port = defaultPort(m.Security)
	}
	if m.Port < 1 || m.Port > 65535 {
		return ErrMailPortInvalid
	}
	m.Username = strings.TrimSpace(m.Username)
	if len(m.Username) > 254 || strings.ContainsAny(m.Username, "\r\n") {
		return ErrMailFromInvalid
	}
	// A password never travels in the clear.
	if m.Security == SecurityNone && (m.Username != "" || c.Secrets.SMTPPassword != "") {
		return ErrMailInsecureAuth
	}
	from, err := mail.ParseAddress(strings.TrimSpace(m.From))
	if err != nil || len(m.From) > 254 {
		return ErrMailFromInvalid
	}
	m.From = from.String()
	if len(m.To) == 0 || len(m.To) > maxRecipients {
		return ErrMailToInvalid
	}
	seen := map[string]bool{}
	to := make([]string, 0, len(m.To))
	for _, raw := range m.To {
		addr, err := mail.ParseAddress(strings.TrimSpace(raw))
		if err != nil || len(raw) > 254 {
			return ErrMailToInvalid
		}
		if key := strings.ToLower(addr.Address); !seen[key] {
			seen[key] = true
			to = append(to, addr.String())
		}
	}
	m.To = to
	c.Secrets.URL, c.Secrets.SigningSecret = "", ""
	return nil
}

func (c *Channel) normalizeEvents() error {
	want := map[string]bool{}
	for _, e := range c.Settings.Events {
		if !ValidEvent(e) {
			return fmt.Errorf("%w: %q", ErrEventUnknown, e)
		}
		want[e] = true
	}
	c.Settings.Events = c.Settings.Events[:0:0]
	for _, e := range Events {
		if want[e] {
			c.Settings.Events = append(c.Settings.Events, e)
		}
	}
	if c.Settings.ApprovalsAfterHours == 0 {
		c.Settings.ApprovalsAfterHours = DefaultApprovalsAfterHours
	}
	if c.Settings.ExpiringWithinDays == 0 {
		c.Settings.ExpiringWithinDays = DefaultExpiringWithinDays
	}
	if c.Settings.DigestWeekday == 0 {
		c.Settings.DigestWeekday = DefaultDigestWeekday
	}
	if c.Settings.DigestHour == nil {
		h := DefaultDigestHour
		c.Settings.DigestHour = &h
	}
	if c.Settings.DigestWeekday < 1 || c.Settings.DigestWeekday > 7 || *c.Settings.DigestHour < 0 || *c.Settings.DigestHour > 23 {
		return ErrThresholdOver
	}
	if c.Settings.ApprovalsAfterHours < 1 || c.Settings.ApprovalsAfterHours > MaxApprovalsAfterHours ||
		c.Settings.ExpiringWithinDays < 1 || c.Settings.ExpiringWithinDays > MaxExpiringWithinDays {
		return ErrThresholdOver
	}
	return nil
}

// Subscribed reports whether the channel wants messages about the event.
func (c Channel) Subscribed(event string) bool {
	for _, e := range c.Settings.Events {
		if e == event {
			return true
		}
	}
	return false
}

// Label is where the messages go, without the path or query: those may carry the key.
func Label(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
