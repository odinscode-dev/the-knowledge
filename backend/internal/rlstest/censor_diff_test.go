package rlstest

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/censor/eval"
	"github.com/odinscode-dev/the-knowledge/internal/censor/gold"
	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// diffAxis is the direction every query of this test is embedded to. The other tests' chunks
// lie far from it (the shared stub embeds along the diagonal, seeded axes are others), so
// only the chunks seeded here come near.
const diffAxis = 777

// axisEmbedder embeds every text as the unit vector along diffAxis.
func axisEmbedder(t *testing.T) *embed.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		out := make([][]float32, len(req.Inputs))
		for i := range out {
			v := make([]float32, embedDim)
			v[diffAxis-1] = 1
			out[i] = v
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return embed.New(srv.URL, embedDim)
}

// seedChunkAt stores a passage whose vector lies at cosine distance d from diffAxis: the axis
// plus s times the diagonal, s found by bisection.
func seedChunkAt(t *testing.T, docID, content string, d float64) {
	t.Helper()
	n := float64(embedDim)
	cos := func(s float64) float64 { return (1 + s) / math.Sqrt((1+s)*(1+s)+(n-1)*s*s) }
	lo, hi := 0.0, 1.0
	for range 100 {
		mid := (lo + hi) / 2
		if 1-cos(mid) < d {
			lo = mid
		} else {
			hi = mid
		}
	}
	s := (lo + hi) / 2
	if _, err := adminDB.Pool().Exec(ctx(), `
		insert into public.document_chunks (document_id, chunk_index, content, embedding)
		select $1::uuid, 0, $2,
		       ('[' || string_agg(case when g = $3 then (1 + $4::float8)::text else $4::float8::text end, ',' order by g) || ']')::vector
		from generate_series(1, $5::int) g
	`, docID, content, diffAxis, s, embedDim); err != nil {
		t.Fatalf("seed chunk at %v: %v", d, err)
	}
}

// instanceWithCutoff serves the real API with the vector cutoff set to cutoff (0: default).
func instanceWithCutoff(t *testing.T, cutoff float64) string {
	t.Helper()
	const secret = "test-secret-test-secret-test-secret"
	cfg := config.Load()
	cfg.JWTSecret = secret
	cfg.JWTIssuer = "test"
	cfg.BackupDir = t.TempDir()
	cfg.RateLimitEnabled = false
	embedder := axisEmbedder(t)
	searchSvc := search.New(testDB, embedder, slog.Default(), 4, 50)
	if cutoff > 0 {
		if err := searchSvc.SetVectorMaxDistance(cutoff); err != nil {
			t.Fatal(err)
		}
	}
	handler := httpapi.New(cfg, slog.Default(), testDB, auth.NewAuthenticator(testDB, auth.NewSigner(secret, "test", time.Hour)),
		ingest.New(testDB, embedder, nil, nil, nil, slog.Default(), 1000, 100, 800), searchSvc, nil, nil, nil, qualityRecorder(t)).Handler
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestCensorDiff_DegradedCutoffShows: the same gold set run against an
// instance and against one with a tighter vector cutoff; the diff names exactly the questions
// whose documents fell past the cutoff.
func TestCensorDiff_DegradedCutoffShows(t *testing.T) {
	requireDB(t)
	reader := newUser(t, "admin")
	token, err := insertToken(t, reader, []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	public := reservedDeptID(t, "public")
	near := newDocument(t, "diff: near", reader, true, public)
	middle := newDocument(t, "diff: middle", reader, true, public)
	far := newDocument(t, "diff: far", reader, true, public)
	// No word of the questions is in the passages: only the vector arm finds them.
	seedChunkAt(t, near, "Lorem eins", 0.30)
	seedChunkAt(t, middle, "Lorem zwei", 0.35)
	seedChunkAt(t, far, "Lorem drei", 0.40)

	set := gold.Set{Instance: "test", Questions: []gold.Question{
		{ID: "near", Question: "quarzsonde nah", Category: gold.CategoryFact, Expect: []string{near}},
		{ID: "middle", Question: "quarzsonde mittel", Category: gold.CategoryFact, Expect: []string{middle}},
		{ID: "far", Question: "quarzsonde fern", Category: gold.CategoryTerm, Expect: []string{far}},
	}}
	run := func(url string) eval.RunResult {
		t.Helper()
		c, err := tk.New(tk.Config{Instance: "test", BaseURL: url, Token: token, ReadInterval: 1, SearchInterval: 1})
		if err != nil {
			t.Fatal(err)
		}
		r, err := eval.Run(context.Background(), c, set, "gold.yaml", []byte("set"), eval.DefaultRunConfig(), "test")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	before := run(instanceWithCutoff(t, 0))
	after := run(instanceWithCutoff(t, 0.32))

	if before.Overall.Recall10 != 1 {
		t.Fatalf("the default cutoff should find all three: %+v", before.Overall)
	}
	d := eval.Compare(before, after)
	changes := map[string]eval.Change{}
	for _, q := range d.Questions {
		changes[q.ID] = q.Change
	}
	want := map[string]eval.Change{"near": eval.ChangeSame, "middle": eval.ChangeWorse, "far": eval.ChangeWorse}
	if fmt.Sprint(changes) != fmt.Sprint(want) {
		t.Errorf("changes = %v, want %v", changes, want)
	}
	// The runs record the instances' ranking, so the diff names the changed cutoff.
	if d.Worse != 2 || d.Better != 0 || len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "vector cutoff 0.55 and RRF, reranking off, vector cutoff 0.32") {
		t.Errorf("diff = %d worse, %d better, warnings %v", d.Worse, d.Better, d.Warnings)
	}
	if before.Search == nil || before.Search.Reranking || after.Search == nil || after.Search.VectorMaxDistance != 0.32 {
		t.Errorf("runs do not record the ranking: %+v / %+v", before.Search, after.Search)
	}
	if after.Overall.Recall10 >= before.Overall.Recall10 || !strings.HasPrefix(fmt.Sprint(after.Overall.Recall10), "0.33") {
		t.Errorf("recall@10 %v → %v, want 1 → 1/3", before.Overall.Recall10, after.Overall.Recall10)
	}
}
