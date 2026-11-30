package mcp

import (
	"strings"
	"testing"
)

func TestSessionIDsCarryTheToolFingerprint(t *testing.T) {
	a, b := NewSessionID(), NewSessionID()
	if a == b {
		t.Fatal("two sessions must not share an id")
	}
	if !SessionCurrent(a) || !strings.HasPrefix(a, toolsFingerprint()+"-") {
		t.Fatalf("a fresh id must be current: %s", a)
	}
	for _, old := range []string{"0000000000000000-abc", "no-dash-fingerprint", "", "abc"} {
		if SessionCurrent(old) {
			t.Errorf("%q must not count as current", old)
		}
	}
}
