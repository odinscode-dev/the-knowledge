package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/censor/gold"
	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
)

var now = time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)

// One staged document per state (check recognizes each case).
const (
	docOK         = "00000000-0000-0000-0000-000000000001"
	docGone       = "00000000-0000-0000-0000-000000000002"
	docInvalid    = "00000000-0000-0000-0000-000000000003"
	docExpired    = "00000000-0000-0000-0000-000000000004"
	docNotInForce = "00000000-0000-0000-0000-000000000005"
	docDraft      = "00000000-0000-0000-0000-000000000006"
)

func detail(id, title string, edit func(*doclist.Detail)) doclist.Detail {
	d := doclist.Detail{Document: doclist.Document{
		DocumentID: id, Title: title, Departments: []doclist.Department{}, Approved: true,
		Status: "approved", Valid: true, ChunkCount: 1, CreatedAt: now, UpdatedAt: now,
	}, GraphStatus: "ok"}
	if edit != nil {
		edit(&d)
	}
	return d
}

func ptr[T any](v T) *T { return &v }

// fakeTK answers /me with role and /documents/{id} from docs; any other id is a 404.
func fakeTK(t *testing.T, role string) *tk.Client {
	t.Helper()
	docs := map[string]doclist.Detail{
		docOK: detail(docOK, "VPD in der Blüte", nil),
		docInvalid: detail(docInvalid, "VPD alt", func(d *doclist.Detail) {
			d.Valid = false
			d.InvalidatedReason = ptr("ersetzt durch VPD in der Blüte")
		}),
		docExpired: detail(docExpired, "Sommerplan", func(d *doclist.Detail) {
			d.Expired = true
			d.ValidUntil = ptr(now.AddDate(0, 0, -3))
		}),
		docNotInForce: detail(docNotInForce, "Winterplan", func(d *doclist.Detail) {
			d.ValidFrom = ptr(now.AddDate(0, 1, 0))
		}),
		docDraft: detail(docDraft, "Entwurf", func(d *doclist.Detail) {
			d.Approved = false
			d.Status = "pending"
		}),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me" {
			fmt.Fprintf(w, `{"user_id":"u1","display_name":"","first_name":"","last_name":"","role":%q,"language":null}`, role)
			return
		}
		d, ok := docs[strings.TrimPrefix(r.URL.Path, "/api/v1/documents/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"no such document","code":"document_hidden"}`)
			return
		}
		if err := json.NewEncoder(w).Encode(d); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := tk.New(tk.Config{Instance: "prod", BaseURL: srv.URL, Token: "ks_test", ReadInterval: 1, SearchInterval: 1})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func question(id string, expect ...string) gold.Question {
	return gold.Question{ID: id, Question: id, Category: gold.CategoryFact, Expect: expect}
}

func TestCheck_RecognizesEveryState(t *testing.T) {
	set := gold.Set{Instance: "prod", Questions: []gold.Question{
		question("fine", docOK),
		question("gone", docGone),
		question("invalid", docInvalid),
		question("expired", docExpired),
		question("not-in-force", docNotInForce),
		question("draft", docDraft),
		question("half", docOK, docInvalid),
		{ID: "nothing", Question: "nothing", Category: gold.CategoryTerm, ExpectNone: true},
	}}
	report, err := Check(context.Background(), fakeTK(t, "admin"), set, now)
	if err != nil {
		t.Fatal(err)
	}
	if !report.SeesAll || report.Questions != 8 || report.Documents != 6 {
		t.Errorf("report header = %+v", report)
	}
	got := map[string]QuestionCheck{}
	for _, q := range report.Problems {
		got[q.ID] = q
	}
	for id, want := range map[string]struct {
		question QuestionState
		doc      DocState
		detail   string
	}{
		"gone":         {QuestionOrphaned, DocGone, ""},
		"invalid":      {QuestionOrphaned, DocInvalid, "ersetzt durch VPD in der Blüte"},
		"expired":      {QuestionOrphaned, DocExpired, "valid until 2026-10-25"},
		"not-in-force": {QuestionOrphaned, DocNotInForce, "valid from 2026-11-28"},
		"draft":        {QuestionOrphaned, DocDraft, "pending"},
	} {
		q, ok := got[id]
		if !ok {
			t.Errorf("%s: not reported", id)
			continue
		}
		if q.State != want.question || q.Documents[0].State != want.doc || q.Documents[0].Detail != want.detail {
			t.Errorf("%s: %+v, want %s/%s %q", id, q, want.question, want.doc, want.detail)
		}
	}
	if q := got["half"]; q.State != QuestionPartOrphaned || q.Documents[0].State != DocOK || q.Documents[1].State != DocInvalid {
		t.Errorf("half: %+v", q)
	}
	for _, id := range []string{"fine", "nothing"} {
		if _, reported := got[id]; reported {
			t.Errorf("%s: reported though nothing is wrong", id)
		}
	}
	if len(report.Problems) != 6 {
		t.Errorf("%d problems, want 6", len(report.Problems))
	}
}

// A token that does not see everything cannot tell a gone document from one it may not read:
// that is reported as not visible, not as a fault of the gold set.
func TestCheck_AnOrdinaryTokenSeesNotVisible(t *testing.T) {
	set := gold.Set{Instance: "prod", Questions: []gold.Question{question("restricted", docGone), question("fine", docOK)}}
	report, err := Check(context.Background(), fakeTK(t, "user1"), set, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.SeesAll || len(report.Problems) != 1 {
		t.Fatalf("report = %+v", report)
	}
	if q := report.Problems[0]; q.State != QuestionNotVisible || q.Documents[0].State != DocNotVisible {
		t.Errorf("restricted: %+v", q)
	}
}

func TestCheck_RefusesTheSetOfAnotherInstance(t *testing.T) {
	set := gold.Set{Instance: "book", Questions: []gold.Question{question("fine", docOK)}}
	if _, err := Check(context.Background(), fakeTK(t, "admin"), set, now); err == nil || !strings.Contains(err.Error(), `"book"`) {
		t.Errorf("err = %v, want the mismatch named", err)
	}
}
