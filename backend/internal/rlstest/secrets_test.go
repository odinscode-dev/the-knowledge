package rlstest

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// TestSecrets_ProxyEndToEnd: a person stores a secret in the web interface; an
// agent whose token may use secrets sends a request through call_with_secret; the
// service receives the secret, the agent never sees it (blacked out in the answer),
// other hosts, plain http and redirects are refused or not followed, a token without
// the switch and another account get nothing, a token cannot manage secrets, and every
// use is audited without the value.
func TestSecrets_ProxyEndToEnd(t *testing.T) {
	requireDB(t)
	const value = "s3cr3t-value-123"

	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "https://elsewhere.example/steal", http.StatusFound)
		default:
			w.Header().Set("Content-Type", "application/json")
			ok := r.Header.Get("Authorization") == "Bearer "+value
			fmt.Fprintf(w, `{"authorized":%v,"echo":%q,"method":%q}`, ok, r.Header.Get("Authorization"), r.Method)
		}
	}))
	defer service.Close()
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: service.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(service.URL, "https://")

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	const jwtSecret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(jwtSecret, "test", time.Hour)
	cfg := config.Load()
	cfg.JWTSecret, cfg.JWTIssuer, cfg.BackupDir = jwtSecret, "test", t.TempDir()
	cfg.SecretsKey = base64.StdEncoding.EncodeToString(key)
	cfg.OutboundCAFile = caFile
	stub := stubEmbeddingServer(t)
	svc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	handler := httpapi.New(cfg, slog.Default(), testDB, auth.NewAuthenticator(testDB, signer), svc, search.New(testDB, stub, slog.Default(), 4, 50), nil, nil, nil, qualityRecorder(t)).Handler

	owner := newUser(t, "user1")
	other := newUser(t, "user1")
	send := func(req *http.Request) *httptest.ResponseRecorder {
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	session := func(user, method, path, body string) *httptest.ResponseRecorder {
		token, _, err := signer.MintWithClaims(user, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		return send(req)
	}
	bearer := func(pat, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+pat)
		return send(req)
	}
	mint := func(user, body string) (id, pat string) {
		rec := session(user, http.MethodPost, "/api/v1/tokens", body)
		var c struct{ ID, Token string }
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &c) != nil {
			t.Fatalf("token: %d %s", rec.Code, rec.Body)
		}
		return c.ID, c.Token
	}
	tool := func(pat, name string, args map[string]any) (string, bool) {
		raw, _ := json.Marshal(args)
		rec := bearer(pat, http.MethodPost, "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, raw))
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		return out.Result.Content[0].Text, out.Result.IsError
	}

	// Stored in the web interface; the value never comes back.
	rec := session(owner, http.MethodPost, "/api/v1/secrets", fmt.Sprintf(
		`{"name":"svc","description":"Test service","value":%q,"inject_kind":"header","inject_name":"Authorization","inject_format":"Bearer {secret}","allowed_hosts":[%q]}`, value, host))
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), value) {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if rec := session(owner, http.MethodGet, "/api/v1/secrets", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), value) || !strings.Contains(rec.Body.String(), `"svc"`) {
		t.Errorf("list = %d %s", rec.Code, rec.Body)
	}
	var stored []byte
	if err := adminDB.Pool().QueryRow(ctx(), `select sealed_value from public.agent_secrets where id = $1::uuid`, created.ID).Scan(&stored); err != nil || strings.Contains(string(stored), value) {
		t.Errorf("the value must be stored sealed: %v", err)
	}

	_, allowed := mint(owner, `{"label":"agent","use_secrets":true}`)
	_, plain := mint(owner, `{"label":"no secrets"}`)

	text, isErr := tool(allowed, "call_with_secret", map[string]any{"secret": "svc", "url": service.URL + "/api"})
	if isErr || !strings.Contains(text, "HTTP 200") || !strings.Contains(text, `"authorized":true`) {
		t.Fatalf("call: %v %q", isErr, text)
	}
	if strings.Contains(text, value) || !strings.Contains(text, "[secret]") {
		t.Errorf("the secret must be blacked out in the answer: %q", text)
	}
	if text, _ := tool(allowed, "list_secrets", map[string]any{}); !strings.Contains(text, "svc") || strings.Contains(text, value) {
		t.Errorf("list_secrets: %q", text)
	}

	// Refused: another host, plain http, credentials in the URL; a redirect is returned.
	u, _ := url.Parse(service.URL)
	for name, target := range map[string]string{
		"other host":  "https://localhost:" + u.Port() + "/api",
		"plain http":  "http://" + host + "/api",
		"credentials": "https://x:y@" + host + "/api",
	} {
		if text, isErr := tool(allowed, "call_with_secret", map[string]any{"secret": "svc", "url": target}); !isErr {
			t.Errorf("%s accepted: %q", name, text)
		}
	}
	if text, _ := tool(allowed, "call_with_secret", map[string]any{"secret": "svc", "url": service.URL + "/redirect"}); !strings.Contains(text, "HTTP 302") || !strings.Contains(text, "elsewhere.example") {
		t.Errorf("a redirect must be returned, not followed: %q", text)
	}
	if text, isErr := tool(allowed, "call_with_secret", map[string]any{"secret": "svc", "url": service.URL + "/api", "headers": map[string]string{"Authorization": "Bearer other"}}); !isErr {
		t.Errorf("overriding the secret's header accepted: %q", text)
	}

	// No switch, no secrets; another account has none; a token cannot manage them.
	if text, isErr := tool(plain, "call_with_secret", map[string]any{"secret": "svc", "url": service.URL + "/api"}); !isErr || !strings.Contains(text, "may not use secrets") {
		t.Errorf("token without use_secrets: %v %q", isErr, text)
	}
	_, otherPAT := mint(other, `{"label":"other","use_secrets":true}`)
	if text, isErr := tool(otherPAT, "call_with_secret", map[string]any{"secret": "svc", "url": service.URL + "/api"}); !isErr || !strings.Contains(text, "no secret with this name") {
		t.Errorf("another account used it: %v %q", isErr, text)
	}
	if rec := bearer(allowed, http.MethodGet, "/api/v1/secrets", ""); rec.Code != http.StatusForbidden {
		t.Errorf("a token listing secrets = %d", rec.Code)
	}
	if rec := bearer(plain, http.MethodPost, "/api/v1/tokens", `{"label":"x","use_secrets":true}`); rec.Code != http.StatusForbidden {
		t.Errorf("a token minting a secrets token = %d", rec.Code)
	}

	// Audited, without the value.
	var uses, refused int
	var leaked bool
	if err := adminDB.Pool().QueryRow(ctx(), `
		select count(*) filter (where action = 'use'), count(*) filter (where action = 'refused'),
		       bool_or(detail::text like '%' || $2 || '%')
		from audit.event where target_type = 'secret' and target_id = $1::uuid
	`, created.ID, value).Scan(&uses, &refused, &leaked); err != nil || uses != 2 || refused != 2 || leaked {
		t.Errorf("audit: %d uses (want 2), %d refused (want 2: other host, header), value in detail %v, err %v", uses, refused, leaked, err)
	}

	// Changing keeps the value unless a new one is sent; deleting removes it.
	if rec := session(owner, http.MethodPatch, "/api/v1/secrets/"+created.ID, fmt.Sprintf(`{"name":"svc","inject_kind":"header","inject_name":"Authorization","inject_format":"Bearer {secret}","allowed_hosts":[%q]}`, host)); rec.Code != http.StatusOK {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	if text, _ := tool(allowed, "call_with_secret", map[string]any{"secret": "svc", "url": service.URL + "/api"}); !strings.Contains(text, `"authorized":true`) {
		t.Errorf("after an update without value the stored one must stay: %q", text)
	}
	if rec := session(owner, http.MethodDelete, "/api/v1/secrets/"+created.ID, ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d", rec.Code)
	}
}
