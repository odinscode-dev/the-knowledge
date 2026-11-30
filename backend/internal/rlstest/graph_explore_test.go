package rlstest

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// TestGraphExplore_HidesDocumentsTheReaderCannotSee: graph exploration never
// names a document the reader may not see — neither as a result reached over a
// visible document's edge (a document node is named after its title) nor as the
// starting point a seed matched.
func TestGraphExplore_HidesDocumentsTheReaderCannotSee(t *testing.T) {
	g := requireGraph(t)
	reader := newUser(t, "user1")
	outsider := newUser(t, "user1")
	visible := newDepartment(t, "explore-visible", "approved", "")
	hidden := newDepartment(t, "explore-hidden", "approved", "")
	readers := newGroup(t, "explore-readers")
	others := newGroup(t, "explore-others")
	addMember(t, reader, readers)
	addMember(t, outsider, others)
	attachGroup(t, visible, readers)
	attachGroup(t, hidden, others)

	suffix := randSuffix()
	open := "Offen " + suffix
	secret := "Geheimprojekt " + suffix
	a := newDocument(t, open, reader, true, visible)
	h := newDocument(t, secret, outsider, true, hidden)
	nodeA := documentNode(t, g, a, open)
	nodeH := documentNode(t, g, h, secret)
	person := "person:explore-" + suffix
	if err := g.UpsertEntity(ctx(), graph.Entity{ID: person, Name: "Explore Person " + suffix, Type: "person"}); err != nil {
		t.Fatalf("entity: %v", err)
	}
	relate(t, g, a, nodeA, "references", nodeH) // visible edge to a hidden document
	relate(t, g, h, nodeH, "authored_by", person)
	relate(t, g, a, nodeA, "authored_by", person) // visible edge from the visible document

	const jwtSecret = "test-secret-test-secret-test-secret"
	signer := auth.NewSigner(jwtSecret, "test", time.Hour)
	cfg := config.Load()
	cfg.JWTSecret, cfg.JWTIssuer, cfg.BackupDir = jwtSecret, "test", t.TempDir()
	stub := stubEmbeddingServer(t)
	svc := ingest.New(testDB, stub, nil, nil, nil, slog.Default(), 1000, 100, 800)
	handler := httpapi.New(cfg, slog.Default(), testDB, auth.NewAuthenticator(testDB, signer), svc,
		search.New(testDB, stub, slog.Default(), 4, 50), g, nil, nil, qualityRecorder(t)).Handler

	explore := func(seed string) []string {
		t.Helper()
		token, _, err := signer.MintWithClaims(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/graph/explore",
			strings.NewReader(`{"seed":"`+seed+`","max_hops":1}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "ks_session", Value: token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var out struct {
			Results []struct {
				EntityName string `json:"entity_name"`
			} `json:"results"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("explore %q: %d %s", seed, rec.Code, rec.Body)
		}
		names := []string{}
		for _, r := range out.Results {
			names = append(names, r.EntityName)
		}
		return names
	}

	for _, name := range explore(open) {
		if name == secret {
			t.Errorf("exploring from the visible document revealed the hidden title %q", secret)
		}
	}
	if got := explore("Geheimprojekt " + suffix); len(got) != 0 {
		t.Errorf("a seed matching only a hidden title answered %v, want nothing", got)
	}
	if got := explore("Explore Person " + suffix); len(got) != 1 || got[0] != open {
		t.Errorf("exploring from the person = %v, want only %q", got, open)
	}
}
