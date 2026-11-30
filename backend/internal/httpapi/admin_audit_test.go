package httpapi

import (
	"strings"
	"testing"
	"time"
)

func TestAuditCursorRoundTrip(t *testing.T) {
	want := auditCursor{At: time.Date(2026, 9, 29, 10, 11, 12, 123456000, time.UTC), ID: "5b6c8a7e-1111-4222-8333-944455556666"}
	got, err := decodeAuditCursor(want.encode())
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !got.At.Equal(want.At) || got.ID != want.ID {
		t.Errorf("round trip changed the cursor: %+v != %+v", got, want)
	}
}

func TestDecodeAuditCursor_Rejects(t *testing.T) {
	for _, bad := range []string{"", "!!!", "bm90LWEtY3Vyc29y"} { // "not-a-cursor"
		if _, err := decodeAuditCursor(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestParseAuditTime(t *testing.T) {
	if got, err := parseAuditTime("", false); err != nil || got != nil {
		t.Errorf("empty must mean no bound, got %v, %v", got, err)
	}
	from, err := parseAuditTime("2026-09-29", false)
	if err != nil || !from.Equal(time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("lower bound date: %v, %v", from, err)
	}
	until, err := parseAuditTime("2026-09-29", true)
	if err != nil || !until.After(time.Date(2026, 9, 29, 23, 59, 59, 0, time.UTC)) || !until.Before(time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("upper bound date must reach the end of the day: %v, %v", until, err)
	}
	if _, err := parseAuditTime("2026-09-29T10:00:00Z", true); err != nil {
		t.Errorf("RFC 3339 must be accepted: %v", err)
	}
	if _, err := parseAuditTime("yesterday", false); err == nil {
		t.Error("garbage must be rejected")
	}
}

func TestValidAuditChannel(t *testing.T) {
	for _, ok := range []string{"", "web", "api", "system"} {
		if !validAuditChannel(ok) {
			t.Errorf("%q must be accepted", ok)
		}
	}
	for _, bad := range []string{"WEB", "mcp", "x; drop"} {
		if validAuditChannel(bad) {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestAuditSearchTerms(t *testing.T) {
	if got := auditSearchTerms("  Brandschutz   abgelehnt "); len(got) != 2 || got[0] != "Brandschutz" || got[1] != "abgelehnt" {
		t.Errorf("terms = %v", got)
	}
	if got := auditSearchTerms("   "); len(got) != 0 {
		t.Errorf("blank search must add no term, got %v", got)
	}
	if got := auditSearchTerms("a b c d e f g h i j"); len(got) != auditSearchMaxTerms {
		t.Errorf("more than %d words must be cut, got %d", auditSearchMaxTerms, len(got))
	}
	long := strings.Repeat("ä", 500)
	if got := auditSearchTerms(long); len([]rune(got[0])) != auditSearchMaxRunes {
		t.Errorf("a word must be cut to %d characters, got %d", auditSearchMaxRunes, len([]rune(got[0])))
	}
}
