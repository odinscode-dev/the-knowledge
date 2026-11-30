package rlstest

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
)

// qualityRecorder is the search quality writer of a test handler, stopped when the test ends.
func qualityRecorder(t *testing.T) *searchstats.QualityRecorder {
	t.Helper()
	r := searchstats.NewQualityRecorder(testDB, slog.Default())
	t.Cleanup(r.Close)
	return r
}

func resetSearchQuality(t *testing.T) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(), `delete from auth_admin.search_quality`); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

// TestSearchQuality_OneRowPerSearch: a search over the web API leaves exactly one row
// with the term, the channel, the hits and the best hit; a bare id lookup leaves none, and the
// table has no column that could name who searched.
func TestSearchQuality_OneRowPerSearch(t *testing.T) {
	requireDB(t)
	resetSearchQuality(t)

	const secret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(secret, "test", time.Hour)
	cfg := config.Load()
	cfg.JWTSecret = secret
	cfg.JWTIssuer = "test"
	cfg.BackupDir = t.TempDir()
	stub := stubEmbeddingServer(t)
	quality := searchstats.NewQualityRecorder(testDB, slog.Default())
	t.Cleanup(quality.Close)
	handler := httpapi.New(cfg, slog.Default(), testDB, auth.NewAuthenticator(testDB, signer),
		ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800),
		search.New(testDB, stub, slog.Default(), 4, 50), nil, nil, nil, quality).Handler

	user := newUser(t, "user1")
	doc := newDocument(t, "quality: Wurzelfäule", user, true, reservedDeptID(t, "public"))
	seedChunkText(t, doc, 0, "Wurzelfäule entsteht bei Staunässe im Substrat")
	token, _, err := signer.MintWithClaims(user, nil)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	searchFor := func(query string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/search", strings.NewReader(`{"query":"`+query+`"}`))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("search %q: %d %s", query, rec.Code, rec.Body.String())
		}
	}
	searchFor("  Wurzelfäule ")
	searchFor(doc)
	quality.Close() // everything queued is written

	rows, err := adminDB.Pool().Query(ctx(), `
		select term, channel, hits, best_distance, full_text, coalesce(top_document_id::text, '')
		from auth_admin.search_quality`)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Term, Channel string
		Hits          int
		Distance      *float64
		FullText      bool
		Top           string
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d rows, want exactly 1 (the id lookup is no search): %+v", len(got), got)
	}
	// The database is shared with the other tests, whose chunks the vector arm may also return;
	// the full-text arm finds this one. QualityOf's own test pins the exact numbers.
	if r := got[0]; r.Term != "wurzelfäule" || r.Channel != "web" || r.Hits < 1 || !r.FullText || r.Top == "" {
		t.Errorf("row = %+v, want term wurzelfäule, channel web, a hit, full text and a top document", r)
	}

	var columns []string
	if err := adminDB.Pool().QueryRow(ctx(), `
		select array_agg(column_name::text order by column_name::text) from information_schema.columns
		where table_schema = 'auth_admin' and table_name = 'search_quality'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if want := []string{"best_distance", "channel", "day", "full_text", "hits", "id", "term", "top_document_id"}; !slices.Equal(columns, want) {
		t.Errorf("columns = %v, want %v: nothing that names who searched or when in the day", columns, want)
	}
}

// TestSearchQuality_NotForUsers: not even an admin's own session reads or writes the
// log; only the backend's role does.
func TestSearchQuality_NotForUsers(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	for _, sql := range []string{
		`select 1 from auth_admin.search_quality`,
		`insert into auth_admin.search_quality (day, term, channel, hits, full_text) values (current_date, 'x', 'web', 0, false)`,
	} {
		err := testDB.WithUser(ctx(), claims(admin), func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(), sql)
			return err
		})
		if !isDenied(err) {
			t.Errorf("%s: want insufficient_privilege (42501), got %v", sql, err)
		}
	}
}

// TestSearchQuality_Retention: the log is kept as long as the term counter.
func TestSearchQuality_Retention(t *testing.T) {
	requireDB(t)
	resetSearchQuality(t)
	resetSearchStats(t)
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into auth_admin.search_quality (day, term, channel, hits, full_text) values
		  ((now() at time zone 'utc')::date - 400, 'old', 'web', 0, false),
		  ((now() at time zone 'utc')::date - 399, 'kept', 'mcp', 2, true)`); err != nil {
		t.Fatal(err)
	}
	n, err := searchstats.Prune(ctx(), testDB, searchstats.RetentionDays)
	if err != nil || n != 1 {
		t.Fatalf("pruned %d rows (err %v), want 1", n, err)
	}
	var terms []string
	if err := adminDB.Pool().QueryRow(ctx(), `select array_agg(term) from auth_admin.search_quality`).Scan(&terms); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(terms, []string{"kept"}) {
		t.Errorf("left %v, want [kept]", terms)
	}
}

// TestSearch_EvaluationIsNotRecorded: a measurement's search is answered like any
// other, but leaves no trace in the search history, the term statistics or the quality log.
// GET /api/v1/version names the build, for signed-in callers only.
func TestSearch_EvaluationIsNotRecorded(t *testing.T) {
	requireDB(t)
	resetSearchQuality(t)
	resetSearchStats(t)
	call, _ := apiFor(t)
	user := newUser(t, "user1")
	doc := newDocument(t, "evaluation: Staunässe", user, true, reservedDeptID(t, "public"))
	seedChunkText(t, doc, 0, "Staunässe vermeiden")

	rec := call(user, "POST", "/api/v1/search", `{"query":"Staunässe","evaluation":true}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), doc) {
		t.Fatalf("evaluation search = %d %s", rec.Code, rec.Body)
	}
	var history, terms, quality int
	if err := adminDB.Pool().QueryRow(ctx(), `
		select (select count(*) from auth_admin.search_history where supabase_user_id = $1::uuid),
		       (select count(*) from auth_admin.search_term_daily),
		       (select count(*) from auth_admin.search_quality)`, user).Scan(&history, &terms, &quality); err != nil {
		t.Fatal(err)
	}
	if history != 0 || terms != 0 || quality != 0 {
		t.Errorf("an evaluation search left history %d, terms %d, quality %d", history, terms, quality)
	}

	// The search settings come along: reranking is off unless configured.
	if rec := call(user, "GET", "/api/v1/version", ""); rec.Code != 200 ||
		!strings.HasPrefix(rec.Body.String(), "{\"search\":{\"vector_max_distance\":0.55,\"reranking\":false},\"version\":\"unknown\"}") {
		t.Errorf("version = %d %q", rec.Code, rec.Body)
	}
}
