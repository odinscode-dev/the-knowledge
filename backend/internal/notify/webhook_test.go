package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSign_IsVerifiableByTheReceiver(t *testing.T) {
	body := []byte(`{"a":1}`)
	at := time.Unix(1_800_000_000, 0)
	got := Sign("k", at, body)
	mac := hmac.New(sha256.New, []byte("k"))
	mac.Write([]byte("1800000000."))
	mac.Write(body)
	want := "t=1800000000,v1=" + hex.EncodeToString(mac.Sum(nil))
	if got != want {
		t.Errorf("Sign = %q, want %q", got, want)
	}
	if Sign("other", at, body) == got || Sign("k", at.Add(time.Second), body) == got {
		t.Error("a different secret or time must change the signature")
	}
}

func TestSend_PostsJSONAndSignsOnlyWithASecret(t *testing.T) {
	var sawSig, sawCT, sawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sawSig, sawCT, sawBody = r.Header.Get("X-TK-Signature"), r.Header.Get("Content-Type"), string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := NewClient()
	p := Payload{Text: "hello", Event: "backup", State: StateFiring, Instance: "X", Time: time.Unix(1, 0)}

	res := c.Send(context.Background(), Channel{Secrets: Secrets{URL: srv.URL}}, p)
	if !res.OK() || sawSig != "" || sawCT != "application/json" || !strings.Contains(sawBody, `"text":"hello"`) {
		t.Errorf("unsigned send: %+v sig=%q ct=%q body=%q", res, sawSig, sawCT, sawBody)
	}
	res = c.Send(context.Background(), Channel{Secrets: Secrets{URL: srv.URL, SigningSecret: "k"}}, p)
	if !res.OK() || sawSig == "" {
		t.Errorf("signed send: %+v sig=%q", res, sawSig)
	}
}

func TestSend_FailuresNeverRevealTheURL(t *testing.T) {
	secretURL := "http://127.0.0.1:1/services/T000/B000/XXXXSECRETKEYXXXX"
	res := NewClient().Send(context.Background(), Channel{Secrets: Secrets{URL: secretURL}}, Payload{Time: time.Now()})
	if res.OK() || res.Status != 0 {
		t.Fatalf("an unreachable receiver must fail: %+v", res)
	}
	if strings.Contains(res.Detail, "SECRETKEY") || strings.Contains(res.Detail, "/services") {
		t.Errorf("the detail must not carry the path of the URL: %q", res.Detail)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("channel_not_found"))
	}))
	defer srv.Close()
	res = NewClient().Send(context.Background(), Channel{Secrets: Secrets{URL: srv.URL + "/services/KEY"}}, Payload{Time: time.Now()})
	if res.OK() || res.Status != 500 || !strings.Contains(res.Detail, "channel_not_found") || strings.Contains(res.Detail, "KEY") {
		t.Errorf("a refusal reports the status and the receiver's reason, not the path: %+v", res)
	}
}

func TestSend_RedirectIsAFailure(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Error("the redirect must not be followed") }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()
	res := NewClient().Send(context.Background(), Channel{Secrets: Secrets{URL: srv.URL}}, Payload{Time: time.Now()})
	if res.OK() || res.Status != http.StatusFound {
		t.Errorf("a 302 is a failure to fix in the settings: %+v", res)
	}
}

func TestNormalize(t *testing.T) {
	ok := Channel{Kind: KindWebhook, Secrets: Secrets{URL: " https://hooks.example.com/x "}, Settings: Settings{Events: []string{EventSecurity, EventBackup, EventBackup}}}
	if err := ok.Normalize(); err != nil {
		t.Fatal(err)
	}
	if ok.Secrets.URL != "https://hooks.example.com/x" || strings.Join(ok.Settings.Events, ",") != "backup,security" {
		t.Errorf("normalized form: %+v", ok)
	}
	if ok.Settings.ApprovalsAfterHours != DefaultApprovalsAfterHours || ok.Settings.ExpiringWithinDays != DefaultExpiringWithinDays {
		t.Errorf("defaults not filled: %+v", ok.Settings)
	}
	for name, c := range map[string]Channel{
		"empty URL":         {Kind: KindWebhook},
		"not a URL":         {Kind: KindWebhook, Secrets: Secrets{URL: "hooks"}},
		"ftp":               {Kind: KindWebhook, Secrets: Secrets{URL: "ftp://x/y"}},
		"no host":           {Kind: KindWebhook, Secrets: Secrets{URL: "https:///x"}},
		"space in the URL":  {Kind: KindWebhook, Secrets: Secrets{URL: "https://a b/x"}},
		"unknown event":     {Kind: KindWebhook, Secrets: Secrets{URL: "https://x/y"}, Settings: Settings{Events: []string{"nope"}}},
		"threshold too big": {Kind: KindWebhook, Secrets: Secrets{URL: "https://x/y"}, Settings: Settings{ApprovalsAfterHours: MaxApprovalsAfterHours + 1}},
		"negative days":     {Kind: KindWebhook, Secrets: Secrets{URL: "https://x/y"}, Settings: Settings{ExpiringWithinDays: -3}},
	} {
		if err := c.Normalize(); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
}

func TestLabelKeepsOnlySchemeAndHost(t *testing.T) {
	if got := Label("https://hooks.slack.com/services/T0/B0/KEY?x=1"); got != "https://hooks.slack.com" {
		t.Errorf("Label = %q", got)
	}
	if Label("nonsense") != "" {
		t.Error("an unusable URL has no label")
	}
}
