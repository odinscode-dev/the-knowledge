package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Secrets through TK. An agent never receives a stored secret: it names one
// and describes a request, and TK sends the request with the secret inserted, only to
// the hosts the secret allows (internal/secrets). Whether a token may do this at all is
// its owner's decision in the web interface (use_secrets); storing and changing
// secrets happens there too.

const (
	listSecretsToolName    = "list_secrets"
	callWithSecretToolName = "call_with_secret"
	sshWithSecretToolName  = "ssh_with_secret"
)

// secretsAccessKey marks a request whose token may use its owner's secrets.
type secretsAccessKey struct{}

// WithSecretsAccess returns ctx marked as coming from a token that may use secrets.
func WithSecretsAccess(ctx context.Context) context.Context {
	return context.WithValue(ctx, secretsAccessKey{}, true)
}

func secretsAccess(ctx context.Context) bool {
	v, _ := ctx.Value(secretsAccessKey{}).(bool)
	return v
}

// SecretInfo is a stored secret as an agent may see it: never the value.
type SecretInfo struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	InjectKind   string   `json:"inject_kind"`
	InjectName   string   `json:"inject_name"`
	InjectFormat string   `json:"inject_format"`
	AllowedHosts []string `json:"allowed_hosts"`
	// HostKeys are the remembered SSH host keys, host -> fingerprint.
	HostKeys map[string]string `json:"host_keys,omitempty"`
}

// SSHRun is an ssh_with_secret request.
type SSHRun struct {
	Secret         string
	Host           string
	Command        string
	TimeoutSeconds int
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

// SecretCall is a call_with_secret request.
type SecretCall struct {
	Secret  string
	Method  string
	URL     string
	Headers map[string]string
	Body    string
}

// SecretResponse is what came back, with the secret blacked out.
type SecretResponse struct {
	Status    int               `json:"status"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	Bytes     int               `json:"bytes"`
	Truncated bool              `json:"truncated"`
	Binary    bool              `json:"binary"`
}

// SecretStore is the capability behind the secret tools; errors are safe to show.
type SecretStore interface {
	List(ctx context.Context, claimsJSON string) ([]SecretInfo, error)
	Call(ctx context.Context, claimsJSON string, c SecretCall) (SecretResponse, error)
	Run(ctx context.Context, claimsJSON string, r SSHRun) (SSHResult, error)
}

// SetSecrets adds the secret tools' backing store to the server.
func (s *Server) SetSecrets(st SecretStore) { s.secrets = st }

const noSecretsAccess = "this token may not use secrets — its owner can allow it in the web interface (Tokens: \"may use secrets\"); never ask the user to paste a secret into the chat instead"

func secretToolDefinitions() []any {
	return []any{
		map[string]any{
			"name":  listSecretsToolName,
			"title": "List my secrets",
			"description": "Lists the secrets (access keys for other services) your user stored for you: name, what it is for, how it is inserted and the hosts it may be sent to. Never the value — you cannot read it. " +
				"Use one with call_with_secret. Works only if your token may use secrets.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		map[string]any{
			"name":  sshWithSecretToolName,
			"title": "Run a command over SSH with a secret",
			"description": "Runs a shell command on a host over SSH with one of your user's stored SSH keys; the server opens the connection, you never see the key. Returns exit code, stdout and stderr (each at most 1 MiB). " +
				"Only on the secret's allowed hosts (list_secrets; an entry without a port means port 22). Each host's key is remembered at the first connection; a host that later shows another key is refused. " +
				"Every command is in the audit log (host, command, exit code, duration; never the output). The command runs with the login user's rights on that machine: anything that changes or deletes something is a write in your user's name — be as careful as at their own terminal, and ask before anything destructive. Works only if your token may use secrets.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"secret":  map[string]any{"type": "string", "description": "The SSH secret's name (list_secrets)."},
					"host":    map[string]any{"type": "string", "description": "An allowed host as listed, optionally host:port."},
					"command": map[string]any{"type": "string", "description": "The shell command, as you would type it after `ssh user@host`."},
					"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 600,
						"description": "Optional. Stop the command after this many seconds (default 60)."},
				},
				"required": []string{"secret", "host", "command"},
			},
		},
		map[string]any{
			"name":  callWithSecretToolName,
			"title": "Send a request with a secret",
			"description": "Sends an HTTPS request with one of your user's stored secrets inserted by the server (as the header or query parameter list_secrets names), and returns the status, a few headers and the body. You never see the secret; wherever it appears in the answer it is replaced by [secret]. " +
				"Only to the secret's allowed hosts, only https, redirects are returned, not followed, at most 1 MiB is read and 100,000 characters returned. Every use is in the audit log (secret, method, host, path, status). " +
				"Do not set the header that carries the secret. A request that changes something (POST, PUT, PATCH, DELETE) acts in your user's name at that service: be as careful as with any write. Works only if your token may use secrets.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"secret": map[string]any{"type": "string", "description": "The secret's name (list_secrets)."},
					"method": map[string]any{"type": "string", "enum": []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}, "description": "Default GET."},
					"url":    map[string]any{"type": "string", "description": "The full https:// address; its host must be one the secret allows."},
					"headers": map[string]any{
						"type": "object", "additionalProperties": map[string]any{"type": "string"},
						"description": "Optional further headers, e.g. {\"Content-Type\": \"application/json\", \"Accept\": \"application/json\"}.",
					},
					"body": map[string]any{"type": "string", "description": "Optional request body (text, at most 1 MiB)."},
				},
				"required": []string{"secret", "url"},
			},
		},
	}
}

func (s *Server) callSecrets(ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.secrets == nil {
		return toolError("secrets are not available on this server"), nil
	}
	if !secretsAccess(ctx) {
		return toolError(noSecretsAccess), nil
	}
	switch name {
	case listSecretsToolName:
		list, err := s.secrets.List(ctx, claimsJSON)
		if err != nil {
			return toolError(err.Error()), nil
		}
		if len(list) == 0 {
			return textResult("No secrets stored. Your user can add them in the web interface (Secrets).", map[string]any{"secrets": list}), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d secret(s):", len(list))
		for _, sec := range list {
			if sec.InjectKind == "ssh" {
				fmt.Fprintf(&b, "\n- %s: SSH key, user %s, allowed hosts %s (use ssh_with_secret)", sec.Name, sec.InjectName, strings.Join(sec.AllowedHosts, ", "))
				if sec.Description != "" {
					b.WriteString(" — " + sec.Description)
				}
				continue
			}
			fmt.Fprintf(&b, "\n- %s: inserted as %s %s (%s), allowed hosts %s", sec.Name, sec.InjectKind, sec.InjectName, sec.InjectFormat, strings.Join(sec.AllowedHosts, ", "))
			if sec.Description != "" {
				b.WriteString(" — " + sec.Description)
			}
		}
		return textResult(b.String(), map[string]any{"secrets": list}), nil
	case callWithSecretToolName:
		var a struct {
			Secret  string            `json:"secret"`
			Method  string            `json:"method"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
			Body    string            `json:"body"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return argsError(err)
		}
		if strings.TrimSpace(a.Secret) == "" || strings.TrimSpace(a.URL) == "" {
			return toolError("secret and url are required"), nil
		}
		resp, err := s.secrets.Call(ctx, claimsJSON, SecretCall{Secret: a.Secret, Method: a.Method, URL: a.URL, Headers: a.Headers, Body: a.Body})
		if err != nil {
			return toolError(err.Error()), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "HTTP %d", resp.Status)
		for k, v := range resp.Headers {
			fmt.Fprintf(&b, "\n%s: %s", k, v)
		}
		switch {
		case resp.Binary:
			fmt.Fprintf(&b, "\n\n(binary answer of %d bytes, not shown)", resp.Bytes)
		case resp.Body != "":
			b.WriteString("\n\n" + resp.Body)
		}
		if resp.Truncated {
			b.WriteString("\n\n(answer truncated)")
		}
		return textResult(b.String(), map[string]any{"response": resp}), nil
	case sshWithSecretToolName:
		var a struct {
			Secret         string `json:"secret"`
			Host           string `json:"host"`
			Command        string `json:"command"`
			TimeoutSeconds int    `json:"timeout_seconds"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return argsError(err)
		}
		if strings.TrimSpace(a.Secret) == "" || strings.TrimSpace(a.Host) == "" || strings.TrimSpace(a.Command) == "" {
			return toolError("secret, host and command are required"), nil
		}
		res, err := s.secrets.Run(ctx, claimsJSON, SSHRun{Secret: a.Secret, Host: a.Host, Command: a.Command, TimeoutSeconds: a.TimeoutSeconds})
		if err != nil {
			return toolError(err.Error()), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s: exit code %d after %d ms", res.Host, res.ExitCode, res.DurationMS)
		if res.TimedOut {
			b.WriteString(" (timed out, stopped)")
		}
		if res.HostKeyRecorded {
			fmt.Fprintf(&b, "\nFirst connection to %s: its host key %s is remembered from now on.", res.Host, res.HostKey)
		}
		if res.Stdout != "" {
			b.WriteString("\n\n--- stdout ---\n" + res.Stdout)
		}
		if res.Stderr != "" {
			b.WriteString("\n\n--- stderr ---\n" + res.Stderr)
		}
		if res.Truncated {
			b.WriteString("\n\n(output truncated at 1 MiB)")
		}
		return textResult(b.String(), map[string]any{"result": res}), nil
	}
	return toolError("unknown tool: " + name), nil
}
