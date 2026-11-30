// Rate limiting for the API/MCP surface. The server
// runs as a single instance (one backend container, no scaling), so an in-memory
// token bucket per key is sufficient — no shared store is needed. Three concerns
// are covered:
//
//   - Authenticated requests, keyed by the caller's user id, split into a
//     generous "read" tier (GET / cheap lookups) and a tighter "write" tier
//     (anything mutating or that hits the external embedding service), so a
//     runaway agent loop or a cost-explosion (embedding calls) is capped without
//     getting in the way of normal reading.
//   - MCP tool calls, limited per tool name inside mcpHandler (the only place the
//     tool is known), reusing the same two tiers — add_knowledge/upload etc. are
//     "write", list_*/read_audit_log etc. are "read".
//   - Login attempts, keyed by client IP and by username, to blunt
//     credential-stuffing and brute force before a password is ever checked.
//
// All limits are env-tunable (KS_RATE_LIMIT_*) and the whole thing can be turned
// off with KS_RATE_LIMIT_ENABLED=false.
package httpapi

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/odinscode-dev/the-knowledge/internal/config"
)

// keyedLimiter is one limit tier: a token bucket per key, created on first use
// and swept when idle so a stream of one-off keys (e.g. per-IP login buckets)
// cannot grow the map without bound.
type keyedLimiter struct {
	mu         sync.Mutex
	buckets    map[string]*bucketEntry
	limit      rate.Limit
	burst      int
	retryAfter int // seconds to regain one token, for the Retry-After header
}

type bucketEntry struct {
	lim  *rate.Limiter
	seen time.Time
}

// newKeyedLimiter builds a tier from a per-minute rate and a burst size.
func newKeyedLimiter(perMinute, burst int) *keyedLimiter {
	if perMinute < 1 {
		perMinute = 1
	}
	if burst < 1 {
		burst = 1
	}
	retry := 60 / perMinute
	if retry < 1 {
		retry = 1
	}
	return &keyedLimiter{
		buckets:    map[string]*bucketEntry{},
		limit:      rate.Limit(float64(perMinute) / 60.0),
		burst:      burst,
		retryAfter: retry,
	}
}

// allow reports whether the key may proceed, consuming one token if so.
func (k *keyedLimiter) allow(key string) bool {
	k.mu.Lock()
	e := k.buckets[key]
	if e == nil {
		e = &bucketEntry{lim: rate.NewLimiter(k.limit, k.burst)}
		k.buckets[key] = e
	}
	e.seen = time.Now()
	k.mu.Unlock()
	return e.lim.Allow()
}

// sweep drops buckets untouched for longer than ttl.
func (k *keyedLimiter) sweep(ttl time.Duration) {
	cutoff := time.Now().Add(-ttl)
	k.mu.Lock()
	for key, e := range k.buckets {
		if e.seen.Before(cutoff) {
			delete(k.buckets, key)
		}
	}
	k.mu.Unlock()
}

// rateLimiter aggregates the tiers and the on/off switch.
type rateLimiter struct {
	enabled    bool
	trustProxy bool
	read       *keyedLimiter
	write      *keyedLimiter
	loginIP    *keyedLimiter
	loginUser  *keyedLimiter
}

func newRateLimiter(cfg config.Config) *rateLimiter {
	rl := &rateLimiter{
		enabled:    cfg.RateLimitEnabled,
		trustProxy: cfg.TrustProxy,
		read:       newKeyedLimiter(cfg.RateLimitReadPerMin, cfg.RateLimitReadBurst),
		write:      newKeyedLimiter(cfg.RateLimitWritePerMin, cfg.RateLimitWriteBurst),
		loginIP:    newKeyedLimiter(cfg.RateLimitLoginPerMin, cfg.RateLimitLoginBurst),
		loginUser:  newKeyedLimiter(cfg.RateLimitLoginPerMin, cfg.RateLimitLoginBurst),
	}
	if rl.enabled {
		go rl.janitor()
	}
	return rl
}

// janitor periodically evicts idle buckets from every tier.
func (rl *rateLimiter) janitor() {
	const (
		every = 10 * time.Minute
		ttl   = 20 * time.Minute
	)
	t := time.NewTicker(every)
	defer t.Stop()
	for range t.C {
		rl.read.sweep(ttl)
		rl.write.sweep(ttl)
		rl.loginIP.sweep(ttl)
		rl.loginUser.sweep(ttl)
	}
}

// restMiddleware limits authenticated REST traffic per user. It sits inside
// `protected` (after requireAuth), so the principal is available. The /mcp path
// is skipped here and limited per-tool inside mcpHandler instead. The tier is by
// method: any mutating request (and the embedding-backed POST /search and
// /graph/explore, which are POSTs) uses the tighter write bucket; GETs use the
// read bucket.
func (rl *rateLimiter) restMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rl.enabled || r.URL.Path == "/mcp" {
			next.ServeHTTP(w, r)
			return
		}
		p, ok := principalFrom(r.Context())
		if !ok {
			// requireAuth already guarantees a principal for protected routes;
			// if it is somehow absent, do not turn that into a limit bypass key.
			next.ServeHTTP(w, r)
			return
		}
		tier := rl.read
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			tier = rl.write
		}
		if !tier.allow(p.UserID) {
			tooManyRequests(w, tier.retryAfter)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allowMCPTool applies the per-user limit for one MCP tool call, choosing the
// tier from the tool name. Non-tools/call methods (initialize, tools/list) count
// as reads. Returns the Retry-After hint (seconds) when denied, 0 when allowed.
func (rl *rateLimiter) allowMCPTool(userID, method, tool string) (ok bool, retryAfter int) {
	if !rl.enabled {
		return true, 0
	}
	tier := rl.read
	if method == "tools/call" && expensiveMCPTools[tool] {
		tier = rl.write
	}
	if tier.allow(userID) {
		return true, 0
	}
	return false, tier.retryAfter
}

// allowLogin limits a login attempt by client IP and by username; both must have
// a token. Consumed per attempt (not only on failure), which still lets a person
// who mistypes retry within the burst while throttling automated guessing.
func (rl *rateLimiter) allowLogin(clientIP, username string) (ok bool, retryAfter int) {
	if !rl.enabled {
		return true, 0
	}
	if !rl.loginIP.allow(clientIP) {
		return false, rl.loginIP.retryAfter
	}
	// Same canonical form as normalizeLogin, so spellings that reach the same
	// account (" Alex", "alex ") share one bucket.
	if !rl.loginUser.allow(strings.ToLower(strings.TrimSpace(username))) {
		return false, rl.loginUser.retryAfter
	}
	return true, 0
}

// expensiveMCPTools are the MCP tools that mutate or call the external embedding
// service; everything else (list_*, read_audit_log, expiring_knowledge, …) is a
// cheap read.
var expensiveMCPTools = map[string]bool{
	"add_knowledge":          true,
	"update_knowledge":       true,
	"patch_knowledge":        true,
	"set_project":            true,
	"delete_project":         true,
	"call_with_secret":       true,
	"ssh_with_secret":        true,
	"link_tickets":           true,
	"set_knowledge_validity": true,
	"delete_knowledge":       true,
	"restore_knowledge":      true,
	"purge_knowledge":        true,
	"upload_attachment":      true,
	"delete_attachment":      true,
	"search_knowledge":       true,
	"explore_relationships":  true,
	"create_group":           true,
	"rename_group":           true,
	"delete_group":           true,
	"add_group_member":       true,
	"remove_group_member":    true,
	"create_department":      true,
	"update_department":      true,
	"delete_department":      true,
	// Working memory: the writes go to the write tier like every other write;
	// promote_memory embeds like add_knowledge.
	"remember":       true,
	"forget":         true,
	"promote_memory": true,
	// Task lists: creating one writes up to 500 rows. Taking and finishing
	// tasks are small writes an agent makes many of in a row; they stay in the
	// cheap tier so a long list does not run into the write limit.
	"create_task_list": true,
	"add_task":         true, "remove_task": true, "reorder_tasks": true,
	// Scan import: storing writes a document like add_knowledge.
	"finish_import": true,
}

// tooManyRequests writes a 429 with a Retry-After hint, matching the JSON error
// shape the rest of the API uses.
func tooManyRequests(w http.ResponseWriter, retryAfterSec int) {
	if retryAfterSec < 1 {
		retryAfterSec = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSec))
	writeError(w, http.StatusTooManyRequests, errRateLimited)
}

// clientIP extracts the caller's address. Used only as a coarse rate-limit key.
//
// Every client can send X-Forwarded-For, so it is only read when the operator
// declared a reverse proxy in front (KS_TRUST_PROXY), and then only the
// RIGHT-most entry: that is the one the proxy itself appended (the address it
// saw), while everything to its left is client-supplied. Without a trusted
// proxy the address of the TCP peer is used.
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		xff := r.Header.Get("X-Forwarded-For")
		if i := strings.LastIndexByte(xff, ','); i >= 0 {
			xff = xff[i+1:]
		}
		if ip := strings.TrimSpace(xff); net.ParseIP(ip) != nil {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
