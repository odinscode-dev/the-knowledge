package httpapi

import (
	"net/http/httptest"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/config"
)

func testCfg() config.Config {
	// Small, deterministic limits: burst is what we assert against (refill over
	// wall-clock is not, to keep the test non-flaky).
	return config.Config{
		RateLimitEnabled:     true,
		RateLimitReadPerMin:  600,
		RateLimitReadBurst:   5,
		RateLimitWritePerMin: 120,
		RateLimitWriteBurst:  2,
		RateLimitLoginPerMin: 60,
		RateLimitLoginBurst:  3,
	}
}

// keyedLimiter lets exactly `burst` calls through for a key, then denies.
func TestKeyedLimiter_BurstThenDeny(t *testing.T) {
	k := newKeyedLimiter(6000, 3) // high rate so refill never interferes within the test
	for i := 0; i < 3; i++ {
		if !k.allow("a") {
			t.Fatalf("call %d within burst must be allowed", i+1)
		}
	}
	// A 4th immediate call: the bucket is drained; with 6000/min (100/s) a refill
	// could in principle occur, but not within microseconds, so this is stable.
	if k.allow("a") {
		t.Error("call beyond burst must be denied")
	}
}

// Different keys have independent buckets.
func TestKeyedLimiter_KeysIndependent(t *testing.T) {
	k := newKeyedLimiter(60, 1)
	if !k.allow("a") {
		t.Fatal("first call for a must pass")
	}
	if !k.allow("b") {
		t.Fatal("first call for b must pass (independent key)")
	}
	if k.allow("a") {
		t.Error("second call for a must be denied")
	}
}

// A disabled limiter never blocks.
func TestRateLimiter_DisabledAllowsAll(t *testing.T) {
	cfg := testCfg()
	cfg.RateLimitEnabled = false
	rl := newRateLimiter(cfg)
	for i := 0; i < 100; i++ {
		if ok, _ := rl.allowMCPTool("u", "tools/call", "add_knowledge"); !ok {
			t.Fatal("disabled limiter must allow every MCP call")
		}
		if ok, _ := rl.allowLogin("1.2.3.4", "bob"); !ok {
			t.Fatal("disabled limiter must allow every login")
		}
	}
}

// Expensive MCP tools use the tighter write tier; cheap tools use the read tier.
func TestRateLimiter_MCPToolTiers(t *testing.T) {
	rl := newRateLimiter(testCfg()) // write burst 2, read burst 5

	// add_knowledge is expensive → write tier, burst 2.
	if ok, _ := rl.allowMCPTool("u1", "tools/call", "add_knowledge"); !ok {
		t.Fatal("1st add_knowledge must pass")
	}
	if ok, _ := rl.allowMCPTool("u1", "tools/call", "add_knowledge"); !ok {
		t.Fatal("2nd add_knowledge must pass (burst 2)")
	}
	if ok, retry := rl.allowMCPTool("u1", "tools/call", "add_knowledge"); ok {
		t.Error("3rd add_knowledge must be denied (write burst exhausted)")
	} else if retry < 1 {
		t.Error("a denied call must return a positive Retry-After hint")
	}

	// list_groups is cheap → read tier, burst 5, for the same user, unaffected by
	// the write tier being drained.
	for i := 0; i < 5; i++ {
		if ok, _ := rl.allowMCPTool("u1", "tools/call", "list_groups"); !ok {
			t.Fatalf("cheap read call %d must pass on the read tier", i+1)
		}
	}
	if ok, _ := rl.allowMCPTool("u1", "tools/call", "list_groups"); ok {
		t.Error("6th cheap call must be denied (read burst 5)")
	}

	// Non-tools/call methods count as reads — a fresh user's initialize passes.
	if ok, _ := rl.allowMCPTool("u2", "initialize", ""); !ok {
		t.Error("initialize must be allowed for a fresh user")
	}
}

// Login is limited per IP and per username; both are checked.
func TestRateLimiter_LoginPerIPAndUser(t *testing.T) {
	rl := newRateLimiter(testCfg()) // login burst 3

	// Same IP, same user: burst 3 then denied.
	for i := 0; i < 3; i++ {
		if ok, _ := rl.allowLogin("10.0.0.1", "alice"); !ok {
			t.Fatalf("login attempt %d must pass within burst", i+1)
		}
	}
	if ok, retry := rl.allowLogin("10.0.0.1", "alice"); ok {
		t.Error("4th login from same IP+user must be denied")
	} else if retry < 1 {
		t.Error("denied login must carry a Retry-After hint")
	}

	// A different IP has its own IP bucket, but the username bucket for "alice"
	// is now also drained — so a guess against alice from a fresh IP is still
	// throttled (targeted brute force across IPs).
	if ok, _ := rl.allowLogin("10.0.0.2", "alice"); ok {
		t.Error("alice's username bucket must throttle guesses from a new IP too")
	}
	// A different username from that fresh IP still passes.
	if ok, _ := rl.allowLogin("10.0.0.2", "bob"); !ok {
		t.Error("a different username from a fresh IP must pass")
	}
}

func TestClientIP(t *testing.T) {
	cases := []struct {
		name, xff, xreal, remote string
		trust                    bool
		want                     string
	}{
		{"untrusted ignores xff", "1.2.3.4", "", "203.0.113.9:5000", false, "203.0.113.9"},
		{"untrusted ignores x-real-ip", "", "1.2.3.4", "203.0.113.9:5000", false, "203.0.113.9"},
		{"trusted takes the proxy-appended rightmost entry", "6.6.6.6, 203.0.113.7", "", "10.0.0.9:5000", true, "203.0.113.7"},
		{"trusted single entry", "203.0.113.7", "", "10.0.0.9:5000", true, "203.0.113.7"},
		{"trusted without header falls back to peer", "", "", "10.0.0.9:5000", true, "10.0.0.9"},
		{"trusted garbage entry falls back to peer", "not-an-ip", "", "10.0.0.9:5000", true, "10.0.0.9"},
		{"trusted ignores x-real-ip", "", "1.2.3.4", "10.0.0.9:5000", true, "10.0.0.9"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/auth/login", nil)
			r.RemoteAddr = c.remote
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if c.xreal != "" {
				r.Header.Set("X-Real-IP", c.xreal)
			}
			if got := clientIP(r, c.trust); got != c.want {
				t.Errorf("clientIP = %q, want %q", got, c.want)
			}
		})
	}
}

// Spellings that normalizeLogin maps to the same account must share one
// username bucket, or padding the name would reset the limit.
func TestRateLimiter_LoginUserSpellingsShareBucket(t *testing.T) {
	rl := newRateLimiter(testCfg()) // login burst 3
	spellings := []string{"alice", " alice", "alice ", "ALICE"}
	for i, s := range spellings[:3] {
		if ok, _ := rl.allowLogin("10.0.1."+string(rune('1'+i)), s); !ok {
			t.Fatalf("attempt %d must pass within burst", i+1)
		}
	}
	if ok, _ := rl.allowLogin("10.0.1.9", spellings[3]); ok {
		t.Error("a fourth spelling of the same login must hit the drained bucket")
	}
}
