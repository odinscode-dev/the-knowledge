// Package gitdocs mirrors documentation files of repositories on the own Forgejo into
// The Knowledge. A push webhook says which files changed on the default
// branch; files that match the configured patterns (README.md and decision records
// by default) are fetched through the Forgejo API and stored as documents in one
// department, owned by the oldest admin. A removed file moves its document into the
// trash. The documents are read-only in TK (migration 0062): the repository is the
// source, the sync the only writer.
package gitdocs

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// DefaultPaths are the files mirrored when KS_GITDOCS_PATHS is not set.
const DefaultPaths = "README.md,docs/adr/*.md,doc/adr/*.md,adr/*.md"

const (
	maxFileBytes    = 1 << 20
	maxFilesPerSync = 200
	maxWebhookBody  = 5 << 20
	syncTimeout     = 5 * time.Minute
)

// Config is the deployment's setup (KS_FORGEJO_URL, KS_FORGEJO_TOKEN,
// KS_GITDOCS_SECRET, KS_GITDOCS_DEPARTMENT, KS_GITDOCS_PATHS).
type Config struct {
	ForgejoURL string
	Token      string
	Secret     string
	Department string
	Paths      string
	CAFile     string
}

// Syncer receives webhooks and mirrors files.
type Syncer struct {
	cfg      Config
	patterns []string
	db       *db.DB
	ingest   *ingest.Service
	signer   *auth.Signer
	client   *http.Client
	logger   *slog.Logger
}

// New builds a Syncer; Enabled tells whether it is configured.
func New(cfg Config, database *db.DB, ingestSvc *ingest.Service, signer *auth.Signer, logger *slog.Logger) (*Syncer, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read KS_OUTBOUND_CA_FILE: %w", err)
		}
		pool.AppendCertsFromPEM(pem)
	}
	paths := cfg.Paths
	if strings.TrimSpace(paths) == "" {
		paths = DefaultPaths
	}
	var patterns []string
	for _, p := range strings.Split(paths, ",") {
		if p = strings.Trim(strings.TrimSpace(p), "/"); p != "" {
			if _, err := path.Match(p, ""); err != nil {
				return nil, fmt.Errorf("KS_GITDOCS_PATHS: bad pattern %q", p)
			}
			patterns = append(patterns, p)
		}
	}
	cfg.ForgejoURL = strings.TrimRight(strings.TrimSpace(cfg.ForgejoURL), "/")
	return &Syncer{
		cfg: cfg, patterns: patterns, db: database, ingest: ingestSvc, signer: signer, logger: logger,
		client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}},
	}, nil
}

// SetClient replaces the HTTP client (tests).
func (s *Syncer) SetClient(c *http.Client) { s.client = c }

// Enabled reports whether everything needed is configured.
func (s *Syncer) Enabled() bool {
	return s.cfg.ForgejoURL != "" && s.cfg.Token != "" && s.cfg.Secret != "" && s.cfg.Department != ""
}

// Matches reports whether a repository path is mirrored.
func (s *Syncer) Matches(p string) bool {
	for _, pat := range s.patterns {
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
	}
	return false
}

// push is the part of a Forgejo push payload the sync reads.
type push struct {
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Repository struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	} `json:"repository"`
	Commits []struct {
		Added    []string `json:"added"`
		Modified []string `json:"modified"`
		Removed  []string `json:"removed"`
	} `json:"commits"`
}

// Handler answers POST /api/v1/hooks/forgejo. The signature (X-Forgejo-Signature or
// X-Gitea-Signature: HMAC-SHA256 of the body with KS_GITDOCS_SECRET, hex) is checked
// first; the sync runs after the answer, so Forgejo is not kept waiting.
func (s *Syncer) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.Enabled() {
			http.Error(w, "repository mirroring is not configured", http.StatusServiceUnavailable)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody))
		if err != nil {
			http.Error(w, "unreadable body", http.StatusBadRequest)
			return
		}
		sig := r.Header.Get("X-Forgejo-Signature")
		if sig == "" {
			sig = r.Header.Get("X-Gitea-Signature")
		}
		if !validSignature(s.cfg.Secret, body, sig) {
			http.Error(w, "bad signature", http.StatusUnauthorized)
			return
		}
		event := r.Header.Get("X-Forgejo-Event")
		if event == "" {
			event = r.Header.Get("X-Gitea-Event")
		}
		if event != "push" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var p push
		if err := json.Unmarshal(body, &p); err != nil || p.Repository.FullName == "" {
			http.Error(w, "not a push payload", http.StatusBadRequest)
			return
		}
		if p.Ref != "refs/heads/"+p.Repository.DefaultBranch {
			w.WriteHeader(http.StatusNoContent) // another branch: only the default one is mirrored
			return
		}
		w.WriteHeader(http.StatusAccepted)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
			defer cancel()
			if n, err := s.SyncPush(ctx, p); err != nil {
				s.logger.Error("repository mirror failed", "repository", p.Repository.FullName, "err", err)
			} else if n > 0 {
				s.logger.Info("repository mirrored", "repository", p.Repository.FullName, "files", n)
			}
		}()
	}
}

func validSignature(secret string, body []byte, sig string) bool {
	sig = strings.TrimPrefix(strings.TrimSpace(sig), "sha256=")
	want, err := hex.DecodeString(sig)
	if err != nil || len(want) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), want)
}

// SyncPush mirrors what a push changed; a push without commits (Forgejo's "test
// delivery") mirrors every matching file once. It returns how many files it handled.
func (s *Syncer) SyncPush(ctx context.Context, p push) (int, error) {
	repo, sha := p.Repository.FullName, p.After
	changed, removed := map[string]bool{}, map[string]bool{}
	for _, c := range p.Commits {
		for _, f := range append(append([]string{}, c.Added...), c.Modified...) {
			changed[f], removed[f] = true, false
		}
		for _, f := range c.Removed {
			removed[f], changed[f] = true, false
		}
	}
	if len(p.Commits) == 0 {
		files, err := s.listMatching(ctx, repo, sha)
		if err != nil {
			return 0, err
		}
		for _, f := range files {
			changed[f] = true
		}
	}
	claims, err := s.ownerClaims(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for f, yes := range changed {
		if !yes || !s.Matches(f) || n >= maxFilesPerSync {
			continue
		}
		n++
		if err := s.syncFile(ctx, claims, repo, f, sha); err != nil {
			s.logger.Warn("repository mirror: file skipped", "repository", repo, "path", f, "err", err)
		}
	}
	for f, yes := range removed {
		if !yes || !s.Matches(f) {
			continue
		}
		n++
		if err := s.removeFile(ctx, claims, repo, f); err != nil {
			s.logger.Warn("repository mirror: removal skipped", "repository", repo, "path", f, "err", err)
		}
	}
	return n, nil
}

// syncFile fetches one file and creates or updates its document.
func (s *Syncer) syncFile(ctx context.Context, claims, repo, file, sha string) error {
	text, found, err := s.fetch(ctx, repo, file, sha)
	if err != nil {
		return err
	}
	if !found {
		return s.removeFile(ctx, claims, repo, file)
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	title := repo + ": " + file
	contentType := "text/markdown"
	meta := ingest.Meta{
		Title: title, ContentType: &contentType, Departments: []string{s.cfg.Department},
		GraphEntities:           []graph.RawEntity{{ID: "repo", Name: repo, Type: "repository"}},
		GraphRelations:          []graph.RawRelation{{From: graph.SelfLocalID, To: "repo", Type: "documents"}},
		GraphExtractionProvided: true,
	}
	docID, err := s.documentFor(ctx, repo, file)
	if err != nil {
		return err
	}
	if docID == "" {
		res, err := s.ingest.Ingest(ctx, claims, meta, text, nil, nil)
		if err != nil {
			return err
		}
		docID = res.DocumentID
	} else {
		meta.SourceSync = true
		if _, err := s.ingest.Update(ctx, claims, docID, meta, text, nil); err != nil {
			return err
		}
	}
	_, err = s.db.Pool().Exec(ctx, `select knowledge.record_document_source($1::uuid, $2, $3, $4)`, docID, repo, file, sha)
	return err
}

// removeFile moves the document of a removed file into the trash.
func (s *Syncer) removeFile(ctx context.Context, claims, repo, file string) error {
	docID, err := s.documentFor(ctx, repo, file)
	if err != nil || docID == "" {
		return err
	}
	err = s.ingest.TrashSynced(ctx, claims, docID)
	if errors.Is(err, ingest.ErrNotFound) {
		return nil // already in the trash
	}
	return err
}

func (s *Syncer) documentFor(ctx context.Context, repo, file string) (string, error) {
	var id string
	err := s.db.Pool().QueryRow(ctx, `select document_id::text from public.document_sources where repository = $1 and path = $2`, repo, file).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// ownerClaims mints the oldest admin's claims, as the seeding does.
func (s *Syncer) ownerClaims(ctx context.Context) (string, error) {
	var adminID string
	err := s.db.Pool().QueryRow(ctx, `select p.user_id from public.profiles p where p.role = 'admin' order by p.created_at asc limit 1`).Scan(&adminID)
	if err != nil {
		return "", fmt.Errorf("no admin to own mirrored documents: %w", err)
	}
	_, claims, err := s.signer.MintWithClaims(adminID, map[string]any{auth.ClaimChannel: "system"})
	return claims, err
}

func (s *Syncer) get(ctx context.Context, apiPath string, query url.Values) (*http.Response, error) {
	u := s.cfg.ForgejoURL + "/api/v1/" + apiPath
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "token "+s.cfg.Token)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("forgejo: %s", strings.ReplaceAll(err.Error(), s.cfg.Token, "[token]"))
	}
	return resp, nil
}

func repoPath(repo string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return url.PathEscape(owner) + "/" + url.PathEscape(name)
}

func filePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// fetch reads one file at sha; found is false when it does not exist there.
func (s *Syncer) fetch(ctx context.Context, repo, file, sha string) (string, bool, error) {
	q := url.Values{}
	if sha != "" {
		q.Set("ref", sha)
	}
	resp, err := s.get(ctx, "repos/"+repoPath(repo)+"/raw/"+filePath(file), q)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("forgejo answered %d for %s", resp.StatusCode, file)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxFileBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(raw) > maxFileBytes {
		return "", false, fmt.Errorf("%s is over %d bytes", file, maxFileBytes)
	}
	if !utf8.Valid(raw) {
		return "", false, fmt.Errorf("%s is not UTF-8 text", file)
	}
	return string(raw), true, nil
}

// listMatching lists the repository's files that match the patterns: each pattern's
// directory is listed once.
func (s *Syncer) listMatching(ctx context.Context, repo, sha string) ([]string, error) {
	dirs := map[string]bool{}
	for _, pat := range s.patterns {
		dirs[path.Dir(pat)] = true
	}
	var out []string
	for dir := range dirs {
		q := url.Values{}
		if sha != "" {
			q.Set("ref", sha)
		}
		apiPath := "repos/" + repoPath(repo) + "/contents"
		if dir != "." {
			apiPath += "/" + filePath(dir)
		}
		resp, err := s.get(ctx, apiPath, q)
		if err != nil {
			return nil, err
		}
		var entries []struct {
			Type string `json:"type"`
			Path string `json:"path"`
		}
		if resp.StatusCode == http.StatusOK {
			err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&entries)
		}
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("forgejo: listing %s: %w", dir, err)
		}
		for _, e := range entries {
			if e.Type == "file" && s.Matches(e.Path) {
				out = append(out, e.Path)
			}
		}
	}
	return out, nil
}
