package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/censor/gold"
	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

const (
	runA = "aaaaaaaa-0000-0000-0000-000000000001"
	runB = "aaaaaaaa-0000-0000-0000-000000000002"
	runC = "aaaaaaaa-0000-0000-0000-000000000003"
	runD = "aaaaaaaa-0000-0000-0000-000000000004"
)

// hit is one passage of a staged answer.
type hit struct {
	doc      string
	distance float64 // 0 for a full-text-only passage
}

// searchTK answers every document in docs as in force, and each query with its staged hits.
func searchTK(t *testing.T, docs []string, answers map[string][]hit) (*tk.Client, *[]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/me":
			fmt.Fprint(w, `{"user_id":"u1","display_name":"","first_name":"","last_name":"","role":"admin","language":null}`)
		case r.URL.Path == "/api/v1/version":
			fmt.Fprint(w, `{"version":"abc1234","search":{"vector_max_distance":0.55,"reranking":true,"rerank_top_n":40,"rerank_timeout_ms":1500}}`)
		case strings.HasPrefix(r.URL.Path, "/api/v1/documents/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/documents/")
			found := false
			for _, d := range docs {
				found = found || d == id
			}
			if !found {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"error":"no such document","code":"document_hidden"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(detail(id, id, nil))
		case r.URL.Path == "/api/v1/search":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			bodies = append(bodies, body)
			mu.Unlock()
			results := []search.Result{}
			for i, h := range answers[fmt.Sprint(body["query"])] {
				res := search.Result{DocumentID: h.doc, ChunkIndex: i, Content: "x", Score: 1 / float64(i+1),
					Title: h.doc, Valid: true, Approved: true, Status: "approved", GraphStatus: "ok", ChunkCount: 3}
				if h.distance > 0 {
					res.VectorDistance = ptr(h.distance)
				}
				if i == 0 {
					res.RerankScore = ptr(0.9) // a reranked answer decodes strictly too
				}
				results = append(results, res)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"count": len(results), "results": results, "truncated": false})
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := tk.New(tk.Config{Instance: "prod", BaseURL: srv.URL, Token: "ks_test", ReadInterval: 1, SearchInterval: 1})
	if err != nil {
		t.Fatal(err)
	}
	return c, &bodies
}

func TestRun_MeasuresRecallMRRAndFalsePositives(t *testing.T) {
	set := gold.Set{Instance: "prod", Questions: []gold.Question{
		// first: A is the first document.
		{ID: "first", Question: "q1", Category: gold.CategoryFact, Expect: []string{runA}},
		// second: two passages of B count once, so A is the second document.
		{ID: "second", Question: "q2", Category: gold.CategoryFact, Expect: []string{runA}},
		// any of two expected documents counts.
		{ID: "either", Question: "q3", Category: gold.CategoryDecision, Expect: []string{runC, runA}},
		// not among the answers at all.
		{ID: "missed", Question: "q4", Category: gold.CategoryDecision, Expect: []string{runD}},
		// TK must not answer: a close first hit is a false positive, a far one is not.
		{ID: "none-strong", Question: "q5", Category: gold.CategoryTerm, ExpectNone: true},
		{ID: "none-weak", Question: "q6", Category: gold.CategoryTerm, ExpectNone: true},
		// kept back from an everyday run.
		{ID: "held", Question: "q7", Category: gold.CategoryFact, Expect: []string{runA}, Holdout: true},
		// its only document is gone: not asked, counted as orphaned.
		{ID: "orphan", Question: "q8", Category: gold.CategoryFailure, Expect: []string{"aaaaaaaa-0000-0000-0000-00000000dead"}},
	}}
	c, bodies := searchTK(t, []string{runA, runB, runC, runD}, map[string][]hit{
		"q1": {{runA, 0.2}, {runB, 0.3}},
		"q2": {{runB, 0.2}, {runB, 0.25}, {runA, 0.3}},
		"q3": {{runB, 0.2}, {runD, 0.3}, {runC, 0.4}},
		"q4": {{runA, 0.2}},
		"q5": {{runB, 0.45}},
		"q6": {{runB, 0.58}, {runA, 0}},
	})
	r, err := Run(context.Background(), c, set, "gold.yaml", []byte("raw"), DefaultRunConfig(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if r.TKVersion != "abc1234" || r.Orphaned != 1 || r.HeldBack != 1 || r.NotVisible != 0 {
		t.Errorf("header = version %q, orphaned %d, held back %d", r.TKVersion, r.Orphaned, r.HeldBack)
	}
	if r.Search == nil || !r.Search.Reranking || r.Search.RerankTopN != 40 {
		t.Errorf("the run does not record that reranking was on: %+v", r.Search)
	}
	ranks := map[string]int{}
	for _, q := range r.Questions {
		ranks[q.ID] = q.Rank
	}
	for id, want := range map[string]int{"first": 1, "second": 2, "either": 3, "missed": 0} {
		if ranks[id] != want {
			t.Errorf("%s: rank %d, want %d", id, ranks[id], want)
		}
	}
	o := r.Overall
	// Four questions with ranks 1, 2, 3, none.
	want := Metrics{Questions: 4, Recall1: 0.25, Recall3: 0.75, Recall10: 0.75, MRR: 0.458,
		NoneQuestions: 2, FalsePositives: 1, FalsePositiveRate: 0.5, Searches: 6}
	o.LatencyMedianMS, o.LatencyP95MS = 0, 0
	if o != want {
		t.Errorf("overall = %+v\n     want %+v", o, want)
	}
	if m := r.ByCategory[gold.CategoryDecision]; m.Questions != 2 || m.Recall3 != 0.5 || m.MRR != 0.167 {
		t.Errorf("decision = %+v", m)
	}
	if _, ok := r.ByCategory[gold.CategoryFailure]; ok {
		t.Error("a category whose only question was not asked has metrics")
	}
	if len(*bodies) != 6 {
		t.Errorf("%d searches, want 6 (held back and orphaned not asked)", len(*bodies))
	}
	for _, b := range *bodies {
		if b["evaluation"] != true || b["limit"] != float64(50) {
			t.Errorf("search body = %v, want evaluation true and limit 50", b)
		}
	}
}

func TestRun_HoldoutOnRequest(t *testing.T) {
	set := gold.Set{Instance: "prod", Questions: []gold.Question{
		{ID: "held", Question: "q", Category: gold.CategoryFact, Expect: []string{runA}, Holdout: true},
	}}
	c, _ := searchTK(t, []string{runA}, map[string][]hit{"q": {{runA, 0.2}}})
	cfg := DefaultRunConfig()
	cfg.Holdout = true
	r, err := Run(context.Background(), c, set, "gold.yaml", nil, cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	if r.HeldBack != 0 || r.Overall.Questions != 1 || r.Overall.Recall1 != 1 {
		t.Errorf("with holdout: %+v", r.Overall)
	}
}

func TestPercentile(t *testing.T) {
	values := []float64{50, 10, 40, 20, 30, 60, 70, 80, 90, 100}
	if got := percentile(values, 0.5); got != 50 {
		t.Errorf("median = %v, want 50", got)
	}
	if got := percentile(values, 0.95); got != 100 {
		t.Errorf("p95 = %v, want 100", got)
	}
	if got := percentile(nil, 0.5); got != 0 {
		t.Errorf("empty = %v", got)
	}
}
