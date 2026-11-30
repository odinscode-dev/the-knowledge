package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// States of a message.
const (
	StateFiring   = "firing"
	StateResolved = "resolved"
	StateTest     = "test"
	StateDigest   = "digest"
)

// Payload is the JSON body of a webhook call. Text is a sentence a chat tool shows as it
// is (Slack and Mattermost incoming webhooks read the `text` field); the other fields
// are for a program on the receiving end.
type Payload struct {
	Text     string         `json:"text"`
	Event    string         `json:"event"`
	State    string         `json:"state"`
	Repeat   bool           `json:"repeat,omitempty"`
	Instance string         `json:"instance"`
	Time     time.Time      `json:"time"`
	Details  map[string]any `json:"details,omitempty"`
}

// sendTimeout bounds one call; the receiver is somebody else's server.
const sendTimeout = 10 * time.Second

// Client sends payloads. The zero value is not usable; use NewClient.
type Client struct {
	http *http.Client
	// mailTLS builds the TLS settings for an SMTP connection to host; tests replace it
	// to trust a certificate of their own.
	mailTLS func(host string) *tls.Config
}

// NewClient returns a client that does not follow redirects: a 3xx from the receiver is a
// failure to fix in the settings, not a reason to repeat the POST somewhere else.
func NewClient() *Client {
	return &Client{
		http: &http.Client{
			Timeout:       sendTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		mailTLS: func(host string) *tls.Config { return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12} },
	}
}

// Sign returns the value of the X-TK-Signature header: the timestamp and an HMAC-SHA256 of
// "<timestamp>.<body>" under the signing secret, hex-coded. The receiver recomputes it
// and rejects a timestamp that is too old.
func Sign(secret string, at time.Time, body []byte) string {
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// Result is how a send went.
type Result struct {
	Status int    // HTTP status of a webhook; 0 when there was no answer, and for e-mail
	Sent   bool   // the mail server accepted the message
	Detail string // short reason on failure
}

// OK reports whether the receiver accepted the message: any 2xx from a webhook, or the
// mail server's acceptance.
func (r Result) OK() bool { return r.Sent || (r.Status >= 200 && r.Status < 300) }

// Send delivers the payload through the channel.
func (c *Client) Send(ctx context.Context, ch Channel, p Payload) Result {
	if ch.Kind == KindEmail {
		return c.sendMail(ctx, ch, p)
	}
	body, err := json.Marshal(p)
	if err != nil {
		return Result{Detail: "cannot encode the message"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.Secrets.URL, bytes.NewReader(body))
	if err != nil {
		return Result{Detail: "the webhook URL cannot be used"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "TheKnowledge-Notifier/1")
	req.Header.Set("X-TK-Event", p.Event)
	if ch.Secrets.SigningSecret != "" {
		req.Header.Set("X-TK-Signature", Sign(ch.Secrets.SigningSecret, p.Time, body))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The error text of net/http can contain the URL, and the URL can be the secret.
		return Result{Detail: "no answer from " + Label(ch.Secrets.URL)}
	}
	defer func() { _ = resp.Body.Close() }()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	res := Result{Status: resp.StatusCode}
	if !res.OK() {
		res.Detail = fmt.Sprintf("%s answered %d", Label(ch.Secrets.URL), resp.StatusCode)
		if len(snippet) > 0 {
			res.Detail += ": " + string(bytes.TrimSpace(snippet))
		}
	}
	return res
}
