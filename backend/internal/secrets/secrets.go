// Package secrets stores access keys an agent may use without seeing them, and sends
// requests with them. A person stores a secret in the web interface; it is
// sealed with KS_SECRETS_KEY and never handed out again. The agent names a secret and
// a request; Call loads the secret under the caller's RLS (migration 0059: owner only),
// checks the target against the secret's allowed hosts, inserts the value as the
// secret says (a header or a query parameter), sends the request, and returns the
// answer with the value blacked out wherever it appears.
package secrets

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// Caller-facing errors.
var (
	ErrNotFound = errors.New("no secret with this name (list_secrets shows yours)")
	ErrInvalid  = errors.New("invalid")
	ErrNoKey    = errors.New("KS_SECRETS_KEY is not set in this deployment, so secrets cannot be stored or used")
	ErrRefused  = errors.New("refused")
)

// Limits of a call.
const (
	maxRequestBody  = 1 << 20 // what an agent may send
	maxResponseRead = 1 << 20 // what is read of the answer
	maxResponseText = 100_000 // characters of it handed back
	callTimeout     = 30 * time.Second
	redacted        = "[secret]"
)

// Secret is a stored secret without its value.
type Secret struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	InjectKind   string   `json:"inject_kind"`
	InjectName   string   `json:"inject_name"`
	InjectFormat string   `json:"inject_format"`
	AllowedHosts []string `json:"allowed_hosts"`
	// HostKeys are the SSH host keys remembered from the first connection to each
	// host, as "type fingerprint"; empty for HTTP secrets.
	HostKeys   map[string]string `json:"host_keys,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
	LastUsedAt *time.Time        `json:"last_used_at,omitempty"`
}

// Input creates or changes a secret. On a change, an empty Value keeps the stored one.
type Input struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Value        string   `json:"value"`
	InjectKind   string   `json:"inject_kind"`
	InjectName   string   `json:"inject_name"`
	InjectFormat string   `json:"inject_format"`
	AllowedHosts []string `json:"allowed_hosts"`
}

// Request is a call_with_secret request.
type Request struct {
	Secret  string
	Method  string
	URL     string
	Headers map[string]string
	Body    string
}

// Response is what came back, with the secret blacked out.
type Response struct {
	Status    int               `json:"status"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	Bytes     int               `json:"bytes"`
	Truncated bool              `json:"truncated"`
	Binary    bool              `json:"binary"`
}

// Service is the secret store and the sender.
type Service struct {
	db     *db.DB
	box    *backup.SecretBox
	client *http.Client
}

// New builds the Service. box nil (no KS_SECRETS_KEY) leaves storing and using off;
// caFile adds root certificates for requests (KS_OUTBOUND_CA_FILE).
func New(database *db.DB, box *backup.SecretBox, caFile string) (*Service, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read KS_OUTBOUND_CA_FILE: %w", err)
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("KS_OUTBOUND_CA_FILE holds no PEM certificate")
		}
	}
	transport := &http.Transport{
		Proxy:               nil, // straight to the allowed host, never through an environment proxy
		TLSClientConfig:     &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        10,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Service{db: database, box: box, client: &http.Client{
		Transport: transport,
		Timeout:   callTimeout,
		// A redirect is handed back, never followed: it could point at a host the
		// secret is not allowed to reach.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// SetClient replaces the HTTP client (tests).
func (s *Service) SetClient(c *http.Client) { s.client = c }

// Available reports whether secrets can be stored and used at all.
func (s *Service) Available() bool { return s.box != nil }

var hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?(:[0-9]{1,5})?$`)

// normalize checks an Input and returns it cleaned.
func normalize(in Input, needValue bool) (Input, error) {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.InjectKind = strings.TrimSpace(in.InjectKind)
	in.InjectName = strings.TrimSpace(in.InjectName)
	if in.InjectFormat == "" {
		in.InjectFormat = "{secret}"
	}
	if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`).MatchString(in.Name) {
		return in, bad("name: letters, digits, _ . - only, up to 64 characters")
	}
	if needValue && in.Value == "" {
		return in, bad("the value is required")
	}
	if in.InjectKind != "header" && in.InjectKind != "query" && in.InjectKind != "ssh" {
		return in, bad("inject_kind must be header, query or ssh")
	}
	if in.InjectKind == "ssh" {
		// the value is a private key (several lines), inject_name the login user.
		in.InjectFormat = "{secret}"
		if in.Value != "" {
			in.Value = strings.TrimSpace(strings.ReplaceAll(in.Value, "\r\n", "\n")) + "\n"
			if len(in.Value) > 16384 {
				return in, bad("the private key is over 16384 characters")
			}
			if err := checkPrivateKey(in.Value); err != nil {
				return in, bad("%s", err)
			}
		}
		if !regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`).MatchString(in.InjectName) {
			return in, bad("inject_name: the SSH login user, e.g. deploy")
		}
	} else {
		if len(in.Value) > 8192 || strings.ContainsAny(in.Value, "\r\n") {
			return in, bad("the value must be one line of at most 8192 characters")
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`).MatchString(in.InjectName) {
			return in, bad("inject_name: the header or parameter name, letters, digits, _ . - only")
		}
	}
	if in.InjectKind == "header" && slices.Contains(forbiddenHeaders, strings.ToLower(in.InjectName)) {
		return in, bad("inject_name %q cannot carry a secret", in.InjectName)
	}
	if !strings.Contains(in.InjectFormat, "{secret}") || len(in.InjectFormat) > 200 || strings.ContainsAny(in.InjectFormat, "\r\n") {
		return in, bad("inject_format must contain {secret}, e.g. \"Bearer {secret}\"")
	}
	hosts := make([]string, 0, len(in.AllowedHosts))
	for _, h := range in.AllowedHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
		h = strings.TrimSuffix(h, "/")
		if h == "" {
			continue
		}
		if !hostRE.MatchString(h) || strings.Contains(h, "*") {
			return in, bad("allowed host %q: a host name with optional :port, no paths or wildcards", h)
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 || len(hosts) > 10 {
		return in, bad("one to ten allowed hosts are required")
	}
	in.AllowedHosts = hosts
	return in, nil
}

// forbiddenHeaders are never set by an agent nor used to carry a secret.
var forbiddenHeaders = []string{"host", "content-length", "connection", "transfer-encoding", "proxy-authorization", "proxy-connection", "upgrade", "te", "trailer", "keep-alive"}

const selectSecret = `select id::text, name, description, inject_kind, inject_name, inject_format, allowed_hosts, created_at, updated_at, last_used_at, host_keys from public.agent_secrets`

// secretColumns is what a write returns, in scanSecret's order.
const secretColumns = `id::text, name, description, inject_kind, inject_name, inject_format, allowed_hosts, created_at, updated_at, last_used_at, host_keys`

func scanSecret(row pgx.Row) (Secret, error) {
	var s Secret
	var hostKeys map[string]string
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.InjectKind, &s.InjectName, &s.InjectFormat, &s.AllowedHosts, &s.CreatedAt, &s.UpdatedAt, &s.LastUsedAt, &hostKeys)
	if err == nil && len(hostKeys) > 0 {
		s.HostKeys = make(map[string]string, len(hostKeys))
		for h, k := range hostKeys {
			s.HostKeys[h] = hostKeyFingerprint(k)
		}
	}
	return s, err
}

// List returns the caller's secrets, by name.
func (s *Service) List(ctx context.Context, claimsJSON string) ([]Secret, error) {
	out := []Secret{}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectSecret+` order by lower(name)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			sec, err := scanSecret(rows)
			if err != nil {
				return err
			}
			out = append(out, sec)
		}
		return rows.Err()
	})
	return out, err
}

// Create stores a new secret for the caller and audits it (without the value).
func (s *Service) Create(ctx context.Context, claimsJSON string, in Input) (Secret, error) {
	if s.box == nil {
		return Secret{}, ErrNoKey
	}
	in, err := normalize(in, true)
	if err != nil {
		return Secret{}, err
	}
	sealed, err := s.box.Seal([]byte(in.Value))
	if err != nil {
		return Secret{}, err
	}
	var out Secret
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var err error
		out, err = scanSecret(tx.QueryRow(ctx, `
			insert into public.agent_secrets (name, description, sealed_value, inject_kind, inject_name, inject_format, allowed_hosts)
			values ($1, $2, $3, $4, $5, $6, $7)
			returning `+secretColumns+`
		`, in.Name, in.Description, sealed, in.InjectKind, in.InjectName, in.InjectFormat, in.AllowedHosts))
		if err != nil {
			return err
		}
		return audit(ctx, tx, out.ID, "create", map[string]any{"name": out.Name, "allowed_hosts": out.AllowedHosts})
	})
	return out, mapError(err)
}

// Update changes one of the caller's secrets; an empty Value keeps the stored one.
func (s *Service) Update(ctx context.Context, claimsJSON, id string, in Input) (Secret, error) {
	if s.box == nil {
		return Secret{}, ErrNoKey
	}
	in, err := normalize(in, false)
	if err != nil {
		return Secret{}, err
	}
	var sealed []byte
	if in.Value != "" {
		if sealed, err = s.box.Seal([]byte(in.Value)); err != nil {
			return Secret{}, err
		}
	}
	var out Secret
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var err error
		out, err = scanSecret(tx.QueryRow(ctx, `
			update public.agent_secrets set
			  name = $2, description = $3, sealed_value = coalesce($4, sealed_value),
			  inject_kind = $5, inject_name = $6, inject_format = $7, allowed_hosts = $8, updated_at = now()
			where id = $1::uuid
			returning `+secretColumns+`
		`, id, in.Name, in.Description, sealed, in.InjectKind, in.InjectName, in.InjectFormat, in.AllowedHosts))
		if err != nil {
			return err
		}
		return audit(ctx, tx, out.ID, "update", map[string]any{"name": out.Name, "allowed_hosts": out.AllowedHosts, "value_changed": sealed != nil})
	})
	return out, mapError(err)
}

// Delete removes one of the caller's secrets.
func (s *Service) Delete(ctx context.Context, claimsJSON, id string) error {
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `delete from public.agent_secrets where id = $1::uuid returning name`, id).Scan(&name); err != nil {
			return err
		}
		return audit(ctx, tx, id, "delete", map[string]any{"name": name})
	})
	return mapError(err)
}

// Call sends req with the caller's secret, after checking the target.
func (s *Service) Call(ctx context.Context, claimsJSON string, req Request) (Response, error) {
	if s.box == nil {
		return Response{}, ErrNoKey
	}
	refuse := func(format string, a ...any) (Response, error) {
		return Response{}, fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, a...))
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}, method) {
		return refuse("method must be GET, HEAD, POST, PUT, PATCH or DELETE")
	}
	if len(req.Body) > maxRequestBody {
		return refuse("the request body is over %d bytes", maxRequestBody)
	}
	target, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || target.Scheme != "https" || target.Host == "" || target.User != nil {
		return refuse("url must be an absolute https:// address without credentials")
	}

	// Load the secret under the caller's RLS: only their own exists for them.
	var (
		sec    Secret
		sealed []byte
	)
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select id::text, name, inject_kind, inject_name, inject_format, allowed_hosts, sealed_value
			from public.agent_secrets where lower(name) = lower($1)
		`, strings.TrimSpace(req.Secret)).Scan(&sec.ID, &sec.Name, &sec.InjectKind, &sec.InjectName, &sec.InjectFormat, &sec.AllowedHosts, &sealed)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Response{}, ErrNotFound
	}
	if err != nil {
		return Response{}, err
	}
	// From here on the secret is known: a refusal is audited too — a request steered
	// at another host is exactly what an injected instruction would try.
	refuseAudited := func(format string, a ...any) (Response, error) {
		reason := fmt.Sprintf(format, a...)
		s.auditUse(ctx, claimsJSON, sec, "refused", method, target, 0, reason)
		return Response{}, fmt.Errorf("%w: %s", ErrRefused, reason)
	}
	if sec.InjectKind == "ssh" {
		return refuse("secret %q is an SSH key: use ssh_with_secret", sec.Name)
	}
	if !hostAllowed(target, sec.AllowedHosts) {
		return refuseAudited("secret %q may only be sent to %s, not to %s", sec.Name, strings.Join(sec.AllowedHosts, ", "), target.Host)
	}
	plain, err := s.box.Open(sealed)
	if err != nil {
		return Response{}, fmt.Errorf("the stored secret cannot be opened (is KS_SECRETS_KEY the key it was saved with?)")
	}
	value := string(plain)
	injected := strings.ReplaceAll(sec.InjectFormat, "{secret}", value)

	if sec.InjectKind == "query" {
		q := target.Query()
		q.Set(sec.InjectName, injected)
		target.RawQuery = q.Encode()
	}
	var body io.Reader
	if req.Body != "" {
		body = strings.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return refuse("the request cannot be built: %s", redact(err.Error(), value, injected))
	}
	for k, v := range req.Headers {
		lk := strings.ToLower(strings.TrimSpace(k))
		if slices.Contains(forbiddenHeaders, lk) || (sec.InjectKind == "header" && lk == strings.ToLower(sec.InjectName)) {
			return refuseAudited("header %q cannot be set", k)
		}
		if strings.ContainsAny(k+v, "\r\n") {
			return refuseAudited("header %q contains a line break", k)
		}
		httpReq.Header.Set(k, v)
	}
	if httpReq.Header.Get("User-Agent") == "" {
		httpReq.Header.Set("User-Agent", "TheKnowledge-SecretProxy/1")
	}
	if sec.InjectKind == "header" {
		httpReq.Header.Set(sec.InjectName, injected)
	}

	resp, sendErr := s.client.Do(httpReq)
	status := 0
	var out Response
	if sendErr == nil {
		defer resp.Body.Close()
		status = resp.StatusCode
		out, err = readResponse(resp, value, injected)
		if err != nil {
			sendErr = err
		}
	}
	failure := ""
	if sendErr != nil {
		failure = redact(sendErr.Error(), value, injected)
	}
	s.auditUse(ctx, claimsJSON, sec, "use", method, target, status, failure)
	if sendErr != nil {
		return Response{}, fmt.Errorf("the request failed: %s", redact(sendErr.Error(), value, injected))
	}
	return out, nil
}

// auditUse records a use or a refusal: name, method, host, path, status and why it
// failed; never the query (it may carry the secret), the body or the answer.
func (s *Service) auditUse(ctx context.Context, claimsJSON string, sec Secret, action, method string, target *url.URL, status int, reason string) {
	actx := context.WithoutCancel(ctx)
	detail := map[string]any{"name": sec.Name, "method": method, "host": target.Host, "path": target.Path, "status": status}
	if reason != "" {
		detail["reason"] = reason
	}
	_ = s.db.WithUser(actx, claimsJSON, func(tx pgx.Tx) error {
		if action == "use" {
			if _, err := tx.Exec(actx, `update public.agent_secrets set last_used_at = now() where id = $1::uuid`, sec.ID); err != nil {
				return err
			}
		}
		return audit(actx, tx, sec.ID, action, detail)
	})
}

// hostAllowed reports whether target's host (and port) is on the list. An entry
// without a port allows only the default port 443.
func hostAllowed(target *url.URL, allowed []string) bool {
	host := strings.ToLower(target.Hostname())
	port := target.Port()
	for _, a := range allowed {
		h, p, err := net.SplitHostPort(a)
		if err != nil {
			h, p = a, ""
		}
		if h != host {
			continue
		}
		if p == port || (p == "" && port == "443") || (p == "443" && port == "") {
			return true
		}
	}
	return false
}

// readResponse reads up to maxResponseRead of the answer and blacks out the secret.
func readResponse(resp *http.Response, value, injected string) (Response, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseRead+1))
	if err != nil {
		return Response{}, err
	}
	out := Response{Status: resp.StatusCode, Headers: map[string]string{}, Bytes: len(raw)}
	if len(raw) > maxResponseRead {
		raw, out.Truncated = raw[:maxResponseRead], true
	}
	for _, h := range []string{"Content-Type", "Location", "Retry-After", "ETag", "Last-Modified", "Link", "X-Total-Count"} {
		if v := resp.Header.Get(h); v != "" {
			out.Headers[h] = redact(v, value, injected)
		}
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	textual := strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "xml") ||
		strings.Contains(ct, "javascript") || strings.Contains(ct, "x-www-form-urlencoded") || (ct == "" && utf8.Valid(raw))
	if !textual || !utf8.Valid(bytes.ToValidUTF8(raw, nil)) {
		out.Binary = true
		return out, nil
	}
	text := redact(string(bytes.ToValidUTF8(raw, []byte("�"))), value, injected)
	if utf8.RuneCountInString(text) > maxResponseText {
		text, out.Truncated = string([]rune(text)[:maxResponseText]), true
	}
	out.Body = text
	return out, nil
}

// redact blacks out the secret and its inserted form in s. Values shorter than four
// characters are not searched for: they would black out ordinary text.
func redact(s, value, injected string) string {
	for _, v := range []string{injected, value, url.QueryEscape(value)} {
		if len(v) >= 4 {
			s = strings.ReplaceAll(s, v, redacted)
		}
	}
	return s
}

func audit(ctx context.Context, tx pgx.Tx, id, action string, detail map[string]any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `select audit.log_event('secret', $1::uuid, $2, $3::jsonb)`, id, action, raw)
	return err
}

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case strings.Contains(err.Error(), "agent_secrets_name_idx"):
		return fmt.Errorf("%w: you already have a secret with this name", ErrInvalid)
	}
	return err
}
