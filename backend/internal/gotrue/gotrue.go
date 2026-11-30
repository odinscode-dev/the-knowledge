// Package gotrue is a thin client for the Supabase Auth (GoTrue) service, used
// for the human web session login: exchange email/password for a Supabase
// session (access token) via the password grant. GoTrue signs the token with
// the same JWT_SECRET the backend verifies with, so no key exchange is needed.
package gotrue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ErrInvalidCredentials means GoTrue rejected the email/password.
var ErrInvalidCredentials = errors.New("invalid credentials")

// ErrInvalidRefreshToken means GoTrue rejected the refresh token — expired,
// already used (GoTrue rotates and single-uses them), or revoked at logout.
var ErrInvalidRefreshToken = errors.New("invalid refresh token")

// ErrUserExists means GoTrue already has a user with that email.
var ErrUserExists = errors.New("a user with this email already exists")

// ErrUserNotFound means GoTrue has no user with that id.
var ErrUserNotFound = errors.New("no such user")

// ErrWeakPassword means GoTrue rejected a password as too weak (its own
// minimum length, currently 6). Wraps gotrueErrorMessage so the caller can
// surface GoTrue's own explanation instead of a generic one.
type ErrWeakPassword struct{ Message string }

func (e ErrWeakPassword) Error() string { return e.Message }

// Session is the subset of a GoTrue token response the backend needs.
type Session struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	User         struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	} `json:"user"`
}

// Client talks to a GoTrue instance.
type Client struct {
	url  string
	http *http.Client
}

// New builds a Client for the GoTrue base URL (e.g. http://auth:9999).
func New(url string) *Client {
	return &Client{url: url, http: &http.Client{Timeout: 15 * time.Second}}
}

// PasswordGrant exchanges email + password for a session. A 400 from GoTrue
// (bad credentials) maps to ErrInvalidCredentials.
func (c *Client) PasswordGrant(ctx context.Context, email, password string) (*Session, error) {
	body, err := json.Marshal(map[string]string{"email": email, "password": password})
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.url+"/token?grant_type=password", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call gotrue: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrInvalidCredentials
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("gotrue status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}

	var session Session
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if session.AccessToken == "" {
		return nil, errors.New("gotrue returned no access token")
	}
	return &session, nil
}

// RefreshToken exchanges a refresh token for a new session. GoTrue rotates
// refresh tokens on every use — the returned Session carries a NEW refresh
// token, and the one presented here is revoked in auth.refresh_tokens — so
// the caller must store the new one, not reuse the old. A 400/401 (expired,
// already used outside GoTrue's reuse-interval grace window, or revoked at
// logout) maps to ErrInvalidRefreshToken. GoTrue's own
// GOTRUE_SECURITY_REFRESH_TOKEN_REUSE_INTERVAL controls how long a just-
// rotated token still resolves (idempotently, for retried requests) instead
// of hard-failing; that policy lives in GoTrue, not here.
func (c *Client) RefreshToken(ctx context.Context, refreshToken string) (*Session, error) {
	body, err := json.Marshal(map[string]string{"refresh_token": refreshToken})
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.url+"/token?grant_type=refresh_token", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call gotrue: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrInvalidRefreshToken
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("gotrue status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}

	var session Session
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if session.AccessToken == "" || session.RefreshToken == "" {
		return nil, errors.New("gotrue returned an incomplete session")
	}
	return &session, nil
}

// AdminCreateUser creates a new GoTrue user with a password, pre-confirmed
// (email_confirm: true) so an admin-provisioned internal account can log in
// immediately — this is account provisioning, not a self-service signup flow
// with an email confirmation step. serviceRoleToken authenticates the call
// (auth.MintServiceRoleToken); GoTrue's admin API requires role=service_role.
// Returns the new user's id. A 422/409 (email already registered) maps to
// ErrUserExists.
func (c *Client) AdminCreateUser(ctx context.Context, serviceRoleToken, email, password string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"email":         email,
		"password":      password,
		"email_confirm": true,
	})
	if err != nil {
		return "", fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/admin/users", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+serviceRoleToken)

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("call gotrue admin: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnprocessableEntity || resp.StatusCode == http.StatusConflict {
		return "", ErrUserExists
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("gotrue admin status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}

	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		return "", fmt.Errorf("decode: %w", err)
	}
	if created.ID == "" {
		return "", errors.New("gotrue admin returned no user id")
	}
	return created.ID, nil
}

// AdminDeleteUser hard-deletes a GoTrue user (no should_soft_delete flag, so
// the auth.users row is actually removed, not just marked). That cascades to
// public.profiles and public.memberships (both ON DELETE CASCADE) and sets
// public.documents.owner_user_id to NULL for anything they owned (migration
// 0010, ON DELETE SET NULL) — the account disappears, its documents do not.
// serviceRoleToken authenticates the call, same as AdminCreateUser.
func (c *Client) AdminDeleteUser(ctx context.Context, serviceRoleToken, userID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.url+"/admin/users/"+userID, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+serviceRoleToken)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call gotrue admin: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrUserNotFound
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("gotrue admin status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return nil
}

// AdminSetPassword sets userID's password directly, without knowing the old
// one — an admin-triggered generic reset (internal/httpapi's
// usersResetPasswordHandler), never a self-service change. serviceRoleToken
// authenticates the call, same as AdminCreateUser/AdminDeleteUser.
func (c *Client) AdminSetPassword(ctx context.Context, serviceRoleToken, userID, newPassword string) error {
	body, err := json.Marshal(map[string]string{"password": newPassword})
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.url+"/admin/users/"+userID, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+serviceRoleToken)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call gotrue admin: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrUserNotFound
	}
	if resp.StatusCode == http.StatusUnprocessableEntity {
		return weakPasswordError(resp.Body)
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("gotrue admin status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return nil
}

// UpdateOwnPassword changes the SIGNED-IN caller's own password — GoTrue's
// self-service `PUT /user`, authenticated with their own access token (never
// the service role — this is deliberately scoped to "whoever holds this
// session", not an admin capability).
func (c *Client) UpdateOwnPassword(ctx context.Context, accessToken, newPassword string) error {
	body, err := json.Marshal(map[string]string{"password": newPassword})
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.url+"/user", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call gotrue: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnprocessableEntity {
		return weakPasswordError(resp.Body)
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("gotrue status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return nil
}

// weakPasswordError decodes GoTrue's 422 weak-password body into
// ErrWeakPassword, falling back to a generic message if the shape is
// unexpected.
func weakPasswordError(body io.Reader) error {
	var decoded struct {
		Message string `json:"msg"`
	}
	if err := json.NewDecoder(body).Decode(&decoded); err != nil || decoded.Message == "" {
		return ErrWeakPassword{Message: "password does not meet the minimum requirements"}
	}
	return ErrWeakPassword{Message: decoded.Message}
}

// Logout revokes the session's refresh token. Best-effort: the caller clears the
// cookie regardless, so a failure here is not fatal.
func (c *Client) Logout(ctx context.Context, accessToken string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/logout", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

// LogoutLocal revokes only the session the access token belongs to (scope=local),
// leaving the user's other sessions alone. Best-effort like Logout.
func (c *Client) LogoutLocal(ctx context.Context, accessToken string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/logout?scope=local", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

// RevokeAllSessions ends every session of the user the access token belongs to
// (scope=global): all their refresh tokens are revoked, so no browser can renew
// its session. GoTrue offers no admin route for this, so the caller presents a
// token for the account itself. Unlike Logout the outcome matters here, so a
// non-success status is an error.
func (c *Client) RevokeAllSessions(ctx context.Context, accessToken string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/logout?scope=global", nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call gotrue: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("gotrue logout status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return nil
}
