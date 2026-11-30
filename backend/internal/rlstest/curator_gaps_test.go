package rlstest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

type gapsAnswer struct {
	Enabled    bool       `json:"enabled"`
	Searches   int        `json:"searches"`
	Groups     int        `json:"groups"`
	Candidates []gapEntry `json:"candidates"`
	Decided    []gapEntry `json:"decided"`
}

type gapEntry struct {
	Key            string   `json:"key"`
	Term           string   `json:"term"`
	Variants       int      `json:"variants"`
	Searches       int      `json:"searches"`
	Web            int      `json:"web"`
	MCP            int      `json:"mcp"`
	MedianDistance *float64 `json:"median_distance"`
	NoVectorShare  float64  `json:"no_vector_share"`
	TopDocumentID  string   `json:"top_document_id"`
	TopTitle       string   `json:"top_title"`
	Decision       *struct {
		Outcome       string `json:"outcome"`
		Reason        string `json:"reason"`
		Reference     string `json:"reference"`
		DecidedByName string `json:"decided_by_name"`
	} `json:"decision"`
}

// TestCurator_Gaps: searches are grouped by their words in any order; a group
// searched often with weak hits is a candidate, one with good hits, a single search and the
// searches before the window are not. An admin's decision takes the group out of the list
// and is audited; taken back, the group is a candidate again. A supervisor reads, only an
// admin decides; switched off, the curator lists nothing.
func TestCurator_Gaps(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin, supervisor, user := newUser(t, "admin"), newUser(t, "supervisor"), newUser(t, "user1")
	resetSearchQuality(t)
	fixture(t, `delete from curator.gap_decision`)
	t.Cleanup(func() {
		fixture(t, `update public.app_settings set curator_enabled = true where id`)
		fixture(t, `delete from curator.gap_decision`)
		resetSearchQuality(t)
	})
	best := newDocument(t, "gaps: Zielwerte", admin, true, reservedDeptID(t, "public"))
	fixture(t, `
		insert into auth_admin.search_quality (day, term, channel, hits, best_distance, full_text, top_document_id) values
		  (current_date,      'vpd zielwerte', 'web', 3, null, false, $1::uuid),
		  (current_date,      'zielwerte vpd', 'mcp', 3, 0.60, false, $1::uuid),
		  (current_date - 1,  'zielwerte vpd', 'mcp', 2, 0.58, true,  $1::uuid),
		  (current_date,      'lüftung',       'web', 5, 0.30, true,  null),
		  (current_date,      'lüftung',       'web', 5, 0.31, true,  null),
		  (current_date,      'einmal gefragt', 'web', 0, null, false, null),
		  (current_date - 40, 'alt thema',     'web', 0, null, false, null),
		  (current_date - 40, 'alt thema',     'web', 0, null, false, null)`, best)

	get := func(userID string) gapsAnswer {
		t.Helper()
		rec := call(userID, http.MethodGet, "/api/v1/admin/curator/gaps", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET gaps = %d %s", rec.Code, rec.Body)
		}
		var a gapsAnswer
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	decide := func(userID, body string) int {
		t.Helper()
		return call(userID, http.MethodPost, "/api/v1/admin/curator/gaps/decisions", body).Code
	}
	undecide := func(key string) int {
		t.Helper()
		return call(admin, http.MethodDelete, "/api/v1/admin/curator/gaps/decisions?key="+url.QueryEscape(key), "").Code
	}
	auditCount := func(action string) int {
		t.Helper()
		var n int
		if err := adminDB.Pool().QueryRow(ctx(), `
			select count(*) from audit.event
			where target_type = 'search_term' and action = $1 and detail ->> 'name' = 'vpd zielwerte'`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	a := get(supervisor)
	if a.Searches != 6 || a.Groups != 3 {
		t.Errorf("window: %d searches in %d groups, want 6 in 3 (the old ones are outside)", a.Searches, a.Groups)
	}
	if len(a.Candidates) != 1 {
		t.Fatalf("candidates = %+v, want only the weak group searched more than once", a.Candidates)
	}
	g := a.Candidates[0]
	if g.Key != "vpd zielwerte" || g.Term != "zielwerte vpd" || g.Variants != 2 || g.Searches != 3 || g.Web != 1 || g.MCP != 2 {
		t.Errorf("group = %+v", g)
	}
	if g.MedianDistance == nil || *g.MedianDistance != 0.60 || g.TopDocumentID != best || g.TopTitle != "gaps: Zielwerte" {
		t.Errorf("quality of the group = median %v, top %s %q", g.MedianDistance, g.TopDocumentID, g.TopTitle)
	}
	if code := call(user, http.MethodGet, "/api/v1/admin/curator/gaps", "").Code; code != http.StatusForbidden {
		t.Errorf("user1 GET = %d, want 403", code)
	}

	gap := `{"key":"vpd zielwerte","outcome":"gap","reason":"Zielwerte je Phase fehlen","reference":"knowledge-server#1500"}`
	if code := decide(supervisor, gap); code != http.StatusForbidden {
		t.Errorf("supervisor decides = %d, want 403", code)
	}
	if code := decide(admin, `{"key":"vpd zielwerte","outcome":"gap","reason":"fehlt"}`); code != http.StatusBadRequest {
		t.Errorf("gap without reference = %d, want 400", code)
	}
	if code := decide(admin, `{"key":"zielwerte vpd","outcome":"ignore","reason":"x"}`); code != http.StatusBadRequest {
		t.Errorf("key not normalized = %d, want 400", code)
	}
	if code := decide(admin, gap); code != http.StatusNoContent {
		t.Fatalf("admin decides = %d", code)
	}
	a = get(admin)
	if len(a.Candidates) != 0 || len(a.Decided) != 1 {
		t.Fatalf("after the decision: candidates %+v, decided %+v", a.Candidates, a.Decided)
	}
	if d := a.Decided[0]; d.Key != "vpd zielwerte" || d.Searches != 3 || d.Decision == nil ||
		d.Decision.Outcome != "gap" || d.Decision.Reference != "knowledge-server#1500" || d.Decision.DecidedByName == "" {
		t.Errorf("decided = %+v (%+v)", d, d.Decision)
	}
	if n := auditCount("curator_gap_decide"); n != 1 {
		t.Errorf("%d decide events, want 1", n)
	}

	// A later decision replaces the earlier one.
	if code := decide(admin, `{"key":"vpd zielwerte","outcome":"ignore","reason":"gehört nicht in TK"}`); code != http.StatusNoContent {
		t.Fatalf("second decision = %d", code)
	}
	if a = get(admin); len(a.Decided) != 1 || a.Decided[0].Decision.Outcome != "ignore" || a.Decided[0].Decision.Reference != "" {
		t.Errorf("replaced decision = %+v", a.Decided)
	}

	if code := undecide("vpd zielwerte"); code != http.StatusNoContent {
		t.Fatalf("undecide = %d", code)
	}
	if code := undecide("vpd zielwerte"); code != http.StatusNotFound {
		t.Errorf("second undecide = %d, want 404", code)
	}
	if n := auditCount("curator_gap_undecide"); n != 1 {
		t.Errorf("%d undecide events, want 1", n)
	}
	if a = get(admin); len(a.Candidates) != 1 || len(a.Decided) != 0 {
		t.Errorf("taken back: candidates %+v, decided %+v", a.Candidates, a.Decided)
	}

	fixture(t, `update public.app_settings set curator_enabled = false where id`)
	if a = get(admin); a.Enabled || len(a.Candidates) != 0 || a.Searches != 0 {
		t.Errorf("switched off: %+v", a)
	}
}
