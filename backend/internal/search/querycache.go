package search

import (
	"container/list"
	"context"
	"sync"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/latency"
)

// Embedding the query is the slowest step of a search on the CPU embedding service,
// and agents repeat queries: the same question at the start of every
// session, a search retried with another filter, the similar-documents check after a
// write. The vector of a query depends on nothing but its text and the model, so
// recent ones are kept, in memory, for the life of the process.

// queryCacheSize bounds the cache: 512 vectors of 1024 dimensions as SQL literals,
// some 6 MB at most.
const queryCacheSize = 512

type queryCache struct {
	mu      sync.Mutex
	order   *list.List // front = most recently used; values are *queryEntry
	entries map[string]*list.Element
}

type queryEntry struct {
	query string
	vec   string
}

func (c *queryCache) get(query string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[query]
	if !ok {
		return "", false
	}
	c.order.MoveToFront(el)
	return el.Value.(*queryEntry).vec, true
}

func (c *queryCache) put(query, vec string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*list.Element{}
		c.order = list.New()
	}
	if el, ok := c.entries[query]; ok {
		c.order.MoveToFront(el)
		return
	}
	c.entries[query] = c.order.PushFront(&queryEntry{query: query, vec: vec})
	if c.order.Len() > queryCacheSize {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(*queryEntry).query)
	}
}

// cachedEmbed returns the query's vector as an SQL literal, from the cache when the
// same text was embedded recently.
func (s *Service) cachedEmbed(ctx context.Context, query string) (string, error) {
	if vec, ok := s.queryVectors.get(query); ok {
		latency.Default.Observe("search.embed_cached", 0)
		return vec, nil
	}
	start := time.Now()
	vectors, err := s.embedder.Embed(ctx, []string{query})
	if err != nil {
		return "", err
	}
	latency.Default.Since("search.embed", start)
	vec := embed.VectorLiteral(vectors[0])
	s.queryVectors.put(query, vec)
	return vec, nil
}
