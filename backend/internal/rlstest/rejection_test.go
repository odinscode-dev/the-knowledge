package rlstest

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// apiHandler builds the real HTTP handler on the restricted app role, with the
// signer its sessions are minted by.
func apiHandler(t *testing.T) (http.Handler, *auth.Signer, *ingest.Service) {
	t.Helper()
	const secret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(secret, "test", time.Hour)
	authr := auth.NewAuthenticator(testDB, signer)
	cfg := config.Load()
	cfg.JWTSecret = secret
	cfg.JWTIssuer = "test"
	cfg.BackupDir = t.TempDir()
	stub := stubEmbeddingServer(t)
	svc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	return httpapi.New(cfg, slog.Default(), testDB, authr, svc, search.New(testDB, stub, slog.Default(), 4, 50), nil, nil, nil, qualityRecorder(t)).Handler, signer, svc
}

// apiFor builds the real HTTP handler on the restricted app role and returns a
// caller that acts as one user through a session cookie.
func apiFor(t *testing.T) (call func(userID, method, path, body string) *httptest.ResponseRecorder, svc *ingest.Service) {
	t.Helper()
	handler, signer, svc := apiHandler(t)
	return func(userID, method, path, body string) *httptest.ResponseRecorder {
		token, _, err := signer.MintWithClaims(userID, nil)
		if err != nil {
			t.Fatalf("mint: %v", err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}, svc
}

// an admin/supervisor rejects a document that awaits approval, with a
// reason; it is then neither waiting nor approved, only its creator and
// admin/supervisor see it, and a revision by the creator puts it back to
// waiting, while the audit log keeps the rejection and its reason.
func TestRejection_Lifecycle(t *testing.T) {
	requireDB(t)
	call, svc := apiFor(t)
	admin := newUser(t, "admin")
	creator := newUser(t, "user2")
	stranger := newUser(t, "user2")
	dept := reservedDeptID(t, "public")
	doc := newDocument(t, "Prüfplan", creator, false, dept)
	if _, err := adminDB.Pool().Exec(ctx(),
		`insert into public.document_chunks (document_id, chunk_index, content) values ($1::uuid, 0, 'Text.')`, doc); err != nil {
		t.Fatalf("seed chunk: %v", err)
	}

	state := func(filter docfilter.Filter) bool {
		page, err := doclist.List(ctx(), testDB, claims(admin), doclist.Query{Title: "Prüfplan", Filter: filter})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		for _, d := range page.Documents {
			if d.DocumentID == doc {
				return true
			}
		}
		return false
	}
	pending := docfilter.Filter{Status: docfilter.StatusPending}
	rejected := docfilter.Filter{Status: docfilter.StatusRejected}
	approved := docfilter.Filter{Status: docfilter.StatusApproved}
	if !state(pending) || state(rejected) || state(approved) {
		t.Fatal("a new draft must be waiting, neither rejected nor approved")
	}

	path := "/api/v1/documents/" + doc + "/reject"
	if rec := call(creator, "POST", path, `{"reason":"unklar"}`); rec.Code != http.StatusForbidden {
		t.Errorf("a non-admin rejecting = %d, want 403", rec.Code)
	}
	for _, body := range []string{`{}`, `{"reason":"   "}`, `not json`} {
		if rec := call(admin, "POST", path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("reject with body %q = %d, want 400", body, rec.Code)
		}
	}
	if rec := call(admin, "POST", path, `{"reason":"`+strings.Repeat("x", 2001)+`"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("reject with a too long reason = %d, want 400", rec.Code)
	}
	if !state(pending) {
		t.Fatal("refused rejections must leave the document waiting")
	}

	if rec := call(admin, "POST", path, `{"reason":"  Quelle fehlt  "}`); rec.Code != http.StatusOK {
		t.Fatalf("reject = %d, body %s", rec.Code, rec.Body.String())
	}
	if state(pending) || !state(rejected) || state(approved) {
		t.Error("a rejected document is in the rejected list only")
	}
	got, err := doclist.Get(ctx(), testDB, claims(creator), doc)
	if err != nil {
		t.Fatalf("creator reads the rejected document: %v", err)
	}
	if !got.Rejected || got.Approved || got.RejectedReason == nil || *got.RejectedReason != "Quelle fehlt" ||
		got.RejectedByName == nil || got.RejectedAt == nil {
		t.Errorf("rejected document = %+v", got.Document)
	}
	if canReadDocument(t, stranger, doc) || !canReadDocument(t, creator, doc) || !canReadDocument(t, admin, doc) {
		t.Error("a rejected document stays a draft: creator and admin see it, nobody else")
	}

	if rec := call(admin, "POST", path, `{"reason":"nochmal"}`); rec.Code != http.StatusNotFound {
		t.Errorf("rejecting twice = %d, want 404", rec.Code)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set approved_at = now() where id = $1::uuid`, doc); err == nil {
		t.Error("the database must refuse a document that is both rejected and approved")
	}

	// A revision by the creator puts it back to waiting.
	if _, err := svc.Update(ctx(), claims(creator), doc, ingest.Meta{Title: "Prüfplan"}, "Text mit Quelle.", []string{"Text mit Quelle."}); err != nil {
		t.Fatalf("revise: %v", err)
	}
	if !state(pending) || state(rejected) {
		t.Error("a revised document is waiting again, not rejected")
	}
	got, err = doclist.Get(ctx(), testDB, claims(creator), doc)
	if err != nil || got.Rejected || got.RejectedReason != nil || got.RejectedAt != nil {
		t.Errorf("after the revision: rejected=%v reason=%v err=%v", got.Rejected, got.RejectedReason, err)
	}

	var reason string
	if err := adminDB.Pool().QueryRow(ctx(),
		`select detail->>'reason' from audit.event where target_id = $1::uuid and action = 'reject'`, doc).Scan(&reason); err != nil || reason != "Quelle fehlt" {
		t.Errorf("audit: reason %q, err %v", reason, err)
	}
	var resubmitted bool
	if err := adminDB.Pool().QueryRow(ctx(),
		`select coalesce((detail->>'resubmitted_after_rejection')::boolean, false) from audit.event
		 where target_id = $1::uuid and action = 'update' order by occurred_at desc limit 1`, doc).Scan(&resubmitted); err != nil || !resubmitted {
		t.Errorf("audit: the revision must say it followed a rejection (%v, %v)", resubmitted, err)
	}

	if rec := call(admin, "POST", "/api/v1/documents/"+doc+"/approve", ""); rec.Code != http.StatusOK {
		t.Fatalf("approve after the revision = %d, body %s", rec.Code, rec.Body.String())
	}
	if !state(approved) || state(pending) {
		t.Error("approved after the revision")
	}
	if rec := call(admin, "POST", path, `{"reason":"zu spät"}`); rec.Code != http.StatusNotFound {
		t.Errorf("rejecting an approved document = %d, want 404", rec.Code)
	}
}

// The document list carries the rejection and its reason, and filters by it.
func TestRejection_VisibleInTheList(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	creator := newUser(t, "user2")
	dept := reservedDeptID(t, "public")
	doc := newDocument(t, "Agentenentwurf", creator, false, dept)
	if rec := call(admin, "POST", "/api/v1/documents/"+doc+"/reject", `{"reason":"Abschnitt Quellen fehlt"}`); rec.Code != http.StatusOK {
		t.Fatalf("reject = %d", rec.Code)
	}
	rec := call(creator, "GET", "/api/v1/documents?status=rejected&title=Agentenentwurf", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"rejected":true`) || !strings.Contains(rec.Body.String(), "Abschnitt Quellen fehlt") {
		t.Errorf("list = %d, body %s", rec.Code, rec.Body.String())
	}
	if rec := call(creator, "GET", "/api/v1/documents?status=nonsense", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown status = %d, want 400", rec.Code)
	}
}

// a rejected document may be approved as it is. Whether it is ready is for
// the people revising it to settle; approving clears the rejection completely,
// and the audit log keeps both events.
func TestRejection_ApprovedAsIs(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	creator := newUser(t, "user2")
	dept := reservedDeptID(t, "public")
	doc := newDocument(t, "Sofort freigegeben", creator, false, dept)

	if rec := call(admin, "POST", "/api/v1/documents/"+doc+"/reject", `{"reason":"Quelle fehlt"}`); rec.Code != http.StatusOK {
		t.Fatalf("reject = %d", rec.Code)
	}
	if rec := call(creator, "POST", "/api/v1/documents/"+doc+"/approve", ""); rec.Code != http.StatusForbidden {
		t.Errorf("a creator approving = %d, want 403", rec.Code)
	}
	if rec := call(admin, "POST", "/api/v1/documents/"+doc+"/approve", ""); rec.Code != http.StatusOK {
		t.Fatalf("approving a rejected document = %d, body %s", rec.Code, rec.Body.String())
	}
	got, err := doclist.Get(ctx(), testDB, claims(admin), doc)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !got.Approved || got.Rejected || got.RejectedReason != nil || got.RejectedAt != nil || got.RejectedByName != nil {
		t.Errorf("after approving: approved=%v rejected=%v reason=%v", got.Approved, got.Rejected, got.RejectedReason)
	}
	if !canReadDocument(t, newUser(t, "user2"), doc) {
		t.Error("an approved document is visible to everyone in its department")
	}
	if rec := call(admin, "POST", "/api/v1/documents/"+doc+"/approve", ""); rec.Code != http.StatusNotFound {
		t.Errorf("approving twice = %d, want 404", rec.Code)
	}

	var title string
	var afterRejection bool
	if err := adminDB.Pool().QueryRow(ctx(),
		`select detail->>'title', (detail->>'after_rejection')::boolean from audit.event
		 where target_id = $1::uuid and action = 'approve'`, doc).Scan(&title, &afterRejection); err != nil || title != "Sofort freigegeben" || !afterRejection {
		t.Errorf("audit approve: title %q, after_rejection %v, err %v", title, afterRejection, err)
	}
	var rejections int
	if err := adminDB.Pool().QueryRow(ctx(),
		`select count(*) from audit.event where target_id = $1::uuid and action = 'reject' and detail->>'title' = 'Sofort freigegeben'`, doc).Scan(&rejections); err != nil || rejections != 1 {
		t.Errorf("the rejection stays in the audit log with its title: %d, %v", rejections, err)
	}
}

// Approving a document that was never rejected is audited as well.
func TestApprove_IsAudited(t *testing.T) {
	requireDB(t)
	call, _ := apiFor(t)
	admin := newUser(t, "admin")
	doc := newDocument(t, "Normale Freigabe", newUser(t, "user2"), false, reservedDeptID(t, "public"))
	if rec := call(admin, "POST", "/api/v1/documents/"+doc+"/approve", ""); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d", rec.Code)
	}
	var afterRejection bool
	if err := adminDB.Pool().QueryRow(ctx(),
		`select (detail->>'after_rejection')::boolean from audit.event where target_id = $1::uuid and action = 'approve'`, doc).Scan(&afterRejection); err != nil || afterRejection {
		t.Errorf("audit approve: after_rejection %v, err %v", afterRejection, err)
	}
}
