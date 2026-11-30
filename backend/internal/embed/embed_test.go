package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeTEI returns `dim`-length vectors, one per input.
func fakeTEI(t *testing.T, dim int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		out := make([][]float32, len(req.Inputs))
		for i := range out {
			v := make([]float32, dim)
			for j := range v {
				v[j] = float32(j) / float32(dim)
			}
			out[i] = v
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
}

func TestEmbedOK(t *testing.T) {
	srv := fakeTEI(t, 1024)
	defer srv.Close()

	c := New(srv.URL, 1024)
	vecs, err := c.Embed(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(vecs) != 3 || len(vecs[0]) != 1024 {
		t.Fatalf("got %d vectors of dim %d", len(vecs), len(vecs[0]))
	}
}

func TestEmbedEmptyDoesNotCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("service must not be called for empty input")
	}))
	defer srv.Close()

	c := New(srv.URL, 1024)
	vecs, err := c.Embed(context.Background(), nil)
	if err != nil || vecs != nil {
		t.Fatalf("empty: want nil,nil got %v,%v", vecs, err)
	}
}

func TestEmbedDimensionMismatch(t *testing.T) {
	srv := fakeTEI(t, 512) // wrong dim
	defer srv.Close()

	c := New(srv.URL, 1024)
	if _, err := c.Embed(context.Background(), []string{"a"}); err == nil {
		t.Fatal("expected dimension mismatch error")
	}
}

// TestEmbedSplitsOversizedBatch guards against a bug where a document with
// more than maxBatchSize chunks (e.g. two long "Regelungsmatrix" reference
// documents that produced 41 and 15 chunks) sent them all in one /embed
// call, which TEI rejects with a 422 ("batch size N > maximum allowed batch
// size 32") — encountered live while re-migrating those two documents.
func TestEmbedSplitsOversizedBatch(t *testing.T) {
	var calls [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		if len(req.Inputs) > 32 {
			http.Error(w, `{"error":"batch size too large","error_type":"Validation"}`, http.StatusUnprocessableEntity)
			return
		}
		calls = append(calls, req.Inputs)
		out := make([][]float32, len(req.Inputs))
		for i := range out {
			out[i] = []float32{float32(len(calls)), float32(i)} // identifies call+position
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()

	texts := make([]string, 41)
	for i := range texts {
		texts[i] = "chunk"
	}

	c := New(srv.URL, 2)
	vecs, err := c.Embed(context.Background(), texts)
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(vecs) != 41 {
		t.Fatalf("got %d vectors, want 41", len(vecs))
	}
	if len(calls) != 2 || len(calls[0]) != 32 || len(calls[1]) != 9 {
		t.Fatalf("want 2 calls of 32+9, got %d calls: %v", len(calls), lens(calls))
	}
	// Order must survive the split: vector i must come from call
	// (i/32)+1, position i%32 - not just "41 vectors, any order".
	if vecs[0][0] != 1 || vecs[0][1] != 0 {
		t.Fatalf("first vector should be call 1 position 0, got %v", vecs[0])
	}
	if vecs[40][0] != 2 || vecs[40][1] != 8 {
		t.Fatalf("last vector should be call 2 position 8, got %v", vecs[40])
	}
}

func lens(batches [][]string) []int {
	out := make([]int, len(batches))
	for i, b := range batches {
		out[i] = len(b)
	}
	return out
}

func TestEmbedNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "model overloaded", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := New(srv.URL, 1024)
	if _, err := c.Embed(context.Background(), []string{"a"}); err == nil {
		t.Fatal("expected error on non-200")
	}
}

// TestEmbedRequestsNoTruncate is the actual regression test for
// the request sent to the embedding service must
// ask it to reject an over-limit input, not silently cut it down to size.
func TestEmbedRequestsNoTruncate(t *testing.T) {
	var gotTruncate *bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Truncate bool `json:"truncate"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		gotTruncate = &req.Truncate
		_ = json.NewEncoder(w).Encode([][]float32{{0}})
	}))
	defer srv.Close()

	c := New(srv.URL, 1)
	if _, err := c.Embed(context.Background(), []string{"a"}); err != nil {
		t.Fatalf("embed: %v", err)
	}
	if gotTruncate == nil || *gotTruncate {
		t.Fatalf("want truncate:false sent to the embedding service, got %v", gotTruncate)
	}
}

// TestEmbedIsolatesOversizedChunk is the batch-isolation regression test for
// when a batch of several chunks is rejected as a token-limit
// validation error, Embed must identify exactly WHICH chunk (by index into
// the original slice, not just within its sub-batch) is responsible, rather
// than reporting only "the batch failed".
func TestEmbedIsolatesOversizedChunk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		for _, in := range req.Inputs {
			if in == "too-long" {
				http.Error(w, `{"error":"inputs must have less than 4096 tokens. Given: 9001","error_type":"Validation"}`, http.StatusUnprocessableEntity)
				return
			}
		}
		out := make([][]float32, len(req.Inputs))
		for i := range out {
			out[i] = []float32{0}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()

	c := New(srv.URL, 1)
	texts := []string{"fine", "also fine", "too-long", "fine again"}
	_, err := c.Embed(context.Background(), texts)
	if err == nil {
		t.Fatal("expected an error")
	}
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("want *TooLargeError, got %T: %v", err, err)
	}
	if tooLarge.Index != 2 {
		t.Fatalf("want index 2 (the actual oversized chunk), got %d", tooLarge.Index)
	}
}

// TestEmbedDoesNotMisattributeUnrelatedFailure guards the flip side of the
// isolation logic above: a batch failure that is NOT a token-limit
// validation error (a transient 503, say) must never be reported as if some
// specific chunk were too large — that would misdirect whoever reads the
// error into shortening a chunk that was never the problem.
func TestEmbedDoesNotMisattributeUnrelatedFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "model overloaded", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := New(srv.URL, 1)
	_, err := c.Embed(context.Background(), []string{"a", "b", "c"})
	if err == nil {
		t.Fatal("expected an error")
	}
	var tooLarge *TooLargeError
	if errors.As(err, &tooLarge) {
		t.Fatalf("a 503 must not be reported as TooLargeError, got %v", tooLarge)
	}
}

func TestMaxInputTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"max_input_length": 4096})
	}))
	defer srv.Close()

	c := New(srv.URL+"/embed", 1024)
	got, err := c.MaxInputTokens(context.Background())
	if err != nil {
		t.Fatalf("MaxInputTokens: %v", err)
	}
	if got != 4096 {
		t.Fatalf("got %d, want 4096", got)
	}
}

func TestTokenCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tokenize" {
			http.NotFound(w, r)
			return
		}
		// TEI returns one token array per input; five tokens here.
		_, _ = w.Write([]byte(`[[{"id":0},{"id":1},{"id":2},{"id":3},{"id":4}]]`))
	}))
	defer srv.Close()

	c := New(srv.URL+"/embed", 1024)
	got, err := c.TokenCount(context.Background(), "hello world")
	if err != nil {
		t.Fatalf("TokenCount: %v", err)
	}
	if got != 5 {
		t.Fatalf("got %d, want 5", got)
	}
}

// A service that refuses a batch as a whole (a per-request limit) but accepts
// every input alone yields one vector per input instead of an error that the
// index queue would retry forever.
func TestEmbedFallsBackToSingleInputsOnBatchWideLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Inputs []string `json:"inputs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Inputs) > 1 {
			http.Error(w, `{"error":"batch exceeds the token limit","error_type":"Validation"}`, http.StatusUnprocessableEntity)
			return
		}
		_ = json.NewEncoder(w).Encode([][]float32{{1}})
	}))
	defer srv.Close()

	vectors, err := New(srv.URL, 1).Embed(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("err = %v, want vectors", err)
	}
	if len(vectors) != 3 {
		t.Fatalf("got %d vectors, want 3", len(vectors))
	}
}
