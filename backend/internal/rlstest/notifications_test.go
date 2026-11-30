package rlstest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/notify"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

func resetNotifications(t *testing.T) {
	t.Helper()
	for _, q := range []string{
		`delete from auth_admin.notification_channel`,
		`delete from auth_admin.notification_state`,
		`delete from auth_admin.notification_log`,
	} {
		if _, err := testDB.Pool().Exec(ctx(), q); err != nil {
			t.Fatalf("reset: %v", err)
		}
	}
}

// TestNotifications_WebhookStoredSealedAndInvisibleToUsers: the webhook round-trips, the URL
// (a Slack-style key) and the signing secret are not readable in the table, and no signed-in
// role can read or change any of the three tables.
func TestNotifications_WebhookStoredSealedAndInvisibleToUsers(t *testing.T) {
	requireDB(t)
	resetNotifications(t)
	box, err := backup.NewSecretBox(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	ch := notify.Channel{Kind: notify.KindWebhook, Enabled: true,
		Settings: notify.Settings{Events: []string{notify.EventBackup, notify.EventExpiring}, ExpiringWithinDays: 14},
		Secrets:  notify.Secrets{URL: "https://hooks.example.com/services/T0/B0/XXXXSECRETKEYXXXX", SigningSecret: "signing-secret-value"}}
	if err := notify.SaveChannel(ctx(), testDB.Pool(), box, ch); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := notify.LoadChannel(ctx(), testDB.Pool(), box, notify.KindWebhook)
	if err != nil || got == nil {
		t.Fatalf("load: %v %v", got, err)
	}
	if got.Secrets != ch.Secrets || !got.Enabled || got.Settings.ExpiringWithinDays != 14 ||
		strings.Join(got.Settings.Events, ",") != "backup,expiring" || got.Settings.ApprovalsAfterHours != notify.DefaultApprovalsAfterHours {
		t.Errorf("round trip = %+v", got)
	}

	var raw string
	if err := testDB.Pool().QueryRow(ctx(),
		`select encode(secrets, 'escape') || settings::text from auth_admin.notification_channel`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"XXXXSECRETKEYXXXX", "signing-secret-value", "hooks.example.com"} {
		if strings.Contains(raw, leak) {
			t.Errorf("%q is readable in the table", leak)
		}
	}
	pub, err := notify.LoadPublic(ctx(), testDB.Pool(), box, notify.KindWebhook)
	if err != nil || pub == nil || pub.Target != "https://hooks.example.com" {
		t.Errorf("public view = %+v %v", pub, err)
	}
	if pub, err := notify.LoadPublic(ctx(), testDB.Pool(), nil, notify.KindWebhook); err != nil || pub == nil || pub.Target != "" {
		t.Errorf("without the key the target stays hidden: %+v %v", pub, err)
	}
	// A second save replaces the row; there is one webhook.
	ch.Secrets.URL = "https://hooks.example.org/other"
	if err := notify.SaveChannel(ctx(), testDB.Pool(), box, ch); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := testDB.Pool().QueryRow(ctx(), `select count(*) from auth_admin.notification_channel`).Scan(&n); err != nil || n != 1 {
		t.Errorf("rows = %d %v", n, err)
	}

	for _, role := range []string{"admin", "supervisor", "user1"} {
		uid := newUser(t, role)
		for _, table := range []string{"notification_channel", "notification_state", "notification_log"} {
			err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
				var c int
				return tx.QueryRow(ctx(), `select count(*) from auth_admin.`+table).Scan(&c)
			})
			if err == nil {
				t.Errorf("%s can read %s directly", role, table)
			}
			err = testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
				_, e := tx.Exec(ctx(), `delete from auth_admin.`+table)
				return e
			})
			if err == nil {
				t.Errorf("%s can delete from %s", role, table)
			}
		}
	}

	if err := notify.DeleteChannel(ctx(), testDB.Pool(), notify.KindWebhook); err != nil {
		t.Fatal(err)
	}
	if got, err := notify.LoadChannel(ctx(), testDB.Pool(), box, notify.KindWebhook); err != nil || got != nil {
		t.Errorf("after delete: %+v %v", got, err)
	}
}

// TestNotifications_StateAndLog: what the channel was told survives; deleting the webhook
// forgets it; the log keeps the newest 200 and lists newest first.
func TestNotifications_StateAndLog(t *testing.T) {
	requireDB(t)
	resetNotifications(t)
	now := time.Now().UTC().Truncate(time.Second)
	st := notify.State{Key: notify.EventBackup, FiringSince: &now, ToldFiring: true, LastSentAt: &now}
	if err := notify.SaveState(ctx(), testDB.Pool(), st); err != nil {
		t.Fatal(err)
	}
	st.ToldFiring = false
	st.Key = notify.EventOffsite
	st.LastErrorAt = &now
	if err := notify.SaveState(ctx(), testDB.Pool(), st); err != nil {
		t.Fatal(err)
	}
	states, err := notify.LoadStates(ctx(), testDB.Pool())
	if err != nil || len(states) != 2 || !states[notify.EventBackup].ToldFiring || states[notify.EventOffsite].LastErrorAt == nil {
		t.Fatalf("states = %+v %v", states, err)
	}
	if err := notify.DeleteState(ctx(), testDB.Pool(), notify.EventOffsite); err != nil {
		t.Fatal(err)
	}
	if states, _ = notify.LoadStates(ctx(), testDB.Pool()); len(states) != 1 {
		t.Errorf("one state should be left: %+v", states)
	}

	for i := 0; i < 205; i++ {
		e := notify.LogEntry{Event: notify.EventBackup, State: notify.StateFiring, OK: i%2 == 0, HTTPStatus: 200, Detail: fmt.Sprintf("n%d", i)}
		if err := notify.AppendLog(ctx(), testDB.Pool(), e); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := testDB.Pool().QueryRow(ctx(), `select count(*) from auth_admin.notification_log`).Scan(&n); err != nil || n != 200 {
		t.Errorf("the log keeps 200 rows, has %d (%v)", n, err)
	}
	entries, err := notify.ListLog(ctx(), testDB.Pool(), 3)
	if err != nil || len(entries) != 3 || entries[0].Detail != "n204" || entries[2].Detail != "n202" {
		t.Errorf("newest first: %+v %v", entries, err)
	}

	box, _ := backup.NewSecretBox(testSecretsKey)
	if err := notify.SaveChannel(ctx(), testDB.Pool(), box, notify.Channel{Kind: notify.KindWebhook, Enabled: true,
		Settings: notify.Settings{Events: []string{notify.EventBackup}}, Secrets: notify.Secrets{URL: "https://x.example/h"}}); err != nil {
		t.Fatal(err)
	}
	if err := notify.DeleteChannel(ctx(), testDB.Pool(), notify.KindWebhook); err != nil {
		t.Fatal(err)
	}
	if states, _ = notify.LoadStates(ctx(), testDB.Pool()); len(states) != 0 {
		t.Errorf("removing the webhook forgets what it was told: %+v", states)
	}
}

type counts struct{ waiting, expiring, security int }

func notificationCounts(t *testing.T, waitingHours, expiringDays int) counts {
	t.Helper()
	var c counts
	if err := testDB.Pool().QueryRow(ctx(),
		`select waiting, expiring, security from knowledge.notification_counts($1, $2, 24, 3)`, waitingHours, expiringDays,
	).Scan(&c.waiting, &c.expiring, &c.security); err != nil {
		t.Fatalf("notification_counts: %v", err)
	}
	return c
}

// TestNotifications_Counts: the one function the engine uses to count documents and
// patterns. Each case differs from the baseline by exactly the documents built for it.
func TestNotifications_Counts(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	pub := reservedDeptID(t, "public")
	base := notificationCounts(t, 24, 7)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := adminDB.Pool().Exec(ctx(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// waiting: a draft for more than 24 hours -> counts; a fresh draft -> does not;
	// a rejected draft -> does not.
	oldDraft := newDocument(t, "old draft", owner, false, pub)
	exec(`update public.documents set created_at = now() - interval '2 days' where id = $1::uuid`, oldDraft)
	newDocument(t, "fresh draft", owner, false, pub)
	rejected := newDocument(t, "rejected draft", owner, false, pub)
	exec(`update public.documents set created_at = now() - interval '3 days', rejected_at = now(), rejected_by_name = 'x', rejected_reason = 'x' where id = $1::uuid`, rejected)

	// expiring: approved, valid, ends in 3 days -> counts; ends in 30 days -> does not;
	// marked invalid -> does not; a draft -> does not; already over -> does not.
	soon := newDocument(t, "soon", owner, true, pub)
	exec(`update public.documents set valid_until = now() + interval '3 days' where id = $1::uuid`, soon)
	later := newDocument(t, "later", owner, true, pub)
	exec(`update public.documents set valid_until = now() + interval '30 days' where id = $1::uuid`, later)
	invalid := newDocument(t, "invalid", owner, true, pub)
	exec(`update public.documents set valid_until = now() + interval '3 days', valid = false where id = $1::uuid`, invalid)
	draftSoon := newDocument(t, "draft soon", owner, false, pub)
	exec(`update public.documents set valid_until = now() + interval '3 days' where id = $1::uuid`, draftSoon)
	over := newDocument(t, "over", owner, true, pub)
	exec(`update public.documents set valid_from = now() - interval '9 days', valid_until = now() - interval '1 day' where id = $1::uuid`, over)

	// security: three events in the last hour -> a pattern; two -> not; three days ago -> not.
	patterned, quiet, old := newUser(t, "user1"), newUser(t, "user1"), newUser(t, "user1")
	for i := 0; i < 3; i++ {
		exec(`insert into audit.security_event (supabase_user_id, tool_name, hidden_count)
		      values ($1::uuid, 'search_knowledge', 1)`, patterned)
		exec(`insert into audit.security_event (supabase_user_id, tool_name, hidden_count, occurred_at)
		      values ($1::uuid, 'search_knowledge', 1, now() - interval '3 days')`, old)
	}
	for i := 0; i < 2; i++ {
		exec(`insert into audit.security_event (supabase_user_id, tool_name, hidden_count)
		      values ($1::uuid, 'search_knowledge', 1)`, quiet)
	}

	got := notificationCounts(t, 24, 7)
	if d := got.waiting - base.waiting; d != 1 {
		t.Errorf("waiting grew by %d, want 1 (the old draft only)", d)
	}
	if d := got.expiring - base.expiring; d != 1 {
		t.Errorf("expiring grew by %d, want 1 (the approved, valid one ending in 3 days)", d)
	}
	if d := got.security - base.security; d != 1 {
		t.Errorf("security grew by %d, want 1 (three recent events)", d)
	}
	// The thresholds move the counts the way the settings promise.
	if wide := notificationCounts(t, 1, 60); wide.waiting-base.waiting != 1 || wide.expiring-base.expiring != 2 {
		// 1 hour: the fresh draft is still younger than an hour, the old one counts; the
		// rejected one never does. 60 days: "later" counts as well.
		t.Errorf("with 1 h / 60 days: waiting +%d (want 1), expiring +%d (want 2)", wide.waiting-base.waiting, wide.expiring-base.expiring)
	}

	// The function is the only way in: a signed-in role cannot call it.
	err := testDB.WithUser(ctx(), claims(owner), func(tx pgx.Tx) error {
		var w, e, s int
		return tx.QueryRow(ctx(), `select waiting, expiring, security from knowledge.notification_counts(24, 7, 24, 3)`).Scan(&w, &e, &s)
	})
	if err == nil {
		t.Error("a signed-in user can call knowledge.notification_counts")
	}
}

// TestNotifications_AdminAPI: only an admin reaches the settings, bad input comes back as
// coded errors, the URL and the signing secret never come back out, the test message
// arrives signed, and the audit trail records the change without the secret.
func TestNotifications_AdminAPI(t *testing.T) {
	requireDB(t)
	resetNotifications(t)
	const secret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(secret, "test", time.Hour)
	authr := auth.NewAuthenticator(testDB, signer)

	var mu sync.Mutex
	var received []map[string]any
	var sigHeaders []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var p map[string]any
		_ = json.Unmarshal(b, &p)
		mu.Lock()
		received = append(received, p)
		sigHeaders = append(sigHeaders, r.Header.Get("X-TK-Signature"))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer receiver.Close()
	hookURL := receiver.URL + "/services/T0/B0/PATHSECRET"

	cfg := config.Load()
	cfg.JWTSecret = secret
	cfg.JWTIssuer = "test"
	cfg.BackupDir = t.TempDir()
	cfg.SecretsKey = testSecretsKey
	stub := stubEmbeddingServer(t)
	ingestSvc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	searchSvc := search.New(testDB, stub, slog.Default(), 4, 50)
	handler := httpapi.New(cfg, slog.Default(), testDB, authr, ingestSvc, searchSvc, nil, nil, nil, qualityRecorder(t)).Handler

	call := func(userID, method, path, body string) *httptest.ResponseRecorder {
		tok, _, err := signer.MintWithClaims(userID, nil)
		if err != nil {
			t.Fatalf("mint session: %v", err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: tok})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	code := func(rec *httptest.ResponseRecorder) string {
		var e struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return e.Code
	}
	admin := newUser(t, "admin")
	const base = "/api/v1/admin/notifications"

	for _, role := range []string{"supervisor", "user1"} {
		uid := newUser(t, role)
		for _, c := range []struct{ method, path, body string }{
			{"GET", base, ""}, {"PUT", base, `{"url":"https://x.example/h"}`}, {"DELETE", base, ""},
			{"POST", base + "/test", ""}, {"GET", base + "/log", ""},
		} {
			if rec := call(uid, c.method, c.path, c.body); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s %s: %d, want 403", role, c.method, c.path, rec.Code)
			}
		}
	}

	rec := call(admin, "GET", base, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"key_available":true`) || !strings.Contains(rec.Body.String(), `"webhook":null`) {
		t.Fatalf("empty state: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(admin, "POST", base+"/test", ""); rec.Code != http.StatusConflict || code(rec) != "notify_no_channel" {
		t.Errorf("a test without a webhook: %d %s", rec.Code, rec.Body.String())
	}

	for name, c := range map[string]struct{ body, want string }{
		"no url":        {`{"enabled":true,"settings":{"events":["backup"]}}`, "notify_url_required"},
		"not http":      {`{"url":"ftp://x/y","enabled":true,"settings":{"events":["backup"]}}`, "notify_url_invalid"},
		"unknown event": {`{"url":"https://x.example/h","enabled":true,"settings":{"events":["nope"]}}`, "notify_event_unknown"},
		"threshold":     {`{"url":"https://x.example/h","enabled":true,"settings":{"events":["backup"],"expiring_within_days":9999}}`, "notify_threshold_invalid"},
	} {
		if rec := call(admin, "PUT", base, c.body); rec.Code != http.StatusBadRequest || code(rec) != c.want {
			t.Errorf("%s: %d %s, want 400 %s", name, rec.Code, rec.Body.String(), c.want)
		}
	}

	put := func(body string) *httptest.ResponseRecorder { return call(admin, "PUT", base, body) }
	body, _ := json.Marshal(map[string]any{
		"url": hookURL, "signing_secret": "signing-secret-value", "enabled": true,
		"settings": map[string]any{"events": []string{"backup", "approvals"}, "approvals_after_hours": 12},
	})
	rec = put(string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	target := receiver.URL
	for name, out := range map[string]string{"PUT": rec.Body.String(), "GET": call(admin, "GET", base, "").Body.String()} {
		if !strings.Contains(out, `"target":"`+target+`"`) || !strings.Contains(out, `"has_signing_secret":true`) {
			t.Errorf("%s answer lacks the target or the secret flag: %s", name, out)
		}
		for _, leak := range []string{"PATHSECRET", "signing-secret-value", "/services"} {
			if strings.Contains(out, leak) {
				t.Errorf("%s answer leaks %q: %s", name, leak, out)
			}
		}
	}

	// An edit that leaves the secret fields empty keeps both; remove_signing_secret drops only the secret.
	keep, _ := json.Marshal(map[string]any{"enabled": true, "settings": map[string]any{"events": []string{"offsite"}}})
	if rec := put(string(keep)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"target":"`+target+`"`) ||
		!strings.Contains(rec.Body.String(), `"has_signing_secret":true`) {
		t.Errorf("an edit without the secrets keeps them: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(admin, "POST", base+"/test", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test message: %d %s", rec.Code, rec.Body.String())
	}
	mu.Lock()
	if len(received) != 1 || received[0]["state"] != "test" || !strings.HasPrefix(sigHeaders[0], "t=") {
		t.Errorf("the receiver got %+v with signature %v", received, sigHeaders)
	}
	mu.Unlock()
	drop, _ := json.Marshal(map[string]any{"enabled": true, "remove_signing_secret": true, "settings": map[string]any{"events": []string{"offsite"}}})
	if rec := put(string(drop)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"has_signing_secret":false`) {
		t.Errorf("remove_signing_secret: %d %s", rec.Code, rec.Body.String())
	}

	if rec := call(admin, "GET", base+"/log", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"event":"test"`) ||
		strings.Contains(rec.Body.String(), "PATHSECRET") {
		t.Errorf("log: %d %s", rec.Code, rec.Body.String())
	}

	var details string
	if err := adminDB.Pool().QueryRow(ctx(),
		`select string_agg(coalesce(detail::text, ''), ' ') from audit.event where target_type = 'notification_channel'`).Scan(&details); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if !strings.Contains(details, receiver.URL) && !strings.Contains(details, "127.0.0.1") {
		t.Errorf("the audit trail should name the target host: %q", details)
	}
	for _, leak := range []string{"PATHSECRET", "signing-secret-value"} {
		if strings.Contains(details, leak) {
			t.Errorf("the audit trail leaks %q", leak)
		}
	}

	if rec := call(admin, "DELETE", base, ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete: %d", rec.Code)
	}
	if rec := call(admin, "GET", base, ""); !strings.Contains(rec.Body.String(), `"webhook":null`) {
		t.Errorf("after delete: %s", rec.Body.String())
	}
}

// fakeMailServer accepts one connection at a time, speaks just enough SMTP without
// encryption and keeps what it was sent.
type fakeMailServer struct {
	ln   net.Listener
	mu   sync.Mutex
	data []string
}

func startFakeMailServer(t *testing.T) *fakeMailServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeMailServer{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				r := textproto.NewReader(bufio.NewReader(c))
				send := func(l string) { _, _ = io.WriteString(c, l+"\r\n") }
				send("220 fake")
				for {
					line, err := r.ReadLine()
					if err != nil {
						return
					}
					switch cmd := strings.ToUpper(line); {
					case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
						send("250 fake")
					case cmd == "DATA":
						send("354 go")
						body, err := r.ReadDotLines()
						if err != nil {
							return
						}
						f.mu.Lock()
						f.data = append(f.data, strings.Join(body, "\n"))
						f.mu.Unlock()
						send("250 queued")
					case cmd == "QUIT":
						send("221 bye")
						return
					default:
						send("250 ok")
					}
				}
			}()
		}
	}()
	return f
}

func (f *fakeMailServer) messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.data...)
}

// TestNotifications_EmailChannelIsSeparateFromTheWebhook: both channels live in the same
// table, the password is sealed, a state of the mail channel is kept under its own key and
// deleting one channel leaves the other and its state alone.
func TestNotifications_EmailChannelIsSeparateFromTheWebhook(t *testing.T) {
	requireDB(t)
	resetNotifications(t)
	box, err := backup.NewSecretBox(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	hook := notify.Channel{Kind: notify.KindWebhook, Enabled: true, Settings: notify.Settings{Events: []string{notify.EventBackup}},
		Secrets: notify.Secrets{URL: "https://hooks.example.com/x"}}
	mail := notify.Channel{Kind: notify.KindEmail, Enabled: true,
		Settings: notify.Settings{Events: []string{notify.EventBackup}, Mail: &notify.MailSettings{
			Host: "smtp.example.org", Security: notify.SecurityStartTLS, Username: "tk", From: "tk@example.org", To: []string{"alex@example.org"}}},
		Secrets: notify.Secrets{SMTPPassword: "smtp-password-value"}}
	for _, c := range []notify.Channel{hook, mail} {
		if err := notify.SaveChannel(ctx(), testDB.Pool(), box, c); err != nil {
			t.Fatalf("save %s: %v", c.Kind, err)
		}
	}
	var raw string
	if err := testDB.Pool().QueryRow(ctx(),
		`select string_agg(encode(secrets, 'escape'), ' ') from auth_admin.notification_channel`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "smtp-password-value") {
		t.Error("the SMTP password is readable in the table")
	}

	got, err := notify.LoadChannels(ctx(), testDB.Pool(), box)
	if err != nil || len(got) != 2 || got[0].Kind != notify.KindWebhook || got[1].Kind != notify.KindEmail ||
		got[1].Secrets.SMTPPassword != "smtp-password-value" || got[1].Settings.Mail.Port != 587 {
		t.Fatalf("channels = %+v %v", got, err)
	}
	pub, err := notify.LoadPublic(ctx(), testDB.Pool(), box, notify.KindEmail)
	if err != nil || pub == nil || pub.Target != "smtp.example.org" || !pub.HasSecret {
		t.Errorf("the public view of the mail channel: %+v %v", pub, err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	for _, key := range []string{notify.StateKey(notify.KindWebhook, notify.EventBackup), notify.StateKey(notify.KindEmail, notify.EventBackup)} {
		if err := notify.SaveState(ctx(), testDB.Pool(), notify.State{Key: key, ToldFiring: true, LastSentAt: &now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := notify.AppendLog(ctx(), testDB.Pool(), notify.LogEntry{Channel: notify.KindEmail, Event: "test", State: notify.StateTest, OK: true}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := notify.ListLog(ctx(), testDB.Pool(), 5); len(entries) != 1 || entries[0].Channel != notify.KindEmail {
		t.Errorf("the log keeps the channel: %+v", entries)
	}

	if err := notify.DeleteChannel(ctx(), testDB.Pool(), notify.KindEmail); err != nil {
		t.Fatal(err)
	}
	if c, _ := notify.LoadChannel(ctx(), testDB.Pool(), box, notify.KindWebhook); c == nil {
		t.Error("deleting the mail channel removed the webhook")
	}
	states, _ := notify.LoadStates(ctx(), testDB.Pool())
	if _, ok := states[notify.EventBackup]; !ok || len(states) != 1 {
		t.Errorf("only the mail channel's state goes with it: %+v", states)
	}
	if err := notify.DeleteChannel(ctx(), testDB.Pool(), notify.KindWebhook); err != nil {
		t.Fatal(err)
	}
	if states, _ = notify.LoadStates(ctx(), testDB.Pool()); len(states) != 0 {
		t.Errorf("deleting the webhook forgets its state: %+v", states)
	}
}

// TestNotifications_EmailAdminAPI: the e-mail channel is stored through the API, the
// password never comes back, bad input is a coded 400, the test message reaches the server
// and the audit trail names the host and the number of recipients, nothing more.
func TestNotifications_EmailAdminAPI(t *testing.T) {
	requireDB(t)
	resetNotifications(t)
	const secret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(secret, "test", time.Hour)
	authr := auth.NewAuthenticator(testDB, signer)
	cfg := config.Load()
	cfg.JWTSecret = secret
	cfg.JWTIssuer = "test"
	cfg.BackupDir = t.TempDir()
	cfg.SecretsKey = testSecretsKey
	stub := stubEmbeddingServer(t)
	ingestSvc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	searchSvc := search.New(testDB, stub, slog.Default(), 4, 50)
	handler := httpapi.New(cfg, slog.Default(), testDB, authr, ingestSvc, searchSvc, nil, nil, nil, qualityRecorder(t)).Handler
	call := func(userID, method, path, body string) *httptest.ResponseRecorder {
		tok, _, err := signer.MintWithClaims(userID, nil)
		if err != nil {
			t.Fatalf("mint session: %v", err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: tok})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	code := func(rec *httptest.ResponseRecorder) string {
		var e struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return e.Code
	}
	admin := newUser(t, "admin")
	const base = "/api/v1/admin/notifications/email"

	for _, role := range []string{"supervisor", "user1"} {
		uid := newUser(t, role)
		for _, c := range []struct{ method, path string }{{"PUT", base}, {"DELETE", base}, {"POST", base + "/test"}} {
			if rec := call(uid, c.method, c.path, `{}`); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s %s: %d, want 403", role, c.method, c.path, rec.Code)
			}
		}
	}
	if rec := call(admin, "POST", base+"/test", ""); rec.Code != http.StatusConflict || code(rec) != "notify_no_mail" {
		t.Errorf("a test without a channel: %d %s", rec.Code, rec.Body.String())
	}

	server := startFakeMailServer(t)
	port := server.ln.Addr().(*net.TCPAddr).Port
	good := map[string]any{
		"host": "127.0.0.1", "port": port, "security": "none", "from": "TK <tk@example.org>",
		"to": []string{"alex@example.org", "ops@example.org"}, "enabled": true,
		"settings": map[string]any{"events": []string{"backup", "approvals"}, "approvals_after_hours": 12},
	}
	with := func(k string, v any) string {
		m := map[string]any{}
		for key, val := range good {
			m[key] = val
		}
		m[k] = v
		b, _ := json.Marshal(m)
		return string(b)
	}
	for name, c := range map[string]struct{ body, want string }{
		"no host":    {with("host", ""), "notify_mail_host_required"},
		"bad port":   {with("port", 70000), "notify_mail_port_invalid"},
		"security":   {with("security", "ssl"), "notify_mail_security_invalid"},
		"sender":     {with("from", "nobody"), "notify_mail_from_invalid"},
		"recipients": {with("to", []string{}), "notify_mail_to_invalid"},
		"password":   {with("password", "x"), "notify_mail_insecure_auth"},
		"event":      {with("settings", map[string]any{"events": []string{"nope"}}), "notify_event_unknown"},
	} {
		if rec := call(admin, "PUT", base, c.body); rec.Code != http.StatusBadRequest || code(rec) != c.want {
			t.Errorf("%s: %d %s, want 400 %s", name, rec.Code, rec.Body.String(), c.want)
		}
	}

	rec := call(admin, "PUT", base, with("enabled", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"host":"127.0.0.1"`) ||
		!strings.Contains(rec.Body.String(), `"has_password":false`) {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(admin, "GET", "/api/v1/admin/notifications", ""); !strings.Contains(rec.Body.String(), `"email":{`) ||
		!strings.Contains(rec.Body.String(), `"webhook":null`) || !strings.Contains(rec.Body.String(), `alex@example.org`) {
		t.Errorf("GET shows both channels: %s", rec.Body.String())
	}
	if rec := call(admin, "POST", base+"/test", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test message: %d %s", rec.Code, rec.Body.String())
	}
	msgs := server.messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "the e-mail channel works") {
		t.Errorf("the server received %v", msgs)
	}
	if rec := call(admin, "GET", "/api/v1/admin/notifications/log", ""); !strings.Contains(rec.Body.String(), `"channel":"email"`) {
		t.Errorf("the log names the channel: %s", rec.Body.String())
	}

	var details string
	if err := adminDB.Pool().QueryRow(ctx(),
		`select string_agg(coalesce(detail::text, ''), ' ') from audit.event where target_type = 'notification_channel'`).Scan(&details); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if !strings.Contains(details, "127.0.0.1") || strings.Contains(details, "alex@example.org") {
		t.Errorf("the audit trail names the host and no recipient: %q", details)
	}

	if rec := call(admin, "DELETE", base, ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete: %d", rec.Code)
	}
	if rec := call(admin, "GET", "/api/v1/admin/notifications", ""); !strings.Contains(rec.Body.String(), `"email":null`) {
		t.Errorf("after delete: %s", rec.Body.String())
	}
}
