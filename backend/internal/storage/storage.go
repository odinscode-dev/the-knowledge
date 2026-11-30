// Package storage is a thin client for Supabase Storage (storage-api), used to
// persist the original bytes of an uploaded document alongside its extracted,
// searchable text (see internal/ingest). The backend is the ONLY caller — it
// authenticates with a service_role token minted from the shared JWT_SECRET,
// the same signing mechanism GoTrue itself uses; storage-api validates the
// signature, not who issued it. That token never leaves this process.
//
// Who may READ a file back is decided once, by the existing documents RLS
// (migration 0001) — a lookup under the caller's own RLS context, identical to
// the search/ingest pattern — not by storage.objects policies. service_role
// has BYPASSRLS on the Supabase Postgres image, so no bucket-level policy is
// defined at all: one authorization surface, not two that could drift apart.
package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
)

// ErrNotFound means the object does not exist in the bucket.
var ErrNotFound = errors.New("object not found")

// DocumentsBucket is the single bucket documents' original files live in (see
// migrations/0002_document_files.sql, which creates it).
const DocumentsBucket = "documents"

// Client talks to storage-api's object endpoints for one fixed bucket.
type Client struct {
	baseURL string
	bucket  string
	token   string
	http    *http.Client
}

// New builds a Client and mints its service_role token once. secret is the
// shared Supabase JWT_SECRET (config.Config.JWTSecret) — the same secret
// storage-api is configured with (AUTH_JWT_SECRET in docker-compose.yml).
func New(baseURL, bucket, secret, issuer string) (*Client, error) {
	token, err := auth.MintServiceRoleToken(secret, issuer)
	if err != nil {
		return nil, fmt.Errorf("mint service_role token: %w", err)
	}
	return &Client{
		baseURL: baseURL,
		bucket:  bucket,
		token:   token,
		http:    &http.Client{Timeout: 60 * time.Second},
	}, nil
}

// Put uploads data at path, creating or overwriting it (x-upsert: true — an
// ingest retry with the same document id must not fail on a leftover blob).
func (c *Client) Put(ctx context.Context, path, contentType string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.objectURL(path), bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("build upload request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("x-upsert", "true")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("upload object: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("storage upload status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return nil
}

// Get downloads the object at path. The caller must close the returned
// ReadCloser. Returns ErrNotFound if the object does not exist.
func (c *Client) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.objectURL(path), nil)
	if err != nil {
		return nil, fmt.Errorf("build download request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download object: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("storage download status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return resp.Body, nil
}

// Delete removes the object at path. Deleting a path that does not exist is
// NOT an error — storage-api answers 200 either way — so callers (e.g.
// ingest.Service.Delete, cleaning up a document's file after the DB row is
// gone) don't need to special-case a missing preview file.
func (c *Client) Delete(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.objectURL(path), nil)
	if err != nil {
		return fmt.Errorf("build delete request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("delete object: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("storage delete status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	return nil
}

func (c *Client) objectURL(path string) string {
	return c.baseURL + "/object/" + c.bucket + "/" + url.PathEscape(path)
}
