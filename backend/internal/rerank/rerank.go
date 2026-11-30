// Package rerank talks to a cross-encoder reranking service (Text Embeddings
// Inference serving BAAI/bge-reranker-v2-m3). Given a query and
// candidate passages it scores how well each passage answers the query, read
// together with the query — a finer signal than the separate query and
// passage embeddings the vector arm compares. internal/search uses it,
// optionally, to reorder the top of the fused hybrid ranking.
package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"golang.org/x/sync/errgroup"
)

// maxBatchSize is TEI's default --max-client-batch-size, which also bounds
// how many texts one /rerank call may carry (same limit as the embed client,
// internal/embed): above it the service answers 422.
const maxBatchSize = 32

// Client is a thin HTTP client for the TEI /rerank endpoint.
type Client struct {
	url  string
	http *http.Client
}

// New builds a Client; url is the full /rerank endpoint. The HTTP timeout is
// only a backstop — the caller bounds each call with its own, much shorter
// context deadline (KS_RERANK_TIMEOUT).
func New(url string) *Client {
	return &Client{url: url, http: &http.Client{Timeout: 30 * time.Second}}
}

// teiRequest is the TEI /rerank request body. Truncate is true, unlike the
// embed client's: there a silently shortened input would make a stored vector
// disagree with its stored text, here the score is used once and thrown
// away, and an over-long passage scored on its beginning beats losing the
// reranking for the whole query to a 422. RawScores false gives sigmoid
// scores in [0, 1], comparable across queries.
type teiRequest struct {
	Query      string   `json:"query"`
	Texts      []string `json:"texts"`
	Truncate   bool     `json:"truncate"`
	RawScores  bool     `json:"raw_scores"`
	ReturnText bool     `json:"return_text"`
}

// teiRank is one element of the /rerank response: the position of the text
// in the request and its score. TEI returns them sorted by score.
type teiRank struct {
	Index *int     `json:"index"`
	Score *float64 `json:"score"`
}

// Rerank returns one score per text, in the order of texts (higher = more
// relevant). More than maxBatchSize texts are split into several calls, sent
// at the same time so the batches do not queue behind each other within the
// caller's deadline. Any failure — the service down, a non-200 answer, a
// malformed or incomplete response — is an error; the caller decides what to
// fall back to.
func (c *Client) Rerank(ctx context.Context, query string, texts []string) ([]float64, error) {
	scores := make([]float64, len(texts))
	g, gctx := errgroup.WithContext(ctx)
	for start := 0; start < len(texts); start += maxBatchSize {
		end := min(start+maxBatchSize, len(texts))
		g.Go(func() error {
			batch, err := c.rerankBatch(gctx, query, texts[start:end])
			if err != nil {
				return err
			}
			copy(scores[start:end], batch)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return scores, nil
}

// rerankBatch is one /rerank call for up to maxBatchSize texts. The response
// must name every input index exactly once with a finite score; anything else
// means the service and this client disagree about the protocol, and a
// partial ranking would silently drop candidates.
func (c *Client) rerankBatch(ctx context.Context, query string, texts []string) ([]float64, error) {
	body, err := json.Marshal(teiRequest{Query: query, Texts: texts, Truncate: true})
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
		return nil, fmt.Errorf("call reranking service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("reranking service status %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}

	var ranks []teiRank
	if err := json.NewDecoder(resp.Body).Decode(&ranks); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if len(ranks) != len(texts) {
		return nil, fmt.Errorf("reranking count mismatch: got %d, want %d", len(ranks), len(texts))
	}
	scores := make([]float64, len(texts))
	seen := make([]bool, len(texts))
	for _, r := range ranks {
		if r.Index == nil || r.Score == nil {
			return nil, fmt.Errorf("reranking response element without index or score")
		}
		i := *r.Index
		if i < 0 || i >= len(texts) || seen[i] {
			return nil, fmt.Errorf("reranking response has an invalid or repeated index %d", i)
		}
		if math.IsNaN(*r.Score) || math.IsInf(*r.Score, 0) {
			return nil, fmt.Errorf("reranking response has a non-finite score for index %d", i)
		}
		seen[i] = true
		scores[i] = *r.Score
	}
	return scores, nil
}
