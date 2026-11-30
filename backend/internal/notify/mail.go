package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// mailTimeout bounds a whole delivery, connection to QUIT; the mail server is somebody
// else's too.
const mailTimeout = 20 * time.Second

// maxSubject keeps a subject within what mail clients show.
const maxSubject = 150

// sendMail delivers the payload as a plain-text message to the channel's recipients.
func (c *Client) sendMail(ctx context.Context, ch Channel, p Payload) Result {
	m := ch.Settings.Mail
	if m == nil {
		return Result{Detail: "the e-mail channel has no server set"}
	}
	msg, err := buildMessage(m, p)
	if err != nil {
		return Result{Detail: "cannot build the message"}
	}
	where := net.JoinHostPort(m.Host, strconv.Itoa(m.Port))

	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	dialer := &net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", where)
	if err != nil {
		return Result{Detail: "cannot reach " + where}
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if m.Security == SecurityTLS {
		tlsConn := tls.Client(conn, c.mailTLS(m.Host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return Result{Detail: "no TLS with " + where + ": " + shortErr(err)}
		}
		conn = tlsConn
	}
	client, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		_ = conn.Close()
		return Result{Detail: where + " did not greet: " + shortErr(err)}
	}
	defer func() { _ = client.Close() }()

	if m.Security == SecurityStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return Result{Detail: where + " does not offer STARTTLS"}
		}
		if err := client.StartTLS(c.mailTLS(m.Host)); err != nil {
			return Result{Detail: "STARTTLS with " + where + " failed: " + shortErr(err)}
		}
	}
	if m.Username != "" || ch.Secrets.SMTPPassword != "" {
		if err := client.Auth(smtp.PlainAuth("", m.Username, ch.Secrets.SMTPPassword, m.Host)); err != nil {
			return Result{Detail: where + " refused the login: " + shortErr(err)}
		}
	}
	from, err := mail.ParseAddress(m.From)
	if err != nil {
		return Result{Detail: "the sender address cannot be used"}
	}
	if err := client.Mail(from.Address); err != nil {
		return Result{Detail: where + " refused the sender: " + shortErr(err)}
	}
	accepted := 0
	for _, to := range m.To {
		addr, err := mail.ParseAddress(to)
		if err != nil {
			continue
		}
		if err := client.Rcpt(addr.Address); err == nil {
			accepted++
		}
	}
	if accepted == 0 {
		return Result{Detail: where + " refused every recipient"}
	}
	w, err := client.Data()
	if err != nil {
		return Result{Detail: where + " refused the message: " + shortErr(err)}
	}
	if _, err := w.Write(msg); err != nil {
		return Result{Detail: "sending to " + where + " failed: " + shortErr(err)}
	}
	if err := w.Close(); err != nil {
		return Result{Detail: where + " did not accept the message: " + shortErr(err)}
	}
	_ = client.Quit()
	return Result{Sent: true}
}

// shortErr is an error as one line without the server's address, which the caller names.
func shortErr(err error) string {
	return cutRunes(strings.Join(strings.Fields(err.Error()), " "), 200, "")
}

// cutRunes shortens s to at most max bytes at a character boundary, so a cut never
// splits a multi-byte character (an umlaut) into invalid UTF-8, and appends tail
// (counted in max) when it cut.
func cutRunes(s string, max int, tail string) string {
	if len(s) <= max {
		return s
	}
	end := max - len(tail)
	if end < 0 { // no room for the tail
		end, tail = max, ""
	}
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + tail
}

// buildMessage renders the payload as an RFC 5322 message: the sentence as the subject,
// and in the body that sentence, the figures behind it and which event it was.
func buildMessage(m *MailSettings, p Payload) ([]byte, error) {
	id := make([]byte, 12)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	subject := strings.Join(strings.Fields(p.Text), " ")
	subject = cutRunes(subject, maxSubject, "…")

	var body bytes.Buffer
	body.WriteString(p.Text + "\n")
	if len(p.Details) > 0 {
		body.WriteString("\n")
		keys := make([]string, 0, len(p.Details))
		for k := range p.Details {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&body, "%s: %v\n", k, p.Details[k])
		}
	}
	fmt.Fprintf(&body, "\nEvent: %s\nState: %s\nTime: %s\nSent by The Knowledge.\n",
		p.Event, p.State, p.Time.UTC().Format(time.RFC3339))

	var qp bytes.Buffer
	w := quotedprintable.NewWriter(&qp)
	if _, err := w.Write(body.Bytes()); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	header := func(k, v string) { out.WriteString(k + ": " + v + "\r\n") }
	header("From", m.From)
	header("To", strings.Join(m.To, ", "))
	header("Subject", mime.QEncoding.Encode("utf-8", subject))
	header("Date", p.Time.UTC().Format(time.RFC1123Z))
	header("Message-ID", "<"+hex.EncodeToString(id)+"@"+messageDomain(m.From)+">")
	header("MIME-Version", "1.0")
	header("Content-Type", `text/plain; charset="utf-8"`)
	header("Content-Transfer-Encoding", "quoted-printable")
	header("X-TK-Event", p.Event)
	out.WriteString("\r\n")
	out.WriteString(strings.ReplaceAll(strings.ReplaceAll(qp.String(), "\r\n", "\n"), "\n", "\r\n"))
	return out.Bytes(), nil
}

// messageDomain is the domain part of an address, for the Message-ID.
func messageDomain(from string) string {
	if a, err := mail.ParseAddress(from); err == nil {
		if i := strings.LastIndex(a.Address, "@"); i >= 0 {
			return a.Address[i+1:]
		}
	}
	return "localhost"
}
