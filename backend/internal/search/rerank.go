package search

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Optional cross-encoder reranking after the RRF fusion.
//
// RRF only knows ranks: a chunk both arms like a little beats one the vector
// arm likes a lot. A cross-encoder reads query and passage together and
// scores the actual fit, which is too slow for the whole corpus but cheap
// enough for the few dozen best fused candidates. It is strictly an
// improvement on top: off unless KS_RERANK_URL is set, and on any failure or
// timeout the RRF order stands — search never fails because of the reranker.

// Reranker scores candidate passages against a query, one score per text in
// the order given (higher = more relevant); internal/rerank.Client satisfies
// it. An interface so the stage is testable without the service.
type Reranker interface {
	Rerank(ctx context.Context, query string, texts []string) ([]float64, error)
}

// Defaults and bounds of the reranking stage. DefaultRerankTopN covers the
// largest page a caller usually asks for with room for the reranker to pull
// something up from below it; maxRerankTopN keeps a misconfiguration from
// sending hundreds of passages through a CPU model on every search.
const (
	DefaultRerankTopN    = 40
	maxRerankTopN        = 200
	DefaultRerankTimeout = 1500 * time.Millisecond
)

// rerankState is the configured reranker and its incident tracking.
type rerankState struct {
	reranker Reranker
	topN     int
	timeout  time.Duration
	// failing is true from the first failure of an incident until the next
	// success, so a reranker that is down logs once, not on every search;
	// failures counts the searches that fell back during the incident.
	failing  atomic.Bool
	failures atomic.Int64
}

// SetReranker switches the reranking stage on: the top topN fused candidates
// are reordered by r, within timeout per search. Non-positive values take the
// defaults; topN is capped at maxRerankTopN. Meant for the start of the
// server, before any search. A nil r leaves reranking off.
func (s *Service) SetReranker(r Reranker, topN int, timeout time.Duration) {
	if r == nil {
		s.rerank = nil
		return
	}
	if topN <= 0 {
		topN = DefaultRerankTopN
	}
	topN = min(topN, maxRerankTopN)
	if timeout <= 0 {
		timeout = DefaultRerankTimeout
	}
	s.rerank = &rerankState{reranker: r, topN: topN, timeout: timeout}
}

// Settings describes how this server ranks, for a measurement to record next
// to its results (GET /api/v1/version, read by the censor): two runs are only
// comparable if they ranked the same way.
type Settings struct {
	VectorMaxDistance float64 `json:"vector_max_distance"`
	Reranking         bool    `json:"reranking"`
	RerankTopN        int     `json:"rerank_top_n,omitempty"`
	RerankTimeoutMS   int64   `json:"rerank_timeout_ms,omitempty"`
}

// Settings reports the ranking configuration.
func (s *Service) Settings() Settings {
	out := Settings{VectorMaxDistance: s.vectorMaxDistance}
	if s.rerank != nil {
		out.Reranking = true
		out.RerankTopN = s.rerank.topN
		out.RerankTimeoutMS = s.rerank.timeout.Milliseconds()
	}
	return out
}

// fetchLimit is how many fused rows the database must return for a page of
// limit: with reranking, at least topN, so the reranker has candidates beyond
// the page to pull up.
func (s *Service) fetchLimit(limit int) int {
	if s.rerank == nil {
		return limit
	}
	return max(limit, s.rerank.topN)
}

// rerankText is what the cross-encoder reads for one hit: the document title
// above the chunk, because a chunk alone often lacks the subject it is about
// ("the limit is 5 minutes" — of what?), which the title usually names.
func rerankText(r Result) string {
	return r.Title + "\n\n" + strings.TrimSpace(r.Content)
}

// applyRerank reorders the top topN results by the reranker's scores (RRF
// order breaks ties and stays for everything below topN), records each score
// in Result.RerankScore, and cuts to limit. Without a reranker, or when it
// fails or runs out of time, it only cuts: the RRF order is the answer.
func (s *Service) applyRerank(ctx context.Context, query string, results []Result, limit int) []Result {
	rs := s.rerank
	if rs == nil || len(results) < 2 {
		return results[:min(limit, len(results))]
	}
	head := results[:min(rs.topN, len(results))]
	texts := make([]string, len(head))
	for i, r := range head {
		texts[i] = rerankText(r)
	}

	rctx, cancel := context.WithTimeout(ctx, rs.timeout)
	defer cancel()
	scores, err := rs.reranker.Rerank(rctx, query, texts)
	if err == nil && len(scores) != len(head) {
		err = fmt.Errorf("reranker returned %d scores for %d texts", len(scores), len(head))
	}
	if err != nil {
		rs.failures.Add(1)
		if rs.failing.CompareAndSwap(false, true) {
			s.logger.Warn("reranking failed, using the RRF order until it works again", "err", err, "timeout", rs.timeout)
		}
		return results[:min(limit, len(results))]
	}
	if rs.failing.CompareAndSwap(true, false) {
		s.logger.Info("reranking works again", "searches_without", rs.failures.Swap(0))
	}

	order := make([]int, len(head))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case scores[a] > scores[b]:
			return -1
		case scores[a] < scores[b]:
			return 1
		}
		return 0
	})
	out := make([]Result, 0, len(results))
	for _, i := range order {
		r := head[i]
		score := scores[i]
		r.RerankScore = &score
		out = append(out, r)
	}
	out = append(out, results[len(head):]...)
	return out[:min(limit, len(out))]
}
