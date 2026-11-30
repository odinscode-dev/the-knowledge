// Package latency keeps the recent durations of named operations — every MCP tool
// and the phases of a search and of indexing — so an admin can see what is slow:
// median, 95th percentile and maximum over the last few hundred calls of each.
//
// In memory only, per process: it describes the running server, a restart starts
// over. No query texts, no users, no document titles — names and durations only.
package latency

import (
	"slices"
	"sort"
	"sync"
	"time"
)

// window is how many recent durations are kept per name.
const window = 500

// Stat is the summary of one name.
type Stat struct {
	Name  string  `json:"name"`
	Count int64   `json:"count"`
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	MaxMs float64 `json:"max_ms"`
}

type ring struct {
	values []time.Duration
	next   int
	total  int64
}

// Recorder collects durations by name. The zero value is not usable; use New.
type Recorder struct {
	mu    sync.Mutex
	rings map[string]*ring
}

// New returns an empty Recorder.
func New() *Recorder { return &Recorder{rings: map[string]*ring{}} }

// Default is the process-wide recorder the server's layers write to.
var Default = New()

// Observe records one duration for name.
func (r *Recorder) Observe(name string, d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, ok := r.rings[name]
	if !ok {
		g = &ring{values: make([]time.Duration, 0, window)}
		r.rings[name] = g
	}
	if len(g.values) < window {
		g.values = append(g.values, d)
	} else {
		g.values[g.next] = d
		g.next = (g.next + 1) % window
	}
	g.total++
}

// Since records the time since start for name; meant for defer.
func (r *Recorder) Since(name string, start time.Time) { r.Observe(name, time.Since(start)) }

// Snapshot summarises every name, slowest median first.
func (r *Recorder) Snapshot() []Stat {
	r.mu.Lock()
	out := make([]Stat, 0, len(r.rings))
	for name, g := range r.rings {
		sorted := slices.Clone(g.values)
		slices.Sort(sorted)
		out = append(out, Stat{
			Name: name, Count: g.total,
			P50Ms: ms(quantile(sorted, 0.50)), P95Ms: ms(quantile(sorted, 0.95)), MaxMs: ms(sorted[len(sorted)-1]),
		})
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].P50Ms != out[j].P50Ms {
			return out[i].P50Ms > out[j].P50Ms
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// quantile of a sorted, non-empty slice (nearest rank).
func quantile(sorted []time.Duration, q float64) time.Duration {
	i := int(q*float64(len(sorted))+0.999999) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
