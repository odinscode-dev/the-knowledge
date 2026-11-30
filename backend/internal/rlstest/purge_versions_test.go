package rlstest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// fakeEmbedder answers /embed with a fixed-length vector per input, so
// ingest.Service.Update can run against the real database without a model.
func fakeEmbedder(t *testing.T) *embed.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		out := make([][]float32, len(req.Inputs))
		for i := range out {
			out[i] = make([]float32, 1024)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return embed.New(srv.URL, 1024)
}

func versionNumbers(t *testing.T, docID string) []int {
	t.Helper()
	rows, err := adminDB.Pool().Query(ctx(), `select version_number from public.document_versions where document_id = $1::uuid order by version_number`, docID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func intp(n int) *int { return &n }

// TestPurgeVersions: archived versions can be removed on purpose
// (admin/supervisor only, audited, chunk snapshots included), the live document
// stays, and a purged version number is never handed out again.
func TestPurgeVersions(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	owner := newUser(t, "user1")
	doc := newDocument(t, "Doc", owner, true, reservedDeptID(t, "public"))
	svc := ingest.New(testDB, fakeEmbedder(t), nil, nil, nil, slog.Default(), 1000, 100, 800)

	update := func(text string) {
		t.Helper()
		if _, err := svc.Update(ctx(), claims(owner), doc, ingest.Meta{Title: "Doc"}, text, []string{text}); err != nil {
			t.Fatalf("update %q: %v", text, err)
		}
	}
	update("zz-one")
	update("zz-two")
	update("zz-three")
	update("zz-four")
	if got := versionNumbers(t, doc); !slices.Equal(got, []int{1, 2, 3, 4}) {
		t.Fatalf("versions after four edits = %v", got)
	}

	t.Run("the creator may edit but not purge", func(t *testing.T) {
		if _, err := svc.PurgeVersions(context.Background(), claims(owner), doc, nil, nil); !errors.Is(err, ingest.ErrPurgeForbidden) {
			t.Fatalf("err = %v, want ErrPurgeForbidden", err)
		}
		if got := versionNumbers(t, doc); len(got) != 4 {
			t.Fatalf("versions changed: %v", got)
		}
	})

	t.Run("a document nobody can see is not found", func(t *testing.T) {
		if _, err := svc.PurgeVersions(ctx(), claims(admin), "00000000-0000-4000-8000-000000000000", nil, nil); !errors.Is(err, ingest.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("one version goes, with its chunk snapshot", func(t *testing.T) {
		var versionID string
		if err := adminDB.Pool().QueryRow(ctx(), `select id::text from public.document_versions where document_id = $1::uuid and version_number = 2`, doc).Scan(&versionID); err != nil {
			t.Fatal(err)
		}
		n, err := svc.PurgeVersions(ctx(), claims(admin), doc, intp(2), intp(2))
		if err != nil || n != 1 {
			t.Fatalf("purge = %d, %v", n, err)
		}
		if got := versionNumbers(t, doc); !slices.Equal(got, []int{1, 3, 4}) {
			t.Fatalf("versions = %v", got)
		}
		var snapshots int
		if err := adminDB.Pool().QueryRow(ctx(), `select count(*) from public.document_version_chunks where version_id = $1::uuid`, versionID).Scan(&snapshots); err != nil || snapshots != 0 {
			t.Fatalf("chunk snapshots left: %d, %v", snapshots, err)
		}
	})

	t.Run("the change view does not present the live document as the state after a purged version", func(t *testing.T) {
		// Version 1 was superseded by the edit that archived it; the state after
		// that edit was version 2, now gone — not the live document.
		if _, err := svc.ChangeOf(ctx(), claims(admin), doc, "update", time.Time{}, 1); !errors.Is(err, ingest.ErrNoChangeRecorded) {
			t.Errorf("err = %v, want ErrNoChangeRecorded", err)
		}
		// The newest archived version is still followed by the live document.
		c, err := svc.ChangeOf(ctx(), claims(admin), doc, "update", time.Time{}, 4)
		if err != nil || !c.AfterIsCurrent {
			t.Errorf("change = %+v, err = %v", c, err)
		}
	})

	t.Run("up to a number", func(t *testing.T) {
		n, err := svc.PurgeVersions(ctx(), claims(admin), doc, nil, intp(3))
		if err != nil || n != 2 {
			t.Fatalf("purge = %d, %v", n, err)
		}
		if got := versionNumbers(t, doc); !slices.Equal(got, []int{4}) {
			t.Fatalf("versions = %v", got)
		}
	})

	t.Run("all of them, the live document stays and numbers are not reused", func(t *testing.T) {
		n, err := svc.PurgeVersions(ctx(), claims(admin), doc, nil, nil)
		if err != nil || n != 1 {
			t.Fatalf("purge = %d, %v", n, err)
		}
		if got := versionNumbers(t, doc); len(got) != 0 {
			t.Fatalf("versions = %v", got)
		}
		var title, text string
		if err := adminDB.Pool().QueryRow(ctx(), `select title, text from public.documents where id = $1::uuid`, doc).Scan(&title, &text); err != nil || title != "Doc" || text != "zz-four" {
			t.Fatalf("live document changed: %q %q %v", title, text, err)
		}
		update("zz-five")
		if got := versionNumbers(t, doc); !slices.Equal(got, []int{5}) {
			t.Fatalf("next archived version = %v, want [5]: a purged number was reused", got)
		}
	})

	t.Run("nothing to purge is not an error", func(t *testing.T) {
		fresh := newDocument(t, "Fresh", owner, true, reservedDeptID(t, "public"))
		if n, err := svc.PurgeVersions(ctx(), claims(admin), fresh, nil, nil); err != nil || n != 0 {
			t.Fatalf("purge = %d, %v", n, err)
		}
	})

	t.Run("the audit trail names the numbers, never the text", func(t *testing.T) {
		rows, err := adminDB.Pool().Query(ctx(), `select detail::text from audit.event where target_id = $1::uuid and action = 'purge_versions' order by occurred_at`, doc)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var details []string
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err != nil {
				t.Fatal(err)
			}
			details = append(details, d)
		}
		if len(details) != 3 {
			t.Fatalf("audit rows = %d (%v), want 3", len(details), details)
		}
		for _, d := range details {
			for _, secret := range []string{"zz-"} {
				if strings.Contains(d, secret) {
					t.Errorf("audit detail %s contains version text %q", d, secret)
				}
			}
		}
	})
}
