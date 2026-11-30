// Package embed talks to the embedding service (Text Embeddings Inference,
// serving BGE-M3). It turns text chunks into dense vectors for pgvector. The
// service runs in the Compose stack; calls are synchronous, made during ingest.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxBatchSize is TEI's own default --max-client-batch-size (we don't
// override it in the compose command, so this is the effective limit): a
// single /embed call above this many inputs is rejected outright with a 422.
// A document long enough to chunk into more than this many pieces (~32,000
// runes at the default KS_CHUNK_SIZE) needs more than one call.
const maxBatchSize = 32

// Client is a thin HTTP client for the TEI /embed endpoint.
type Client struct {
	url  string
	dim  int
	http *http.Client
}

// New builds a Client. url is the full /embed endpoint; dim is the expected
// vector length (validated on every response so a model/config mismatch fails
// loudly instead of corrupting the index). Info/TokenCount derive the
// service's other endpoints (/info, /tokenize) from the same url.
func New(url string, dim int) *Client {
	return &Client{
		url:  url,
		dim:  dim,
		http: &http.Client{Timeout: 120 * time.Second},
	}
}

// baseURL strips the /embed suffix so Info/TokenCount can hit the service's
// other endpoints at the same host.
func (c *Client) baseURL() string {
	return strings.TrimSuffix(c.url, "/embed")
}

// teiRequest matches the TEI /embed request body: inputs may be one string or
// a batch. We always send a batch.
//
// Truncate is always false: sending true (the previous behavior) told the
// service to silently cut any input over its own token limit down to size
// instead of rejecting it — the stored chunk (document_chunks.content, full
// text, still findable via full-text search) and its embedding vector would
// then quietly stop matching each other, with vector search "seeing" less
// than what's actually indexed and no record anywhere that this happened.
// Verified empirically against the actual
// running TEI container: an explicit `truncate: false` in the request is
// honored even though the service itself is started with --auto-truncate
// (that flag only changes the DEFAULT when a request omits the field) — a
// too-long single input reliably gets a 422 back instead.
type teiRequest struct {
	Inputs   []string `json:"inputs"`
	Truncate bool     `json:"truncate"`
}

// TooLargeError means one specific input was rejected by the embedding
// service as a validation failure (too many tokens) — isolated by retrying a
// failed batch one input at a time (see embedBatch), so a caller can report
// exactly which chunk is responsible instead of a token count for an entire
// multi-chunk batch. Index is the input's position in the slice originally
// passed to Embed.
type TooLargeError struct {
	Index   int
	Message string
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("input %d rejected by the embedding service: %s", e.Index, e.Message)
}

// statusError is a non-200 response from the embedding service, carrying the
// status code so embedBatch can tell a per-input validation failure (422,
// occasionally 413 — worth isolating to a specific chunk) apart from anything
// else (the service down, overloaded, a transient network error) — which is
// never this specific input's fault and must never be mislabeled as such.
type statusError struct {
	Code int
	Body string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("embedding service status %d: %s", e.Code, e.Body)
}

func isValidationError(err error) bool {
	var se *statusError
	return errors.As(err, &se) && (se.Code == http.StatusUnprocessableEntity || se.Code == http.StatusRequestEntityTooLarge)
}

// Embed returns one vector per input text, in the same order. An empty input
// slice returns an empty result without calling the service. Inputs beyond
// maxBatchSize are split across multiple sequential calls — the service
// rejects a single call over its own batch limit outright.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}

	vectors := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += maxBatchSize {
		end := min(start+maxBatchSize, len(texts))
		batch, err := c.embedBatch(ctx, texts[start:end])
		if err != nil {
			var tooLarge *TooLargeError
			if errors.As(err, &tooLarge) {
				tooLarge.Index += start // batch-local -> caller's index into texts
			}
			return nil, err
		}
		vectors = append(vectors, batch...)
	}
	return vectors, nil
}

// embedBatch makes one /embed call for up to maxBatchSize texts. If the batch
// is rejected specifically as a validation failure (isValidationError), it
// retries each input alone (bounded by maxBatchSize, and only on this
// already-rare failure path) to identify which one is actually responsible,
// so the caller gets a *TooLargeError naming a specific chunk rather than a
// token count for the whole batch. Any other kind of failure (the service
// down, a transient network error, a dimension mismatch) is returned
// unchanged — never misattributed to a specific input it may have nothing to
// do with. If no single input reproduces a validation failure alone (a
// batch-wide limit, not a per-input one), the vectors from those single calls
// are returned.
func (c *Client) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	vectors, err := c.doEmbed(ctx, texts)
	if err == nil {
		return vectors, nil
	}
	if !isValidationError(err) {
		return nil, err
	}
	if len(texts) == 1 {
		return nil, &TooLargeError{Index: 0, Message: err.Error()}
	}
	one := make([][]float32, 0, len(texts))
	for i, text := range texts {
		v, oneErr := c.doEmbed(ctx, []string{text})
		if oneErr == nil && len(v) == 1 {
			one = append(one, v[0])
			continue
		}
		if oneErr == nil {
			return nil, fmt.Errorf("embedding service returned %d vectors for 1 input", len(v))
		}
		if isValidationError(oneErr) {
			return nil, &TooLargeError{Index: i, Message: oneErr.Error()}
		}
		return nil, oneErr
	}
	// Every input passes alone: the service limits the batch as a whole (tokens
	// or bytes per request), not any one input. The vectors just computed one by
	// one are the answer; returning the batch error would have the index queue
	// retry the same batch forever.
	return one, nil
}

// doEmbed is the actual /embed HTTP call, for exactly the given inputs.
func (c *Client) doEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	body, err := json.Marshal(teiRequest{Inputs: texts, Truncate: false})
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call embedding service: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &statusError{Code: resp.StatusCode, Body: string(bytes.TrimSpace(snippet))}
	}

	var vectors [][]float32
	if err := json.NewDecoder(resp.Body).Decode(&vectors); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if len(vectors) != len(texts) {
		return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(vectors), len(texts))
	}
	for i, v := range vectors {
		if len(v) != c.dim {
			return nil, fmt.Errorf("embedding %d has dimension %d, want %d", i, len(v), c.dim)
		}
	}
	return vectors, nil
}

// teiInfo is the subset of TEI's /info response this package uses.
type teiInfo struct {
	MaxInputLength int `json:"max_input_length"`
}

// MaxInputTokens queries the embedding service's own configured token limit
// (TEI's /info endpoint) — the authoritative value, never duplicated into our
// own config where it could drift out of sync unnoticed.
func (c *Client) MaxInputTokens(ctx context.Context) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+"/info", nil)
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("call embedding service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, fmt.Errorf("embedding service /info status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	var info teiInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return 0, fmt.Errorf("decode /info response: %w", err)
	}
	return info.MaxInputLength, nil
}

// TokenCount asks the embedding service's own tokenizer (TEI's /tokenize
// endpoint) how many tokens text encodes to. This is the real measurement,
// not a characters-per-token guess — no such ratio is reliable across
// scripts (dense non-Latin text needs far more tokens per character than
// English/German), which is why the service itself counts.
func (c *Client) TokenCount(ctx context.Context, text string) (int, error) {
	body, err := json.Marshal(struct {
		Inputs string `json:"inputs"`
	}{Inputs: text})
	if err != nil {
		return 0, fmt.Errorf("marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+"/tokenize", bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("call embedding service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, fmt.Errorf("embedding service /tokenize status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	// One token array per input; we send exactly one input. Each element's
	// own shape doesn't matter here, only how many there are.
	var batches [][]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&batches); err != nil {
		return 0, fmt.Errorf("decode /tokenize response: %w", err)
	}
	if len(batches) != 1 {
		return 0, fmt.Errorf("tokenize response batch count mismatch: got %d, want 1", len(batches))
	}
	return len(batches[0]), nil
}

// VectorLiteral formats a vector as the pgvector text representation, e.g.
// "[0.1,0.2,0.3]", for use with a ::vector cast in SQL.
func VectorLiteral(v []float32) string {
	var b strings.Builder
	b.Grow(len(v)*8 + 2)
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(f), 'f', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}
