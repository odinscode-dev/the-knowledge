package rlstest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/gitdocs"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// TestGitDocs_MirrorAndReadOnly: a signed test delivery mirrors every matching
// file of a repository; the documents are read-only for everyone (MCP and REST); a push
// that changes a file updates its document, one that removes it trashes it; a bad
// signature and another branch change nothing.
func TestGitDocs_MirrorAndReadOnly(t *testing.T) {
	requireDB(t)
	call, svc := apiFor(t)
	admin := newUser(t, "admin")
	dept := newDepartment(t, "Mirror "+randSuffix(), "approved", "")
	repo := "example-org/mirror-" + strings.ToLower(randSuffix())

	var mu sync.Mutex
	files := map[string]string{
		"README.md":                 "# Mirror\n\nWhat this repository is.",
		"docs/adr/0001-postgres.md": "# ADR 1\n\nWe use Postgres.",
		"docs/notes.md":             "not mirrored",
	}
	forgejo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token fj-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		prefix := "/api/v1/repos/" + repo
		switch {
		case strings.HasPrefix(r.URL.Path, prefix+"/raw/"):
			f := strings.TrimPrefix(r.URL.Path, prefix+"/raw/")
			if c, ok := files[f]; ok {
				fmt.Fprint(w, c)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case strings.HasPrefix(r.URL.Path, prefix+"/contents"):
			dir := strings.Trim(strings.TrimPrefix(r.URL.Path, prefix+"/contents"), "/")
			var entries []map[string]string
			for f := range files {
				d := "."
				if i := strings.LastIndex(f, "/"); i >= 0 {
					d = f[:i]
				}
				if d == dir || (dir == "" && d == ".") {
					entries = append(entries, map[string]string{"type": "file", "path": f})
				}
			}
			if entries == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(entries)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer forgejo.Close()

	signer := auth.NewSigner("test-secret-test-secret-test-secret", "test", time.Hour)
	syncer, err := gitdocs.New(gitdocs.Config{ForgejoURL: forgejo.URL, Token: "fj-token", Secret: "hook-secret", Department: dept}, testDB, svc, signer, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	_ = admin
	hook := func(secret, branch string, commits any) int {
		body, _ := json.Marshal(map[string]any{
			"ref": "refs/heads/" + branch, "after": "abc123",
			"repository": map[string]any{"full_name": repo, "default_branch": "main"},
			"commits":    commits,
		})
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/forgejo", strings.NewReader(string(body)))
		req.Header.Set("X-Forgejo-Event", "push")
		req.Header.Set("X-Forgejo-Signature", hex.EncodeToString(mac.Sum(nil)))
		rec := httptest.NewRecorder()
		syncer.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	docOf := func(path string) (id, text string, trashed bool) {
		_ = adminDB.Pool().QueryRow(ctx(), `
			select d.id::text, d.text, d.deleted_at is not null from public.document_sources s
			join public.documents d on d.id = s.document_id where s.repository = $1 and s.path = $2
		`, repo, path).Scan(&id, &text, &trashed)
		return
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 100; i++ {
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
	}

	if code := hook("wrong", "main", []any{}); code != http.StatusUnauthorized {
		t.Errorf("bad signature = %d", code)
	}
	if code := hook("hook-secret", "feature", []any{}); code != http.StatusNoContent {
		t.Errorf("another branch = %d", code)
	}
	if code := hook("hook-secret", "main", []any{}); code != http.StatusAccepted {
		t.Fatalf("test delivery = %d", code)
	}
	waitFor("the full mirror", func() bool {
		a, _, _ := docOf("README.md")
		b, _, _ := docOf("docs/adr/0001-postgres.md")
		return a != "" && b != ""
	})
	readme, text, _ := docOf("README.md")
	if !strings.Contains(text, "What this repository is.") {
		t.Errorf("README text: %q", text)
	}
	if notes, _, _ := docOf("docs/notes.md"); notes != "" {
		t.Error("a file outside the patterns must not be mirrored")
	}

	// Read-only for everyone, even an admin, through MCP and REST.
	preflight := map[string]any{"user_confirmed": true, "sources_fully_extracted": true, "chunking_reviewed": true}
	if text, _, isErr := mcpTool(t, call, admin, "update_knowledge", map[string]any{
		"document_id": readme, "title": "Anders", "chunks": []string{"Anders."}, "entities": []any{}, "relations": []any{}, "preflight": preflight,
	}); !isErr || !strings.Contains(text, "read-only") {
		t.Errorf("update of a mirrored document: %v %q", isErr, text)
	}
	if text, _, isErr := mcpTool(t, call, admin, "delete_knowledge", map[string]any{"document_id": readme}); !isErr || !strings.Contains(text, "read-only") {
		t.Errorf("delete of a mirrored document: %v %q", isErr, text)
	}
	if rec := call(admin, http.MethodDelete, "/api/v1/documents/"+readme, ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "document_read_only") {
		t.Errorf("REST delete = %d %s", rec.Code, rec.Body)
	}

	// A push changing the README updates it; one removing the ADR trashes it.
	mu.Lock()
	files["README.md"] = "# Mirror\n\nNow with more detail."
	mu.Unlock()
	hook("hook-secret", "main", []any{map[string]any{"modified": []string{"README.md"}}})
	waitFor("the update", func() bool { _, text, _ := docOf("README.md"); return strings.Contains(text, "more detail") })
	mu.Lock()
	delete(files, "docs/adr/0001-postgres.md")
	mu.Unlock()
	hook("hook-secret", "main", []any{map[string]any{"removed": []string{"docs/adr/0001-postgres.md"}}})
	waitFor("the removal", func() bool { _, _, trashed := docOf("docs/adr/0001-postgres.md"); return trashed })

	// The trashed mirror can be purged (the retention job does that too).
	adr, _, _ := docOf("docs/adr/0001-postgres.md")
	if err := svc.PurgeTrashed(ctx(), claims(admin), adr); err != nil && err != ingest.ErrNotFound {
		t.Errorf("purging a trashed mirror: %v", err)
	}
}
