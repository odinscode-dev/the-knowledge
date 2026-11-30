package rerank

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTEI answers /rerank like TEI: a score per text (here: its length, so the
// expected order is obvious), sorted by score, and records the requests.
func fakeTEI(t *testing.T) (*httptest.Server, *[]teiRequest) {
	t.Helper()
	var mu sync.Mutex
	var reqs []teiRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req teiRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		if len(req.Texts) > maxBatchSize {
			http.Error(w, "batch too large", http.StatusUnprocessableEntity)
			return
		}
		// Sorted by score, highest first, as TEI does.
		var b strings.Builder
		b.WriteString("[")
		order := make([]int, len(req.Texts))
		for i := range order {
			order[i] = i
		}
		for i := range order {
			for j := i + 1; j < len(order); j++ {
				if len(req.Texts[order[j]]) > len(req.Texts[order[i]]) {
					order[i], order[j] = order[j], order[i]
				}
			}
		}
		for k, i := range order {
			if k > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"index":%d,"score":%d}`, i, len(req.Texts[i]))
		}
		b.WriteString("]")
		fmt.Fprint(w, b.String())
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs
}

func TestRerank_scoresInInputOrder(t *testing.T) {
	srv, reqs := fakeTEI(t)
	scores, err := New(srv.URL+"/rerank").Rerank(context.Background(), "q", []string{"aa", "a", "aaaa"})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(scores) != "[2 1 4]" {
		t.Errorf("scores %v, want [2 1 4]", scores)
	}
	got := (*reqs)[0]
	if got.Query != "q" || !got.Truncate || got.RawScores || got.ReturnText {
		t.Errorf("unexpected request %+v", got)
	}
}

func TestRerank_splitsIntoBatches(t *testing.T) {
	srv, reqs := fakeTEI(t)
	texts := make([]string, 70)
	for i := range texts {
		texts[i] = strings.Repeat("x", i+1)
	}
	scores, err := New(srv.URL).Rerank(context.Background(), "q", texts)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range scores {
		if s != float64(i+1) {
			t.Fatalf("score %d = %v, want %d", i, s, i+1)
		}
	}
	if len(*reqs) != 3 {
		t.Errorf("want 3 calls (32+32+6), got %d", len(*reqs))
	}
}

func TestRerank_errors(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"status": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "overloaded", http.StatusServiceUnavailable)
		},
		"not json":    func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") },
		"wrong shape": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"index":0,"score":1}`) },
		"too few":     func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"index":0,"score":0.5}]`) },
		"repeated index": func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `[{"index":0,"score":0.5},{"index":0,"score":0.4}]`)
		},
		"out of range": func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `[{"index":0,"score":0.5},{"index":2,"score":0.4}]`)
		},
		"missing score": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"index":0,"score":0.5},{"index":1}]`) },
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			if _, err := New(srv.URL).Rerank(context.Background(), "q", []string{"a", "b"}); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestRerank_honoursTheDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := New(srv.URL).Rerank(ctx, "q", []string{"a"}); err == nil {
		t.Fatal("want a timeout error")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v, the deadline was not honoured", took)
	}
}
