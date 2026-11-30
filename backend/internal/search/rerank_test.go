package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/rerank"
)

// rrfResults is a fused list as the database returns it, best RRF first.
func rrfResults(n int) []Result {
	out := make([]Result, n)
	for i := range out {
		out[i] = Result{DocumentID: fmt.Sprintf("d%d", i), Title: fmt.Sprintf("T%d", i), Content: fmt.Sprintf("c%d", i), Score: 1 / float64(i+61)}
	}
	return out
}

func ids(rs []Result) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = r.DocumentID
	}
	return strings.Join(parts, ",")
}

// testService is a Service with only what the reranking stage needs, and its log.
func testService() (*Service, *bytes.Buffer) {
	var log bytes.Buffer
	return &Service{logger: slog.New(slog.NewTextHandler(&log, nil)), vectorMaxDistance: DefaultVectorMaxDistance}, &log
}

// teiServer answers /rerank with the given score per text ("T<i>\n\nc<i>" -> scores[i]),
// sorted by score as TEI does.
func teiServer(t *testing.T, scores map[string]float64) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query string   `json:"query"`
			Texts []string `json:"texts"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seen = append(seen, req.Texts...)
		type rank struct {
			Index int     `json:"index"`
			Score float64 `json:"score"`
		}
		out := make([]rank, len(req.Texts))
		for i, text := range req.Texts {
			out[i] = rank{Index: i, Score: scores[text]}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestApplyRerank_offKeepsTheRRFOrder(t *testing.T) {
	s, _ := testService()
	got := s.applyRerank(context.Background(), "q", rrfResults(5), 3)
	if ids(got) != "d0,d1,d2" {
		t.Errorf("got %s", ids(got))
	}
	for _, r := range got {
		if r.RerankScore != nil {
			t.Errorf("rerank score set while off: %+v", r)
		}
	}
	if s.fetchLimit(10) != 10 {
		t.Errorf("fetch limit changed while off: %d", s.fetchLimit(10))
	}
	if st := s.Settings(); st.Reranking || st.RerankTopN != 0 {
		t.Errorf("settings say reranking: %+v", st)
	}
}

func TestApplyRerank_reordersTheTopAndKeepsTheRest(t *testing.T) {
	srv, seen := teiServer(t, map[string]float64{
		"T0\n\nc0": 0.1, "T1\n\nc1": 0.9, "T2\n\nc2": 0.5, "T3\n\nc3": 0.5,
	})
	s, _ := testService()
	s.SetReranker(rerank.New(srv.URL+"/rerank"), 4, time.Second)
	if s.fetchLimit(3) != 4 || s.fetchLimit(10) != 10 {
		t.Errorf("fetch limit %d/%d, want 4/10", s.fetchLimit(3), s.fetchLimit(10))
	}

	got := s.applyRerank(context.Background(), "q", rrfResults(6), 6)
	// d2 and d3 tie: RRF order breaks it. d4, d5 lie below the top 4 and keep their places.
	if ids(got) != "d1,d2,d3,d0,d4,d5" {
		t.Fatalf("got %s", ids(got))
	}
	if got[0].RerankScore == nil || *got[0].RerankScore != 0.9 || got[4].RerankScore != nil {
		t.Errorf("rerank scores not recorded as expected: %v / %v", got[0].RerankScore, got[4].RerankScore)
	}
	if got[0].Score != 1.0/62 {
		t.Errorf("the RRF score must stay: %v", got[0].Score)
	}
	if len(*seen) != 4 || (*seen)[0] != "T0\n\nc0" {
		t.Errorf("reranker saw %q, want the top 4 with their titles", *seen)
	}

	if got := s.applyRerank(context.Background(), "q", rrfResults(6), 2); ids(got) != "d1,d2" {
		t.Errorf("not cut to the limit after reordering: %s", ids(got))
	}
}

func TestApplyRerank_fallsBackToRRF(t *testing.T) {
	slow := func(w http.ResponseWriter, r *http.Request) {
		// Read the body first: only then does the server notice the client
		// hanging up and cancel r.Context().
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}
	cases := map[string]http.HandlerFunc{
		"error":     func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "down", http.StatusBadGateway) },
		"malformed": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"index":0}]`) },
		"timeout":   slow,
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			s, log := testService()
			s.SetReranker(rerank.New(srv.URL), 40, 100*time.Millisecond)

			start := time.Now()
			for range 3 {
				got := s.applyRerank(context.Background(), "q", rrfResults(5), 3)
				if ids(got) != "d0,d1,d2" {
					t.Fatalf("got %s, want the RRF order", ids(got))
				}
				for _, r := range got {
					if r.RerankScore != nil {
						t.Fatalf("rerank score on a fallback: %+v", r)
					}
				}
			}
			if took := time.Since(start); took > 3*time.Second {
				t.Errorf("three fallbacks took %v: the timeout is not applied", took)
			}
			// One incident, one log line.
			if n := strings.Count(log.String(), "reranking failed"); n != 1 {
				t.Errorf("logged %d times, want once per incident:\n%s", n, log)
			}
		})
	}
}

func TestApplyRerank_logsRecoveryAndTheNextIncident(t *testing.T) {
	failing := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `[{"index":1,"score":0.9},{"index":0,"score":0.1}]`)
	}))
	defer srv.Close()
	s, log := testService()
	s.SetReranker(rerank.New(srv.URL), 40, time.Second)

	s.applyRerank(context.Background(), "q", rrfResults(2), 2)
	s.applyRerank(context.Background(), "q", rrfResults(2), 2)
	failing = false
	if got := s.applyRerank(context.Background(), "q", rrfResults(2), 2); ids(got) != "d1,d0" {
		t.Fatalf("got %s after recovery", ids(got))
	}
	failing = true
	s.applyRerank(context.Background(), "q", rrfResults(2), 2)

	out := log.String()
	if strings.Count(out, "reranking failed") != 2 || strings.Count(out, "reranking works again") != 1 {
		t.Errorf("want two incidents and one recovery logged:\n%s", out)
	}
	if !strings.Contains(out, "searches_without=2") {
		t.Errorf("recovery does not count the searches without reranking:\n%s", out)
	}
}

func TestSetReranker_defaultsAndSettings(t *testing.T) {
	s, _ := testService()
	s.SetReranker(rerank.New("http://x/rerank"), 0, 0)
	st := s.Settings()
	if !st.Reranking || st.RerankTopN != DefaultRerankTopN || st.RerankTimeoutMS != DefaultRerankTimeout.Milliseconds() {
		t.Errorf("defaults not applied: %+v", st)
	}
	s.SetReranker(rerank.New("http://x/rerank"), 10_000, time.Second)
	if s.Settings().RerankTopN != maxRerankTopN {
		t.Errorf("top N not capped: %+v", s.Settings())
	}
	s.SetReranker(nil, 10, time.Second)
	if s.Settings().Reranking {
		t.Error("a nil reranker must leave reranking off")
	}
}
