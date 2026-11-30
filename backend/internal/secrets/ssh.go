package secrets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"
)

// SSH secrets. A secret of kind ssh holds a private key; Run uses it to run a
// command on an allowed host and hands back exit code and output. The agent names the
// secret, the host and the command; it never receives the key. Each host's public key
// is remembered from the first connection and a different one later is refused, as
// plain SSH does with known_hosts.

// Limits of an SSH run.
const (
	sshDialTimeout     = 10 * time.Second
	sshDefaultTimeout  = 60 * time.Second
	sshMaxTimeout      = 10 * time.Minute
	sshMaxOutput       = 1 << 20
	sshMaxCommand      = 8192
	sshAuditCommandLen = 300
)

// SSHRequest is an ssh_with_secret request.
type SSHRequest struct {
	Secret  string
	Host    string // name or address, optionally with :port (default 22)
	Command string
	Timeout time.Duration
}

// SSHResult is what the command did.
type SSHResult struct {
	Host            string `json:"host"`
	ExitCode        int    `json:"exit_code"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	Truncated       bool   `json:"truncated"`
	TimedOut        bool   `json:"timed_out"`
	DurationMS      int64  `json:"duration_ms"`
	HostKey         string `json:"host_key"`
	HostKeyRecorded bool   `json:"host_key_recorded"`
}

// checkPrivateKey reports a key that cannot be used (unparsable or protected by a
// passphrase, which TK cannot type).
func checkPrivateKey(pem string) error {
	_, err := ssh.ParsePrivateKey([]byte(pem))
	var missing *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		return errors.New("the private key is protected by a passphrase; store an unprotected copy (TK seals it)")
	case err != nil:
		return errors.New("the value is not a private SSH key (paste the whole file, from -----BEGIN to -----END)")
	}
	return nil
}

// hostKeyFingerprint turns a stored "type base64" host key into "type SHA256:…".
func hostKeyFingerprint(authorized string) string {
	parts := strings.Fields(authorized)
	if len(parts) < 2 {
		return authorized
	}
	raw, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return authorized
	}
	sum := sha256.Sum256(raw)
	return parts[0] + " SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// sshTarget normalises host and port and checks them against the secret's list: an
// entry without a port allows port 22 only.
func sshTarget(host string, allowed []string) (hostPort string, ok bool) {
	host = strings.ToLower(strings.TrimSpace(host))
	h, p, err := net.SplitHostPort(host)
	if err != nil {
		h, p = host, "22"
	}
	for _, a := range allowed {
		ah, ap, err := net.SplitHostPort(a)
		if err != nil {
			ah, ap = a, "22"
		}
		if ah == h && ap == p {
			return net.JoinHostPort(h, p), true
		}
	}
	return net.JoinHostPort(h, p), false
}

// cappedBuffer keeps the first max bytes written and remembers that it dropped more.
type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.max - c.buf.Len(); room < len(p) {
		if room > 0 {
			c.buf.Write(p[:room])
		}
		c.truncated = true
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *cappedBuffer) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return string(bytes.ToValidUTF8(c.buf.Bytes(), []byte("�")))
}

// Run runs req.Command on req.Host with the caller's SSH secret req.Secret.
func (s *Service) Run(ctx context.Context, claimsJSON string, req SSHRequest) (SSHResult, error) {
	if s.box == nil {
		return SSHResult{}, ErrNoKey
	}
	refuse := func(format string, a ...any) (SSHResult, error) {
		return SSHResult{}, fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, a...))
	}
	command := strings.TrimSpace(req.Command)
	if command == "" || len(command) > sshMaxCommand || !utf8.ValidString(command) {
		return refuse("the command must be text of 1 to %d bytes", sshMaxCommand)
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = sshDefaultTimeout
	}
	timeout = min(timeout, sshMaxTimeout)

	var (
		sec      Secret
		sealed   []byte
		hostKeys map[string]string
	)
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select id::text, name, inject_kind, inject_name, allowed_hosts, sealed_value, host_keys
			from public.agent_secrets where lower(name) = lower($1)
		`, strings.TrimSpace(req.Secret)).Scan(&sec.ID, &sec.Name, &sec.InjectKind, &sec.InjectName, &sec.AllowedHosts, &sealed, &hostKeys)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return SSHResult{}, ErrNotFound
	}
	if err != nil {
		return SSHResult{}, err
	}
	if sec.InjectKind != "ssh" {
		return refuse("secret %q is not an SSH key: use call_with_secret", sec.Name)
	}
	hostPort, ok := sshTarget(req.Host, sec.AllowedHosts)
	audit := func(action string, res SSHResult, reason string) {
		cmd := command
		if len(cmd) > sshAuditCommandLen {
			cmd = cmd[:sshAuditCommandLen] + "…"
		}
		detail := map[string]any{"name": sec.Name, "kind": "ssh", "host": hostPort, "user": sec.InjectName, "command": cmd,
			"exit_code": res.ExitCode, "duration_ms": res.DurationMS}
		if reason != "" {
			detail["reason"] = reason
		}
		s.auditSSH(ctx, claimsJSON, sec.ID, action, detail, action == "use")
	}
	if !ok {
		reason := fmt.Sprintf("secret %q may only be used on %s, not on %s", sec.Name, strings.Join(sec.AllowedHosts, ", "), hostPort)
		audit("refused", SSHResult{}, reason)
		return SSHResult{}, fmt.Errorf("%w: %s", ErrRefused, reason)
	}
	plain, err := s.box.Open(sealed)
	if err != nil {
		return SSHResult{}, errors.New("the stored secret cannot be opened (is KS_SECRETS_KEY the key it was saved with?)")
	}
	signer, err := ssh.ParsePrivateKey(plain)
	if err != nil {
		return SSHResult{}, errors.New("the stored SSH key cannot be read")
	}

	known := hostKeys[hostPort]
	var seen string
	config := &ssh.ClientConfig{
		User:    sec.InjectName,
		Auth:    []ssh.AuthMethod{ssh.PublicKeys(signer)},
		Timeout: sshDialTimeout,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
			if known != "" && known != seen {
				return fmt.Errorf("the host key of %s changed (remembered %s, now %s): refused; if the server was really reinstalled, store the secret again in the web interface", hostPort, hostKeyFingerprint(known), hostKeyFingerprint(seen))
			}
			return nil
		},
	}
	res := SSHResult{Host: hostPort}
	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := (&net.Dialer{Timeout: sshDialTimeout}).DialContext(runCtx, "tcp", hostPort)
	if err != nil {
		audit("use", res, "connect: "+err.Error())
		return SSHResult{}, fmt.Errorf("cannot connect to %s: %s", hostPort, err)
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(conn, hostPort, config)
	if err != nil {
		conn.Close()
		reason := err.Error()
		if strings.Contains(reason, "host key of") {
			audit("refused", res, reason)
			return SSHResult{}, fmt.Errorf("%w: %s", ErrRefused, strings.TrimPrefix(reason, "ssh: handshake failed: "))
		}
		audit("use", res, "ssh: "+reason)
		return SSHResult{}, fmt.Errorf("ssh to %s failed: %s", hostPort, reason)
	}
	client := ssh.NewClient(clientConn, chans, reqs)
	defer client.Close()
	res.HostKey = hostKeyFingerprint(seen)
	if known == "" {
		res.HostKeyRecorded = true
		s.rememberHostKey(ctx, claimsJSON, sec.ID, hostPort, seen)
	}

	session, err := client.NewSession()
	if err != nil {
		audit("use", res, "session: "+err.Error())
		return SSHResult{}, fmt.Errorf("ssh session on %s failed: %s", hostPort, err)
	}
	defer session.Close()
	stdout := &cappedBuffer{max: sshMaxOutput}
	stderr := &cappedBuffer{max: sshMaxOutput}
	session.Stdout, session.Stderr = stdout, stderr
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case err = <-done:
	case <-runCtx.Done():
		res.TimedOut = true
		_ = session.Signal(ssh.SIGKILL)
		client.Close()
		err = <-done
	}
	res.DurationMS = time.Since(start).Milliseconds()
	res.Stdout, res.Stderr = stdout.text(), stderr.text()
	res.Truncated = stdout.truncated || stderr.truncated
	var exitErr *ssh.ExitError
	switch {
	case err == nil:
		res.ExitCode = 0
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitStatus()
	case res.TimedOut:
		res.ExitCode = -1
	default:
		res.ExitCode = -1
		res.Stderr += "\n[" + err.Error() + "]"
	}
	reason := ""
	if res.TimedOut {
		reason = fmt.Sprintf("timed out after %s", timeout)
	}
	audit("use", res, reason)
	return res, nil
}

// rememberHostKey stores the host key seen at the first connection.
func (s *Service) rememberHostKey(ctx context.Context, claimsJSON, id, hostPort, key string) {
	actx := context.WithoutCancel(ctx)
	_ = s.db.WithUser(actx, claimsJSON, func(tx pgx.Tx) error {
		_, err := tx.Exec(actx, `
			update public.agent_secrets set host_keys = host_keys || jsonb_build_object($2::text, $3::text)
			where id = $1::uuid and not host_keys ? $2
		`, id, hostPort, key)
		return err
	})
}

// auditSSH writes one audit row (and marks the secret used).
func (s *Service) auditSSH(ctx context.Context, claimsJSON, id, action string, detail map[string]any, used bool) {
	actx := context.WithoutCancel(ctx)
	_ = s.db.WithUser(actx, claimsJSON, func(tx pgx.Tx) error {
		if used {
			if _, err := tx.Exec(actx, `update public.agent_secrets set last_used_at = now() where id = $1::uuid`, id); err != nil {
				return err
			}
		}
		return audit(actx, tx, id, action, detail)
	})
}
