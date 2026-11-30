package rlstest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/curator"
)

// seedChunkText inserts one chunk with the given content via the superuser pool.
func seedChunkText(t *testing.T, docID string, index int, content string) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_chunks (document_id, chunk_index, content) values ($1::uuid, $2, $3)`,
		docID, index, content,
	); err != nil {
		t.Fatalf("seed chunk: %v", err)
	}
}

// fixture changes one document directly, bypassing RLS, to put it into the state a check
// looks for.
func fixture(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(), sql, args...); err != nil {
		t.Fatalf("fixture %q: %v", sql, err)
	}
}

// openKinds returns the unresolved findings of one document, by kind.
func openKinds(t *testing.T, docID string) map[curator.Kind]bool {
	t.Helper()
	rows, err := adminDB.Pool().Query(ctx(),
		`select kind from curator.finding where document_id = $1::uuid and resolved_at is null`, docID)
	if err != nil {
		t.Fatalf("read findings: %v", err)
	}
	defer rows.Close()
	kinds := map[curator.Kind]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		kinds[curator.Kind(k)] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return kinds
}

// TestCurator_StructuralChecks: every structural check finds the document built for
// it, a sound document yields nothing, a document in the trash is ignored, and the run
// works as ks_app (the suite's connection), which proves the grants of 0047 suffice.
func TestCurator_StructuralChecks(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	public := reservedDeptID(t, "public")
	medium := strings.Repeat("m", 300)

	sound := newDocument(t, "curator: sound", owner, true, public)
	fixture(t, `update public.documents set text = $2 where id = $1::uuid`, sound, medium)
	for i := range 3 {
		seedChunkText(t, sound, i, medium)
	}

	noChunks := newDocument(t, "curator: no chunks", owner, true, public)

	orphan := newDocument(t, "curator: orphan", owner, true, reservedDeptID(t, "orphan"))
	seedChunkText(t, orphan, 0, medium)

	atLimit := newDocument(t, "curator: cut by length", owner, true, public)
	for i := range 3 {
		seedChunkText(t, atLimit, i, strings.Repeat("l", 790))
	}

	headingOnly := newDocument(t, "curator: torn heading", owner, true, public)
	seedChunkText(t, headingOnly, 0, "## Heading\n\n---\n### Sub\n")
	seedChunkText(t, headingOnly, 1, medium)

	tornIntro := newDocument(t, "curator: torn intro", owner, true, public)
	seedChunkText(t, tornIntro, 0, "## Steps\n\nThe setup takes three steps:\n\n")
	seedChunkText(t, tornIntro, 1, medium)

	// Short and complete: exactly as small as a chunk should be, no finding.
	shortFact := newDocument(t, "curator: short fact", owner, true, public)
	seedChunkText(t, shortFact, 0, "Datenblatt Version 1.4.")

	large := newDocument(t, "curator: too large", owner, true, public)
	fixture(t, `update public.documents set text = $2 where id = $1::uuid`, large, strings.Repeat("x", 20001))
	seedChunkText(t, large, 0, medium)

	expired := newDocument(t, "curator: expired", owner, true, public)
	fixture(t, `update public.documents set valid_until = now() - interval '1 day' where id = $1::uuid`, expired)
	seedChunkText(t, expired, 0, medium)

	expiring := newDocument(t, "curator: expiring", owner, true, public)
	fixture(t, `update public.documents set valid_until = now() + interval '10 days' where id = $1::uuid`, expiring)
	seedChunkText(t, expiring, 0, medium)

	invalidated := newDocument(t, "curator: invalidated by hand", owner, true, public)
	fixture(t, `update public.documents set valid = false, valid_until = now() - interval '1 day' where id = $1::uuid`, invalidated)
	seedChunkText(t, invalidated, 0, medium)

	staleDraft := newDocument(t, "curator: stale draft", owner, false, public)
	fixture(t, `update public.documents set created_at = now() - interval '20 days' where id = $1::uuid`, staleDraft)
	seedChunkText(t, staleDraft, 0, medium)

	freshDraft := newDocument(t, "curator: fresh draft", owner, false, public)
	seedChunkText(t, freshDraft, 0, medium)

	trashed := newDocument(t, "curator: in the trash", owner, true, public)
	fixture(t, `update public.documents set deleted_at = now() where id = $1::uuid`, trashed)

	svc := curator.New(testDB, nil, curator.DefaultThresholds())
	first, err := svc.Run(ctx())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if first.RunID == "" || first.Open == 0 {
		t.Fatalf("first run = %+v, want a run id and open findings", first)
	}

	want := map[string]curator.Kind{
		noChunks:    curator.KindNoChunks,
		orphan:      curator.KindNoDepartment,
		atLimit:     curator.KindChunksAtLimit,
		headingOnly: curator.KindHeadingOnly,
		tornIntro:   curator.KindTornIntro,
		large:       curator.KindTooLarge,
		expired:     curator.KindExpired,
		expiring:    curator.KindExpiring,
		staleDraft:  curator.KindStalePending,
	}
	for doc, kind := range want {
		got := openKinds(t, doc)
		if !got[kind] {
			t.Errorf("document %s: want finding %s, got %v", doc, kind, got)
		}
		if len(got) != 1 {
			t.Errorf("document %s: want exactly %s, got %v", doc, kind, got)
		}
	}
	for _, doc := range []string{sound, shortFact, invalidated, freshDraft, trashed} {
		if got := openKinds(t, doc); len(got) != 0 {
			t.Errorf("document %s: want no findings, got %v", doc, got)
		}
	}
	if got := openKinds(t, sound)[curator.KindNoRelations]; got {
		t.Error("without a graph the run must skip no_relations, not report every document")
	}

	t.Run("a second run finds the same and nothing new for these documents", func(t *testing.T) {
		if _, err := svc.Run(ctx()); err != nil {
			t.Fatalf("run: %v", err)
		}
		var newOnes int
		if err := adminDB.Pool().QueryRow(ctx(), `
			select count(*) from curator.finding
			where document_id = any ($1::uuid[]) and first_seen_at > (select started_at from curator.run where id = $2::uuid)
		`, []string{noChunks, orphan, atLimit, headingOnly, tornIntro, large, expired, expiring, staleDraft}, first.RunID).Scan(&newOnes); err != nil {
			t.Fatal(err)
		}
		if newOnes != 0 {
			t.Errorf("want the findings of the first run kept, %d were recreated as new", newOnes)
		}
	})

	t.Run("a fixed document's finding is resolved, and comes back as new", func(t *testing.T) {
		seedChunkText(t, noChunks, 0, medium)
		summary, err := svc.Run(ctx())
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		if got := openKinds(t, noChunks); got[curator.KindNoChunks] {
			t.Fatalf("want no_chunks resolved after the document got a chunk, got %v", got)
		}
		if summary.Resolved < 1 {
			t.Errorf("summary = %+v, want at least the one resolved finding", summary)
		}

		fixture(t, `delete from public.document_chunks where document_id = $1::uuid`, noChunks)
		again, err := svc.Run(ctx())
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		if !openKinds(t, noChunks)[curator.KindNoChunks] {
			t.Fatal("want no_chunks open again")
		}
		if again.New < 1 {
			t.Errorf("summary = %+v, want the returning finding counted as new", again)
		}
	})

	t.Run("no_relations reports exactly the documents the graph does not know", func(t *testing.T) {
		rows, err := testDB.Pool().Query(ctx(), `
			select document_id::text from knowledge.curator_structure($1::uuid[], true, 20000, 760, 0.8, 3, 30, 14)
			where kind = 'no_relations' and document_id = any ($2::uuid[])
		`, []string{sound}, []string{sound, noChunks})
		if err != nil {
			t.Fatalf("call as ks_app: %v", err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			got = append(got, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != noChunks {
			t.Errorf("no_relations = %v, want only %s", got, noChunks)
		}
	})
}

// TestCurator_NotForUsers: an end user, even an admin, reaches neither the read
// function nor the curator's tables through RLS; the dashboard reads them on the backend's
// own connection, gated to admins and supervisors in the handler.
func TestCurator_NotForUsers(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")

	denied := []struct{ name, sql string }{
		{"the read function", `select * from knowledge.curator_structure('{}', false, 1, 1, 1, 1, 1, 1)`},
		{"findings", `select 1 from curator.finding`},
		{"mutes", `select 1 from curator.mute`},
		{"runs", `select 1 from curator.run`},
		{"twins", `select 1 from curator.chunk_twin`},
		{"twin search", `select knowledge.curator_scan_twins(1, 0.1)`},
		{"duplicates", `select * from knowledge.curator_duplicates(0.1, 2, 2, 0.25)`},
		{"gap decisions", `select 1 from curator.gap_decision`},
	}
	for _, c := range denied {
		t.Run(c.name, func(t *testing.T) {
			err := testDB.WithUser(ctx(), claims(admin), func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx(), c.sql)
				return err
			})
			if !isDenied(err) {
				t.Errorf("want insufficient_privilege (42501), got %v", err)
			}
		})
	}
}

// TestCurator_SwitchAndReport: the report shows a finding with the document's title to
// staff; switched off in the settings the curator neither runs nor shows anything, over REST
// and MCP alike; the interval is a checked setting.
func TestCurator_SwitchAndReport(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	t.Cleanup(func() {
		fixture(t, `update public.app_settings set curator_enabled = true, curator_interval_hours = 24 where id`)
	})

	doc := newDocument(t, "curator: report me", admin, true, reservedDeptID(t, "public"))
	svc := curator.New(testDB, nil, curator.DefaultThresholds())
	if _, err := svc.Run(ctx()); err != nil {
		t.Fatalf("run: %v", err)
	}

	type report struct {
		Enabled  bool                    `json:"enabled"`
		LastRun  *struct{ Error string } `json:"last_run"`
		Total    int                     `json:"total"`
		Findings []struct {
			Kind       string `json:"kind"`
			DocumentID string `json:"document_id"`
			Title      string `json:"title"`
		} `json:"findings"`
	}
	get := func(query string) (int, report) {
		rec := call(admin, http.MethodGet, "/api/v1/admin/curator"+query, "")
		var r report
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
				t.Fatalf("decode: %v (%s)", err, rec.Body)
			}
		}
		return rec.Code, r
	}

	t.Run("switched on, staff sees the finding with its title", func(t *testing.T) {
		code, r := get("?kind=no_chunks&limit=1000")
		if code != http.StatusOK || !r.Enabled || r.LastRun == nil {
			t.Fatalf("GET = %d %+v", code, r)
		}
		found := false
		for _, f := range r.Findings {
			if f.DocumentID == doc {
				found = f.Kind == "no_chunks" && f.Title == "curator: report me"
			}
		}
		if !found {
			t.Errorf("want no_chunks for %s with its title, got %+v", doc, r.Findings)
		}
		if code, _ := get("?kind=bogus"); code != http.StatusBadRequest {
			t.Errorf("unknown kind = %d, want 400", code)
		}
	})

	t.Run("switched off, nothing shows and nothing runs", func(t *testing.T) {
		if rec := call(admin, http.MethodPatch, "/api/v1/settings", `{"curator_enabled":false}`); rec.Code != http.StatusOK {
			t.Fatalf("switch off = %d %s", rec.Code, rec.Body)
		}
		code, r := get("")
		if code != http.StatusOK || r.Enabled || r.Total != 0 || len(r.Findings) != 0 || r.LastRun != nil {
			t.Errorf("switched off: GET = %d %+v, want enabled false and nothing else", code, r)
		}
		rec := call(admin, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"curator_findings","arguments":{}}}`)
		if body := rec.Body.String(); !strings.Contains(body, `\"enabled\": false`) || strings.Contains(body, doc) {
			t.Errorf("switched off over MCP: %s", body)
		}
		due, err := svc.Due(ctx())
		if err != nil || due {
			t.Errorf("switched off the curator is never due: due=%v err=%v", due, err)
		}
	})

	t.Run("the interval decides when the next run is due", func(t *testing.T) {
		if rec := call(admin, http.MethodPatch, "/api/v1/settings", `{"curator_enabled":true,"curator_interval_hours":1}`); rec.Code != http.StatusOK {
			t.Fatalf("switch on = %d %s", rec.Code, rec.Body)
		}
		if due, err := svc.Due(ctx()); err != nil || due {
			t.Errorf("right after a run nothing is due: due=%v err=%v", due, err)
		}
		fixture(t, `update curator.run set started_at = started_at - interval '2 hours'`)
		if due, err := svc.Due(ctx()); err != nil || !due {
			t.Errorf("a run older than the interval makes the next one due: due=%v err=%v", due, err)
		}
		for _, bad := range []string{`{"curator_interval_hours":0}`, `{"curator_interval_hours":169}`} {
			if rec := call(admin, http.MethodPatch, "/api/v1/settings", bad); rec.Code != http.StatusBadRequest {
				t.Errorf("%s = %d, want 400", bad, rec.Code)
			}
		}
	})
}

// TestCurator_MuteResolvedTrendExport: an admin mutes a finding with a reason and an
// end, audited under the document; the report hides it, counts it and lists the mute; a
// supervisor may read but not mute; a fixed finding shows as resolved; the trend has a point
// per run; the export comes as Markdown and JSON files.
func TestCurator_MuteResolvedTrendExport(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin, supervisor := newUser(t, "admin"), newUser(t, "supervisor")
	public := reservedDeptID(t, "public")

	muted := newDocument(t, "curator: accepted on purpose", admin, true, public)
	fixed := newDocument(t, "curator: fixed later", admin, true, public)
	svc := curator.New(testDB, nil, curator.DefaultThresholds())
	if _, err := svc.Run(ctx()); err != nil {
		t.Fatalf("run: %v", err)
	}

	type report struct {
		Muted    int `json:"muted"`
		Findings []struct {
			Kind       string `json:"kind"`
			DocumentID string `json:"document_id"`
		} `json:"findings"`
		Resolved []struct {
			DocumentID string `json:"document_id"`
			Title      string `json:"title"`
		} `json:"resolved"`
		Mutes []struct {
			DocumentID  string `json:"document_id"`
			Reason      string `json:"reason"`
			MutedByName string `json:"muted_by_name"`
			Title       string `json:"title"`
		} `json:"mutes"`
		History []struct {
			Open int `json:"open"`
		} `json:"history"`
	}
	get := func() report {
		rec := call(admin, http.MethodGet, "/api/v1/admin/curator?kind=no_chunks&limit=1000", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		var r report
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	listed := func(r report, doc string) bool {
		for _, f := range r.Findings {
			if f.DocumentID == doc {
				return true
			}
		}
		return false
	}
	until := time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	body := func(reason, until string) string {
		b, _ := json.Marshal(map[string]string{"kind": "no_chunks", "document_id": muted, "reason": reason, "until": until})
		return string(b)
	}
	auditCount := func(action string) int {
		var n int
		if err := adminDB.Pool().QueryRow(ctx(),
			`select count(*) from audit.event where target_type = 'document' and target_id = $1::uuid and action = $2`,
			muted, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("only an admin mutes, with a usable reason and end", func(t *testing.T) {
		if rec := call(supervisor, http.MethodPost, "/api/v1/admin/curator/mutes", body("ok", until)); rec.Code != http.StatusForbidden {
			t.Errorf("supervisor mute = %d, want 403", rec.Code)
		}
		for _, bad := range []string{body("  ", until), body("ok", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)),
			body("ok", time.Now().AddDate(2, 0, 0).UTC().Format(time.RFC3339))} {
			if rec := call(admin, http.MethodPost, "/api/v1/admin/curator/mutes", bad); rec.Code != http.StatusBadRequest {
				t.Errorf("%s = %d, want 400", bad, rec.Code)
			}
		}
	})

	t.Run("a mute hides the finding, is listed and audited", func(t *testing.T) {
		if rec := call(admin, http.MethodPost, "/api/v1/admin/curator/mutes", body("Stub on purpose", until)); rec.Code != http.StatusNoContent {
			t.Fatalf("mute = %d %s", rec.Code, rec.Body)
		}
		r := get()
		if listed(r, muted) || r.Muted < 1 {
			t.Errorf("muted finding still listed or not counted: muted=%d", r.Muted)
		}
		found := false
		for _, m := range r.Mutes {
			if m.DocumentID == muted {
				found = m.Reason == "Stub on purpose" && m.MutedByName != "" && m.Title == "curator: accepted on purpose"
			}
		}
		if !found {
			t.Errorf("mute not listed with reason, name and title: %+v", r.Mutes)
		}
		if auditCount("curator_mute") != 1 {
			t.Error("want one curator_mute event under the document")
		}
	})

	t.Run("unmuting brings it back, audited", func(t *testing.T) {
		if rec := call(admin, http.MethodDelete, "/api/v1/admin/curator/mutes/no_chunks/"+muted, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("unmute = %d %s", rec.Code, rec.Body)
		}
		if !listed(get(), muted) {
			t.Error("unmuted finding must be listed again")
		}
		if auditCount("curator_unmute") != 1 {
			t.Error("want one curator_unmute event under the document")
		}
		if rec := call(admin, http.MethodDelete, "/api/v1/admin/curator/mutes/no_chunks/"+muted, ""); rec.Code != http.StatusNotFound {
			t.Errorf("second unmute = %d, want 404", rec.Code)
		}
	})

	t.Run("a fixed finding shows as resolved, the trend grows", func(t *testing.T) {
		before := len(get().History)
		seedChunkText(t, fixed, 0, strings.Repeat("m", 300))
		if _, err := svc.Run(ctx()); err != nil {
			t.Fatalf("run: %v", err)
		}
		r := get()
		resolved := false
		for _, f := range r.Resolved {
			if f.DocumentID == fixed && f.Title == "curator: fixed later" {
				resolved = true
			}
		}
		if !resolved || listed(r, fixed) {
			t.Errorf("want %s resolved and no longer open: %+v", fixed, r.Resolved)
		}
		if len(r.History) != min(before+1, 60) {
			t.Errorf("history = %d points, want %d", len(r.History), before+1)
		}
	})

	t.Run("export as Markdown and JSON files", func(t *testing.T) {
		rec := call(admin, http.MethodGet, "/api/v1/admin/curator?format=markdown&limit=1000", "")
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") ||
			!strings.Contains(rec.Header().Get("Content-Disposition"), ".md") ||
			!strings.Contains(rec.Body.String(), "curator: accepted on purpose") {
			t.Errorf("markdown export = %d %v %.300s", rec.Code, rec.Header(), rec.Body)
		}
		rec = call(admin, http.MethodGet, "/api/v1/admin/curator?format=json", "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Disposition"), ".json") || !json.Valid(rec.Body.Bytes()) {
			t.Errorf("json export = %d %v", rec.Code, rec.Header())
		}
		if rec := call(admin, http.MethodGet, "/api/v1/admin/curator?format=pdf", ""); rec.Code != http.StatusBadRequest {
			t.Errorf("format=pdf = %d, want 400", rec.Code)
		}
	})
}

// TestCurator_References: references to documents in the trash, removed or marked
// invalid are found, from the graph and from the text; a graph reference by title instead of
// UUID is malformed; an okf:// address is legacy; a UUID in the text that names no document
// (an artifact id, say) and a text that only talks about okf:// are not findings.
func TestCurator_References(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	public := reservedDeptID(t, "public")
	medium := strings.Repeat("m", 300)

	trashed := newDocument(t, "refs: in the trash", owner, true, public)
	fixture(t, `update public.documents set deleted_at = now() where id = $1::uuid`, trashed)
	invalid := newDocument(t, "refs: invalidated", owner, true, public)
	fixture(t, `update public.documents set valid = false where id = $1::uuid`, invalid)
	target := newDocument(t, "refs: sound target", owner, true, public)
	const removedForGood = "00000000-0000-4000-8000-00000000dead"

	byText := newDocument(t, "refs: by text", owner, true, public)
	fixture(t, `update public.documents set text = $2 where id = $1::uuid`, byText,
		"See "+trashed+" and "+strings.ToUpper(invalid)+" and "+target+
			", the artifact https://example.org/artifact/"+removedForGood+
			" and okf://knowledge/decision/some-old-slug and okf://knowledge/concept/another.")
	talksAboutOkf := newDocument(t, "refs: talks about okf", owner, true, public)
	fixture(t, `update public.documents set text = $2 where id = $1::uuid`, talksAboutOkf,
		"The curator reads `okf://`-Verweise and `okf://knowledge/...` addresses.")
	byGraph := newDocument(t, "refs: by graph", owner, true, public)
	for _, d := range []string{byText, talksAboutOkf, byGraph} {
		seedChunkText(t, d, 0, medium)
	}

	from := []string{byGraph, byGraph, byGraph, byGraph}
	to := []string{removedForGood, invalid, target, "Some Title Instead"}
	rows, err := testDB.Pool().Query(ctx(), `
		select document_id::text, kind, detail::text
		from knowledge.curator_references($1::uuid[], $2::text[])
		where document_id = any ($3::uuid[])
	`, from, to, []string{byText, talksAboutOkf, byGraph})
	if err != nil {
		t.Fatalf("call as ks_app: %v", err)
	}
	got := map[string]string{}
	for rows.Next() {
		var doc, kind, detail string
		if err := rows.Scan(&doc, &kind, &detail); err != nil {
			t.Fatal(err)
		}
		got[doc+" "+kind] = detail
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	want := map[string][]string{
		byText + " broken_reference":      {trashed, `"count": 1`},
		byText + " reference_to_invalid":  {invalid, `"count": 1`},
		byText + " legacy_reference":      {`"count": 2`},
		byGraph + " broken_reference":     {removedForGood, `"count": 1`},
		byGraph + " reference_to_invalid": {invalid, `"count": 1`},
		byGraph + " malformed_reference":  {"Some Title Instead", `"count": 1`},
	}
	for key, parts := range want {
		detail, ok := got[key]
		if !ok {
			t.Errorf("missing finding %s", key)
			continue
		}
		for _, p := range parts {
			if !strings.Contains(detail, p) {
				t.Errorf("%s detail %s lacks %s", key, detail, p)
			}
		}
	}
	if len(got) != len(want) {
		t.Errorf("findings = %v, want exactly %d (no finding for the artifact id, the sound target or the text about okf://)", got, len(want))
	}
}

// seedChunkAxis inserts a chunk whose vector is the unit vector on one axis: two chunks on the
// same axis are twins (distance 0), on different axes far apart (distance 1).
func seedChunkAxis(t *testing.T, docID string, index int, content string, axis int) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into public.document_chunks (document_id, chunk_index, content, embedding)
		select $1::uuid, $2, $3,
		       ('[' || string_agg(case when g = $4 then '1' else '0' end, ',' order by g) || ']')::vector
		from generate_series(1, 1024) g
	`, docID, index, content, axis); err != nil {
		t.Fatalf("seed chunk with vector: %v", err)
	}
}

// TestCurator_Duplicates: two documents in force that share two passages are a
// candidate pair; a passage three documents share is a template and proves nothing; an
// invalidated copy is a decision already made; the shared passages come back side by side for
// staff, with their text, and not for a plain user.
func TestCurator_Duplicates(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin, plain := newUser(t, "admin"), newUser(t, "user1")
	public := reservedDeptID(t, "public")
	doc := func(title string) string { return newDocument(t, "dup: "+title, admin, true, public) }

	original, copyOf := doc("original"), doc("copy")
	seedChunkAxis(t, original, 0, "first shared statement", 901)
	seedChunkAxis(t, original, 1, "second shared statement", 902)
	seedChunkAxis(t, original, 2, "own text", 903)
	seedChunkAxis(t, copyOf, 0, "first shared statement, again", 901)
	seedChunkAxis(t, copyOf, 1, "second shared statement, again", 902)
	seedChunkAxis(t, copyOf, 2, "other own text", 904)
	// More than the nearest-neighbour limit: trashed copies must not displace the
	// active pair or make either shared passage look like a template.
	for i := 0; i < 24; i++ {
		old := doc("trashed copy")
		seedChunkAxis(t, old, 0, "old first statement", 901)
		seedChunkAxis(t, old, 1, "old second statement", 902)
		fixture(t, `update public.documents set deleted_at = now() where id = $1::uuid`, old)
	}

	// A template: the same passage in three documents, each with their own other passages.
	var siblings []string
	for i, name := range []string{"sibling a", "sibling b", "sibling c"} {
		d := doc(name)
		siblings = append(siblings, d)
		seedChunkAxis(t, d, 0, "the common specification", 910)
		seedChunkAxis(t, d, 1, "own part", 911+i)
		seedChunkAxis(t, d, 2, "more own part", 921+i)
		seedChunkAxis(t, d, 3, "even more own part", 931+i)
		seedChunkAxis(t, d, 4, "and the rest", 941+i)
	}

	superseded := doc("superseded")
	seedChunkAxis(t, superseded, 0, "old statement", 950)
	seedChunkAxis(t, superseded, 1, "old statement two", 951)
	current := doc("current")
	seedChunkAxis(t, current, 0, "old statement, kept", 950)
	seedChunkAxis(t, current, 1, "old statement two, kept", 951)
	fixture(t, `update public.documents set valid = false where id = $1::uuid`, superseded)

	if _, err := curator.New(testDB, nil, curator.DefaultThresholds()).Run(ctx()); err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, d := range []string{original, copyOf} {
		if !openKinds(t, d)[curator.KindDuplicateCandidate] {
			t.Errorf("%s: want duplicate_candidate", d)
		}
	}
	for _, d := range append(siblings, superseded, current) {
		if openKinds(t, d)[curator.KindDuplicateCandidate] {
			t.Errorf("%s: a template or an invalidated copy is no duplicate candidate", d)
		}
	}
	var partners string
	if err := adminDB.Pool().QueryRow(ctx(),
		`select detail::text from curator.finding where kind = 'duplicate_candidate' and document_id = $1::uuid`, original,
	).Scan(&partners); err != nil || !strings.Contains(partners, copyOf) || !strings.Contains(partners, `"twins": 2`) {
		t.Errorf("partners of the original = %s (err %v), want the copy with 2 twins", partners, err)
	}

	url := "/api/v1/admin/curator/twins?a=" + original + "&b=" + copyOf
	rec := call(admin, http.MethodGet, url, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("twins = %d %s", rec.Code, rec.Body)
	}
	var twins struct {
		A     struct{ Title string } `json:"a"`
		Pairs []struct {
			IndexA int    `json:"index_a"`
			TextA  string `json:"text_a"`
			TextB  string `json:"text_b"`
		} `json:"pairs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &twins); err != nil {
		t.Fatal(err)
	}
	if twins.A.Title != "dup: original" || len(twins.Pairs) != 2 || twins.Pairs[0].TextB == "" ||
		!strings.Contains(twins.Pairs[0].TextB, "again") {
		t.Errorf("twins = %+v, want the two shared passages side by side", twins)
	}
	if rec := call(plain, http.MethodGet, url, ""); rec.Code != http.StatusForbidden {
		t.Errorf("user1 twins = %d, want 403", rec.Code)
	}
}
