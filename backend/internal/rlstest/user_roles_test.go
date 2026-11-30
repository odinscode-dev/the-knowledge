package rlstest

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// fakeGoTrue answers the two admin calls account creation makes, against the
// test database's auth.users, and records which accounts it created and deleted.
type fakeGoTrue struct {
	t *testing.T
	// forceID, when set, is what the next create answers with instead of a fresh
	// id — a way to make the profile insert that follows fail.
	forceID string

	mu      sync.Mutex
	created []string
	deleted []string
}

func (f *fakeGoTrue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/admin/users":
		var body struct {
			Email string `json:"email"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		id := f.forceID
		if id == "" {
			if err := adminDB.Pool().QueryRow(ctx(),
				`insert into auth.users (id, email) values (gen_random_uuid(), $1) returning id::text`, body.Email,
			).Scan(&id); err != nil {
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
		}
		f.created = append(f.created, id)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/admin/users/"):
		id := strings.TrimPrefix(r.URL.Path, "/admin/users/")
		if _, err := adminDB.Pool().Exec(ctx(), `delete from auth.users where id = $1::uuid`, id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		f.deleted = append(f.deleted, id)
		w.WriteHeader(http.StatusNoContent)
	default:
		f.t.Errorf("unexpected GoTrue call %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

// Accounts and groups: admin and supervisor see every
// group and take none, user1/user2 need one, and a create that fails after the
// GoTrue account exists takes that account away again.
func TestUserCreate_GroupsFollowTheRole(t *testing.T) {
	requireDB(t)
	const secret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(secret, "test", time.Hour)
	authr := auth.NewAuthenticator(testDB, signer)

	gt := &fakeGoTrue{t: t}
	gtServer := httptest.NewServer(gt)
	defer gtServer.Close()

	cfg := config.Load()
	cfg.JWTSecret = secret
	cfg.JWTIssuer = "test"
	cfg.BackupDir = t.TempDir()
	cfg.GoTrueURL = gtServer.URL
	stub := stubEmbeddingServer(t)
	ingestSvc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	searchSvc := search.New(testDB, stub, slog.Default(), 4, 50)
	handler := httpapi.New(cfg, slog.Default(), testDB, authr, ingestSvc, searchSvc, nil, nil, nil, qualityRecorder(t)).Handler

	admin := newUser(t, "admin")
	token, _, err := signer.MintWithClaims(admin, nil)
	if err != nil {
		t.Fatalf("mint session: %v", err)
	}
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/users", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	errorCode := func(rec *httptest.ResponseRecorder) string {
		var e struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return e.Code
	}
	group := newGroup(t, "redaktion")
	login := func(prefix string) string { return prefix + "-" + randSuffix() }
	body := func(login, role string, groups ...string) string {
		b, _ := json.Marshal(map[string]any{
			"login": login, "password": "a-long-enough-password-1", "role": role, "group_ids": groups,
		})
		return string(b)
	}
	profileRole := func(email string) (role string, memberships int) {
		if err := adminDB.Pool().QueryRow(ctx(),
			`select p.role, (select count(*) from public.memberships m where m.user_id = p.user_id)
			   from public.profiles p where p.email = $1`, email,
		).Scan(&role, &memberships); err != nil {
			t.Fatalf("read profile %s: %v", email, err)
		}
		return role, memberships
	}

	t.Run("a created account must change its password at the first sign-in", func(t *testing.T) {
		l := login("forced")
		if rec := post(body(l, "user2", group)); rec.Code != http.StatusCreated {
			t.Fatalf("create = %d, body %s", rec.Code, rec.Body.String())
		}
		var forced bool
		if err := adminDB.Pool().QueryRow(ctx(), `select must_change_password from public.profiles where email = $1`, l+"@knowledge.local").Scan(&forced); err != nil {
			t.Fatal(err)
		}
		if !forced {
			t.Error("the REST create left must_change_password unset (MCP create, reset and bootstrap set it)")
		}
	})

	t.Run("admin and supervisor are created without a group", func(t *testing.T) {
		for _, role := range []string{"admin", "supervisor"} {
			l := login(role)
			rec := post(body(l, role))
			if rec.Code != http.StatusCreated {
				t.Fatalf("%s without a group = %d, body %s", role, rec.Code, rec.Body.String())
			}
			if got, n := profileRole(l + "@knowledge.local"); got != role || n != 0 {
				t.Errorf("%s: stored role %q with %d memberships", role, got, n)
			}
		}
	})

	t.Run("admin and supervisor are refused a group, and no account is left behind", func(t *testing.T) {
		before := len(gt.created)
		for _, role := range []string{"admin", "supervisor"} {
			rec := post(body(login(role), role, group))
			if rec.Code != http.StatusBadRequest || errorCode(rec) != "groups_not_allowed" {
				t.Errorf("%s with a group = %d %s, want 400 groups_not_allowed", role, rec.Code, rec.Body.String())
			}
		}
		if len(gt.created) != before {
			t.Errorf("a refused create reached GoTrue: %d account(s) created", len(gt.created)-before)
		}
	})

	t.Run("user1 and user2 still need a group", func(t *testing.T) {
		before := len(gt.created)
		for _, role := range []string{"user1", "user2", ""} {
			rec := post(body(login("u"), role))
			if rec.Code != http.StatusBadRequest || errorCode(rec) != "group_required" {
				t.Errorf("role %q without a group = %d %s, want 400 group_required", role, rec.Code, rec.Body.String())
			}
		}
		if len(gt.created) != before {
			t.Errorf("a refused create reached GoTrue: %d account(s) created", len(gt.created)-before)
		}
		l := login("anna")
		if rec := post(body(l, "user2", group)); rec.Code != http.StatusCreated {
			t.Fatalf("user2 with a group = %d, body %s", rec.Code, rec.Body.String())
		}
		if got, n := profileRole(l + "@knowledge.local"); got != "user2" || n != 1 {
			t.Errorf("user2: stored role %q with %d memberships, want user2 with 1", got, n)
		}
	})

	t.Run("a failed profile insert removes the GoTrue account again", func(t *testing.T) {
		// The id of an existing profile: GoTrue "creates" it, the insert then
		// violates the primary key.
		victim := newUser(t, "user2")
		gt.mu.Lock()
		gt.forceID = victim
		gt.mu.Unlock()
		defer func() {
			gt.mu.Lock()
			gt.forceID = ""
			gt.mu.Unlock()
		}()
		before := len(gt.deleted)
		rec := post(body(login("anna"), "user2", group))
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("create with a failing insert = %d, want 500", rec.Code)
		}
		gt.mu.Lock()
		deleted := gt.deleted[before:]
		gt.mu.Unlock()
		if len(deleted) != 1 || deleted[0] != victim {
			t.Errorf("GoTrue deletes after the failure = %v, want the account %s once", deleted, victim)
		}
	})
}
