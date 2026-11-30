package rlstest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// testSSHServer accepts one client key for user "deploy" and answers every exec request
// with "ran: <command>" on stdout; the command "fail" exits 3 with "boom" on stderr.
func testSSHServer(t *testing.T, ln net.Listener, hostKey ssh.Signer, clientKey ssh.PublicKey) {
	t.Helper()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if meta.User() == "deploy" && bytes.Equal(key.Marshal(), clientKey.Marshal()) {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	cfg.AddHostKey(hostKey)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, _ := nc.Accept()
					go func() {
						for r := range creqs {
							if r.Type != "exec" {
								_ = r.Reply(false, nil)
								continue
							}
							n := binary.BigEndian.Uint32(r.Payload[:4])
							cmd := string(r.Payload[4 : 4+n])
							_ = r.Reply(true, nil)
							status := uint32(0)
							fmt.Fprintf(ch, "ran: %s\n", cmd)
							if cmd == "fail" {
								fmt.Fprint(ch.Stderr(), "boom")
								status = 3
							}
							_, _ = ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, status))
							ch.Close()
						}
					}()
				}
			}()
		}
	}()
}

// TestSSHSecrets_EndToEnd: an SSH key stored in the web interface lets the
// agent run a command over SSH without seeing the key; the host key is remembered at
// the first connection and a changed one refused; other hosts are refused; every use
// and refusal is audited without the key.
func TestSSHSecrets_EndToEnd(t *testing.T) {
	requireDB(t)
	_, clientPriv, _ := ed25519.GenerateKey(rand.Reader)
	clientSigner, _ := ssh.NewSignerFromKey(clientPriv)
	block, _ := ssh.MarshalPrivateKey(clientPriv, "test")
	privatePEM := string(pem.EncodeToMemory(block))
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := ssh.NewSignerFromKey(hostPriv)
	_, otherHostPriv, _ := ed25519.GenerateKey(rand.Reader)
	otherHostSigner, _ := ssh.NewSignerFromKey(otherHostPriv)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	testSSHServer(t, ln, hostSigner, clientSigner.PublicKey())

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	const jwtSecret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(jwtSecret, "test", time.Hour)
	cfg := config.Load()
	cfg.JWTSecret, cfg.JWTIssuer, cfg.BackupDir = jwtSecret, "test", t.TempDir()
	cfg.SecretsKey = base64.StdEncoding.EncodeToString(key)
	stub := stubEmbeddingServer(t)
	svc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	handler := httpapi.New(cfg, slog.Default(), testDB, auth.NewAuthenticator(testDB, signer), svc, search.New(testDB, stub, slog.Default(), 4, 50), nil, nil, nil, qualityRecorder(t)).Handler

	owner := newUser(t, "user1")
	send := func(req *http.Request) *httptest.ResponseRecorder {
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	session := func(method, path, body string) *httptest.ResponseRecorder {
		token, _, _ := signer.MintWithClaims(owner, nil)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		return send(req)
	}
	body, _ := json.Marshal(map[string]any{"name": "testhost", "description": "SSH test", "value": privatePEM,
		"inject_kind": "ssh", "inject_name": "deploy", "allowed_hosts": []string{addr}})
	rec := session(http.MethodPost, "/api/v1/secrets", string(body))
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "PRIVATE KEY") {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	rec = session(http.MethodPost, "/api/v1/tokens", `{"label":"agent","use_secrets":true}`)
	var tok struct{ Token string }
	_ = json.Unmarshal(rec.Body.Bytes(), &tok)

	tool := func(name string, args map[string]any) (string, bool) {
		raw, _ := json.Marshal(args)
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, raw)))
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		rec := send(req)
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

	text, isErr := tool("ssh_with_secret", map[string]any{"secret": "testhost", "host": addr, "command": "uptime"})
	if isErr || !strings.Contains(text, "exit code 0") || !strings.Contains(text, "ran: uptime") || !strings.Contains(text, "First connection") {
		t.Fatalf("first run: %v %q", isErr, text)
	}
	if strings.Contains(text, "PRIVATE KEY") {
		t.Fatal("the key must never come back")
	}
	text, _ = tool("ssh_with_secret", map[string]any{"secret": "testhost", "host": addr, "command": "fail"})
	if !strings.Contains(text, "exit code 3") || !strings.Contains(text, "boom") || strings.Contains(text, "First connection") {
		t.Errorf("second run: %q", text)
	}
	if text, _ := tool("list_secrets", map[string]any{}); !strings.Contains(text, "SSH key, user deploy") {
		t.Errorf("list_secrets: %q", text)
	}
	if text, isErr := tool("ssh_with_secret", map[string]any{"secret": "testhost", "host": "127.0.0.2:22", "command": "uptime"}); !isErr || !strings.Contains(text, "may only be used on") {
		t.Errorf("another host: %v %q", isErr, text)
	}
	if text, isErr := tool("call_with_secret", map[string]any{"secret": "testhost", "url": "https://" + addr + "/"}); !isErr || !strings.Contains(text, "use ssh_with_secret") {
		t.Errorf("an SSH key through call_with_secret: %v %q", isErr, text)
	}

	// The same address now shows another host key: refused.
	ln.Close()
	ln2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("could not listen on %s again: %v", addr, err)
	}
	defer ln2.Close()
	testSSHServer(t, ln2, otherHostSigner, clientSigner.PublicKey())
	if text, isErr := tool("ssh_with_secret", map[string]any{"secret": "testhost", "host": addr, "command": "uptime"}); !isErr || !strings.Contains(text, "host key of") || !strings.Contains(text, "changed") {
		t.Errorf("a changed host key must be refused: %v %q", isErr, text)
	}

	var uses, refused int
	var leaked bool
	if err := adminDB.Pool().QueryRow(ctx(), `
		select count(*) filter (where action = 'use'), count(*) filter (where action = 'refused'),
		       coalesce(bool_or(detail::text like '%PRIVATE KEY%'), false)
		from audit.event where target_type = 'secret' and target_id = $1::uuid
	`, created.ID).Scan(&uses, &refused, &leaked); err != nil || uses != 2 || refused != 2 || leaked {
		t.Errorf("audit: %d uses (want 2), %d refused (want 2), key in detail %v, err %v", uses, refused, leaked, err)
	}
	var hostKeys string
	_ = adminDB.Pool().QueryRow(ctx(), `select host_keys::text from public.agent_secrets where id = $1::uuid`, created.ID).Scan(&hostKeys)
	if !strings.Contains(hostKeys, addr) || !strings.Contains(hostKeys, "ssh-ed25519") {
		t.Errorf("host key not remembered: %s", hostKeys)
	}
}
