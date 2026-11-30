package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/secrets"
)

// Secrets: a person stores access keys for other services here; their agent
// uses them through call_with_secret without ever receiving them. Managing them is for
// a web session only — a token (and so an agent) can neither read, add nor change one.

// secretsListHandler serves GET /api/v1/secrets: the caller's own secrets, never a value.
func secretsListHandler(svc *secrets.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := secretsPrincipal(w, r)
		if !ok {
			return
		}
		list, err := svc.List(r.Context(), principal.ClaimsJSON)
		if err != nil {
			logger.Error("secrets list failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"secrets": list, "available": svc.Available()})
	}
}

// secretCreateHandler serves POST /api/v1/secrets.
func secretCreateHandler(svc *secrets.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := secretsPrincipal(w, r)
		if !ok {
			return
		}
		in, ok := decodeSecretInput(w, r)
		if !ok {
			return
		}
		sec, err := svc.Create(r.Context(), principal.ClaimsJSON, in)
		if err != nil {
			writeSecretError(w, logger, "create", err)
			return
		}
		writeJSON(w, http.StatusCreated, sec)
	}
}

// secretUpdateHandler serves PATCH /api/v1/secrets/{id}; an empty value keeps the
// stored one.
func secretUpdateHandler(svc *secrets.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := secretsPrincipal(w, r)
		if !ok {
			return
		}
		in, ok := decodeSecretInput(w, r)
		if !ok {
			return
		}
		sec, err := svc.Update(r.Context(), principal.ClaimsJSON, r.PathValue("id"), in)
		if err != nil {
			writeSecretError(w, logger, "update", err)
			return
		}
		writeJSON(w, http.StatusOK, sec)
	}
}

// secretDeleteHandler serves DELETE /api/v1/secrets/{id}.
func secretDeleteHandler(svc *secrets.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := secretsPrincipal(w, r)
		if !ok {
			return
		}
		if err := svc.Delete(r.Context(), principal.ClaimsJSON, r.PathValue("id")); err != nil {
			writeSecretError(w, logger, "delete", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// secretsPrincipal admits a web session only.
func secretsPrincipal(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		unauthorized(w)
		return nil, false
	}
	if principal.TokenID != "" {
		writeError(w, http.StatusForbidden, errSecretsNeedWeb)
		return nil, false
	}
	return principal, true
}

func decodeSecretInput(w http.ResponseWriter, r *http.Request) (secrets.Input, bool) {
	var in secrets.Input
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, errInvalidJSON)
		return in, false
	}
	return in, true
}

func writeSecretError(w http.ResponseWriter, logger *slog.Logger, op string, err error) {
	switch {
	case errors.Is(err, secrets.ErrNoKey):
		writeError(w, http.StatusConflict, errSecretsKeyMissing)
	case errors.Is(err, secrets.ErrInvalid):
		writeError(w, http.StatusBadRequest, errSecretInvalid, errParams{"reason": strings.TrimPrefix(err.Error(), secrets.ErrInvalid.Error()+": ")})
	case errors.Is(err, secrets.ErrNotFound):
		writeError(w, http.StatusNotFound, errSecretNotFound)
	default:
		logger.Error("secret "+op+" failed", "err", err)
		writeError(w, http.StatusInternalServerError, errInternal)
	}
}

// mcpSecretsAdapter implements mcp.SecretStore on internal/secrets.
//
// Run is ssh_with_secret.
func (a mcpSecretsAdapter) Run(ctx context.Context, claimsJSON string, r mcp.SSHRun) (mcp.SSHResult, error) {
	res, err := a.svc.Run(ctx, claimsJSON, secrets.SSHRequest{Secret: r.Secret, Host: r.Host, Command: r.Command, Timeout: time.Duration(r.TimeoutSeconds) * time.Second})
	if err != nil {
		return mcp.SSHResult{}, err // caller-facing, never carries the key
	}
	return mcp.SSHResult{Host: res.Host, ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr, Truncated: res.Truncated,
		TimedOut: res.TimedOut, DurationMS: res.DurationMS, HostKey: res.HostKey, HostKeyRecorded: res.HostKeyRecorded}, nil
}

type mcpSecretsAdapter struct {
	svc    *secrets.Service
	logger *slog.Logger
}

func (a mcpSecretsAdapter) List(ctx context.Context, claimsJSON string) ([]mcp.SecretInfo, error) {
	list, err := a.svc.List(ctx, claimsJSON)
	if err != nil {
		a.logger.Error("list_secrets failed", "err", err)
		return nil, errors.New("internal error while listing the secrets")
	}
	out := make([]mcp.SecretInfo, len(list))
	for i, s := range list {
		out[i] = mcp.SecretInfo{Name: s.Name, Description: s.Description, InjectKind: s.InjectKind, InjectName: s.InjectName, InjectFormat: s.InjectFormat, AllowedHosts: s.AllowedHosts, HostKeys: s.HostKeys}
	}
	return out, nil
}

func (a mcpSecretsAdapter) Call(ctx context.Context, claimsJSON string, c mcp.SecretCall) (mcp.SecretResponse, error) {
	resp, err := a.svc.Call(ctx, claimsJSON, secrets.Request{Secret: c.Secret, Method: c.Method, URL: c.URL, Headers: c.Headers, Body: c.Body})
	if err != nil {
		return mcp.SecretResponse{}, err // secrets' errors are caller-facing and never carry the value
	}
	return mcp.SecretResponse{Status: resp.Status, Headers: resp.Headers, Body: resp.Body, Bytes: resp.Bytes, Truncated: resp.Truncated, Binary: resp.Binary}, nil
}
