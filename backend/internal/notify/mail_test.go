package notify

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"log/slog"
	"math/big"
	"mime"
	"net"
	"net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// fakeSMTP is a small SMTP server for the tests: it greets, offers STARTTLS and AUTH PLAIN
// when told to, and keeps the messages it accepted.
type fakeSMTP struct {
	ln        net.Listener
	cert      *tls.Certificate
	startTLS  bool // offer STARTTLS (needs cert)
	implicit  bool // TLS from the first byte (needs cert)
	user, pw  string
	refuseRcp bool

	mu   sync.Mutex
	msgs []string
	from string
	rcpt []string
}

func selfSignedCert(t *testing.T) (*tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func startFakeSMTP(t *testing.T, f *fakeSMTP) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if f.implicit {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{*f.cert}})
	}
	f.ln = ln
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	r := textproto.NewReader(bufio.NewReader(c))
	w := func(line string) { _, _ = io.WriteString(c, line+"\r\n") }
	w("220 fake ESMTP")
	authed := f.user == ""
	for {
		line, err := r.ReadLine()
		if err != nil {
			return
		}
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			ext := []string{"250-fake"}
			if f.startTLS {
				ext = append(ext, "250-STARTTLS")
			}
			if f.user != "" {
				ext = append(ext, "250-AUTH PLAIN")
			}
			ext = append(ext, "250 8BITMIME")
			for _, l := range ext {
				w(l)
			}
		case cmd == "STARTTLS":
			w("220 go ahead")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{*f.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			c = tc
			r = textproto.NewReader(bufio.NewReader(c))
			w = func(line string) { _, _ = io.WriteString(c, line+"\r\n") }
		case strings.HasPrefix(cmd, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN"):]))
			if string(raw) == "\x00"+f.user+"\x00"+f.pw {
				authed = true
				w("235 ok")
			} else {
				w("535 bad credentials")
			}
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			if !authed {
				w("530 login first")
				continue
			}
			f.mu.Lock()
			f.from = line
			f.mu.Unlock()
			w("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			if f.refuseRcp {
				w("550 no such user")
				continue
			}
			f.mu.Lock()
			f.rcpt = append(f.rcpt, line)
			f.mu.Unlock()
			w("250 ok")
		case cmd == "DATA":
			w("354 go")
			body, err := r.ReadDotLines()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, strings.Join(body, "\n"))
			f.mu.Unlock()
			w("250 queued")
		case cmd == "QUIT":
			w("221 bye")
			return
		default:
			w("502 not implemented")
		}
	}
}

func (f *fakeSMTP) messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.msgs...)
}

func mailChannel(host string, port int, security, user, pw string) Channel {
	return Channel{
		Kind: KindEmail, Enabled: true,
		Settings: Settings{
			Events: []string{EventBackup},
			Mail: &MailSettings{
				Host: host, Port: port, Security: security, Username: user,
				From: "TK <tk@example.org>", To: []string{"Alex <alex@example.org>", "ops@example.org"},
			},
		},
		Secrets: Secrets{SMTPPassword: pw},
	}
}

func trusting(pool *x509.CertPool) *Client {
	c := NewClient()
	c.mailTLS = func(host string) *tls.Config {
		return &tls.Config{ServerName: host, RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return c
}

func samplePayload() Payload {
	return Payload{
		Text: "[Firma] Backups: the last backup is older than 36 hours — überfällig", Event: EventBackup, State: StateFiring,
		Instance: "Firma", Time: t0, Details: map[string]any{"detail": "older than 36 hours", "count": 3},
	}
}

func TestMail_DeliversAReadableMessageWithoutEncryption(t *testing.T) {
	f := &fakeSMTP{}
	host, port := startFakeSMTP(t, f)
	res := NewClient().Send(context.Background(), mailChannel(host, port, SecurityNone, "", ""), samplePayload())
	if !res.OK() {
		t.Fatalf("not delivered: %+v", res)
	}
	msgs := f.messages()
	if len(msgs) != 1 {
		t.Fatalf("got %d messages", len(msgs))
	}
	m, err := mail.ReadMessage(strings.NewReader(strings.ReplaceAll(msgs[0], "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	dec := new(mime.WordDecoder)
	subject, _ := dec.DecodeHeader(m.Header.Get("Subject"))
	if !strings.Contains(subject, "überfällig") || !strings.HasPrefix(subject, "[Firma]") {
		t.Errorf("subject = %q", subject)
	}
	if m.Header.Get("From") != "TK <tk@example.org>" || !strings.Contains(m.Header.Get("To"), "ops@example.org") {
		t.Errorf("addresses: from %q to %q", m.Header.Get("From"), m.Header.Get("To"))
	}
	if m.Header.Get("X-TK-Event") != EventBackup || !strings.HasSuffix(m.Header.Get("Message-ID"), "@example.org>") {
		t.Errorf("headers: %v", m.Header)
	}
	raw, _ := io.ReadAll(m.Body)
	body := string(raw)
	if !strings.Contains(body, "count: 3") || !strings.Contains(body, "Event: backup") {
		t.Errorf("body: %q", body)
	}
	if len(f.rcpt) != 2 {
		t.Errorf("recipients = %v", f.rcpt)
	}
}

func TestMail_StartTLSAndLogin(t *testing.T) {
	cert, pool := selfSignedCert(t)
	f := &fakeSMTP{cert: cert, startTLS: true, user: "tk", pw: "pw-1"}
	host, port := startFakeSMTP(t, f)
	res := trusting(pool).Send(context.Background(), mailChannel(host, port, SecurityStartTLS, "tk", "pw-1"), samplePayload())
	if !res.OK() || len(f.messages()) != 1 {
		t.Fatalf("STARTTLS with login: %+v, %d messages", res, len(f.messages()))
	}
}

func TestMail_ImplicitTLS(t *testing.T) {
	cert, pool := selfSignedCert(t)
	f := &fakeSMTP{cert: cert, implicit: true}
	host, port := startFakeSMTP(t, f)
	res := trusting(pool).Send(context.Background(), mailChannel(host, port, SecurityTLS, "", ""), samplePayload())
	if !res.OK() || len(f.messages()) != 1 {
		t.Fatalf("implicit TLS: %+v", res)
	}
}

func TestMail_AnUntrustedCertificateIsRefused(t *testing.T) {
	cert, _ := selfSignedCert(t)
	f := &fakeSMTP{cert: cert, startTLS: true}
	host, port := startFakeSMTP(t, f)
	// The default client trusts the system roots only, not the test's certificate.
	res := NewClient().Send(context.Background(), mailChannel(host, port, SecurityStartTLS, "", ""), samplePayload())
	if res.OK() || !strings.Contains(res.Detail, "STARTTLS") || len(f.messages()) != 0 {
		t.Fatalf("an unknown certificate must stop the delivery: %+v", res)
	}
}

func TestMail_StartTLSRequiredWhenTheServerDoesNotOfferIt(t *testing.T) {
	f := &fakeSMTP{}
	host, port := startFakeSMTP(t, f)
	res := NewClient().Send(context.Background(), mailChannel(host, port, SecurityStartTLS, "", ""), samplePayload())
	if res.OK() || !strings.Contains(res.Detail, "does not offer STARTTLS") || len(f.messages()) != 0 {
		t.Fatalf("no silent fall back to plain text: %+v", res)
	}
}

func TestMail_RefusedLoginAndRecipients(t *testing.T) {
	cert, pool := selfSignedCert(t)
	f := &fakeSMTP{cert: cert, startTLS: true, user: "tk", pw: "right"}
	host, port := startFakeSMTP(t, f)
	res := trusting(pool).Send(context.Background(), mailChannel(host, port, SecurityStartTLS, "tk", "wrong"), samplePayload())
	if res.OK() || !strings.Contains(res.Detail, "refused the login") {
		t.Errorf("wrong password: %+v", res)
	}
	if strings.Contains(res.Detail, "wrong") {
		t.Errorf("the password must not appear in the detail: %q", res.Detail)
	}

	f2 := &fakeSMTP{refuseRcp: true}
	host, port = startFakeSMTP(t, f2)
	res = NewClient().Send(context.Background(), mailChannel(host, port, SecurityNone, "", ""), samplePayload())
	if res.OK() || !strings.Contains(res.Detail, "refused every recipient") {
		t.Errorf("no recipient accepted: %+v", res)
	}
}

func TestMail_UnreachableServer(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	res := NewClient().Send(context.Background(), mailChannel("127.0.0.1", port, SecurityNone, "", ""), samplePayload())
	if res.OK() || !strings.Contains(res.Detail, "cannot reach 127.0.0.1:"+strconv.Itoa(port)) {
		t.Errorf("%+v", res)
	}
}

func TestMail_ASubjectNeverCarriesALineBreak(t *testing.T) {
	m := &MailSettings{From: "tk@example.org", To: []string{"alex@example.org"}}
	p := samplePayload()
	p.Text = "[Firma] first line\r\nBcc: attacker@example.org\nrest"
	raw, err := buildMessage(m, p)
	if err != nil {
		t.Fatal(err)
	}
	head := strings.SplitN(string(raw), "\r\n\r\n", 2)[0]
	if strings.Contains(strings.ToLower(head), "\r\nbcc:") {
		t.Errorf("a header was injected through the text:\n%s", head)
	}
}

func TestNormalizeMail(t *testing.T) {
	good := func() Channel {
		return Channel{Kind: KindEmail, Settings: Settings{Events: []string{EventBackup}, Mail: &MailSettings{
			Host: " smtp.example.org ", From: "tk@example.org", To: []string{"a@example.org", "A@example.org", "Alex <b@example.org>"},
		}}}
	}
	ch := good()
	if err := ch.Normalize(); err != nil {
		t.Fatal(err)
	}
	m := ch.Settings.Mail
	if m.Host != "smtp.example.org" || m.Port != 587 || m.Security != SecurityStartTLS {
		t.Errorf("defaults: %+v", m)
	}
	if len(m.To) != 2 {
		t.Errorf("a duplicate address (any case) is listed once: %v", m.To)
	}
	if ch.Settings.ApprovalsAfterHours != DefaultApprovalsAfterHours {
		t.Errorf("thresholds get their defaults: %+v", ch.Settings)
	}
	tls := good()
	tls.Settings.Mail.Security = SecurityTLS
	if err := tls.Normalize(); err != nil || tls.Settings.Mail.Port != 465 {
		t.Errorf("TLS defaults to 465: %v %+v", err, tls.Settings.Mail)
	}

	cases := map[string]func(*Channel) error{
		"no host":          func(c *Channel) error { c.Settings.Mail.Host = ""; return ErrMailHostRequired },
		"host with a path": func(c *Channel) error { c.Settings.Mail.Host = "a/b"; return ErrMailHostRequired },
		"bad port":         func(c *Channel) error { c.Settings.Mail.Port = 70000; return ErrMailPortInvalid },
		"bad security":     func(c *Channel) error { c.Settings.Mail.Security = "ssl"; return ErrMailSecurity },
		"bad sender":       func(c *Channel) error { c.Settings.Mail.From = "nobody"; return ErrMailFromInvalid },
		"no recipient":     func(c *Channel) error { c.Settings.Mail.To = nil; return ErrMailToInvalid },
		"bad recipient":    func(c *Channel) error { c.Settings.Mail.To = []string{"x"}; return ErrMailToInvalid },
		"too many": func(c *Channel) error {
			c.Settings.Mail.To = nil
			for i := 0; i < 11; i++ {
				c.Settings.Mail.To = append(c.Settings.Mail.To, "u"+strconv.Itoa(i)+"@example.org")
			}
			return ErrMailToInvalid
		},
		"password without encryption": func(c *Channel) error {
			c.Settings.Mail.Security = SecurityNone
			c.Secrets.SMTPPassword = "x"
			return ErrMailInsecureAuth
		},
		"unknown event": func(c *Channel) error { c.Settings.Events = []string{"nope"}; return ErrEventUnknown },
	}
	for name, mutate := range cases {
		c := good()
		want := mutate(&c)
		if err := c.Normalize(); err == nil || !strings.Contains(err.Error(), want.Error()) {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
	var nomail Channel
	nomail.Kind = KindEmail
	if err := nomail.Normalize(); err == nil {
		t.Error("an e-mail channel without server settings is refused")
	}
}

func TestEngine_TwoChannelsKeepTheirOwnState(t *testing.T) {
	rcv, srv := newReceiver(t, 200)
	f := &fakeSMTP{}
	host, port := startFakeSMTP(t, f)
	hook := Channel{Kind: KindWebhook, Enabled: true, Settings: Settings{Events: []string{EventBackup}, ApprovalsAfterHours: 24, ExpiringWithinDays: 7},
		Secrets: Secrets{URL: srv.URL}}
	em := mailChannel(host, port, SecurityNone, "", "")
	em.Settings.ApprovalsAfterHours, em.Settings.ExpiringWithinDays = 24, 7
	st := newMemStore(hook, em)
	w := &world{checks: []Check{{Name: "backup", Detail: "older than 36 hours"}}}
	e := NewEngine(st, w.sources(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := t0
	e.now = func() time.Time { return now }
	ctx := context.Background()

	_ = e.Tick(ctx)
	now = t0.Add(debounce)
	_ = e.Tick(ctx)
	if rcv.count() != 1 || len(f.messages()) != 1 {
		t.Fatalf("each channel is told once: webhook %d, mail %d", rcv.count(), len(f.messages()))
	}
	if _, ok := st.states[EventBackup]; !ok {
		t.Error("the webhook keeps the bare key")
	}
	if _, ok := st.states["email:"+EventBackup]; !ok {
		t.Errorf("the mail channel's key has its kind in front: %v", st.states)
	}
	got := map[string]bool{}
	for _, l := range st.log {
		got[l.Channel] = true
	}
	if !got[KindWebhook] || !got[KindEmail] {
		t.Errorf("the log names the channel: %+v", st.log)
	}

	// A refusing mail server does not hold back the webhook, and is tried again later.
	f.mu.Lock()
	f.refuseRcp = true
	f.mu.Unlock()
	w.checks = []Check{{Name: "backup", OK: true}}
	now = t0.Add(time.Hour)
	_ = e.Tick(ctx)
	if rcv.count() != 2 {
		t.Errorf("the webhook gets 'resolved' although the mail failed: %d", rcv.count())
	}
	if len(f.messages()) != 1 {
		t.Errorf("nothing more reached the refusing server: %d", len(f.messages()))
	}
	if st.states["email:"+EventBackup].LastErrorAt == nil || !st.states["email:"+EventBackup].ToldFiring {
		t.Errorf("the failed 'resolved' mail stays due: %+v", st.states["email:"+EventBackup])
	}
}

func TestEngine_SendTestToTheMailChannelIsLoggedAsMail(t *testing.T) {
	f := &fakeSMTP{}
	host, port := startFakeSMTP(t, f)
	em := mailChannel(host, port, SecurityNone, "", "")
	st := newMemStore(em)
	e := NewEngine(st, (&world{}).sources(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	res := e.SendTest(context.Background(), em)
	if !res.OK() || len(f.messages()) != 1 || !strings.Contains(f.messages()[0], "the e-mail channel works") {
		t.Fatalf("%+v %v", res, f.messages())
	}
	if len(st.log) != 1 || st.log[0].Channel != KindEmail || st.log[0].Event != "test" {
		t.Errorf("log: %+v", st.log)
	}
}

// A cut never splits a character: the result stays valid UTF-8 and within the limit.
func TestCutRunes_keepsUTF8Valid(t *testing.T) {
	s := strings.Repeat("ä", 100) // 200 bytes
	for _, max := range []int{1, 2, 3, 149, 150, 151} {
		got := cutRunes(s, max, "…")
		if !utf8.ValidString(got) || len(got) > max {
			t.Errorf("max %d: %q (%d bytes) valid=%v", max, got, len(got), utf8.ValidString(got))
		}
	}
	if got := cutRunes("kurz", 150, "…"); got != "kurz" {
		t.Errorf("short text changed: %q", got)
	}
}
