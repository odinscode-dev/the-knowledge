package memory

import (
	"errors"
	"strings"
	"testing"
)

// The database paths are covered by internal/rlstest (memory_test.go); these are the
// checks that run before the database is asked.

func TestNormalizeTags_TrimsDedupesAndMasks(t *testing.T) {
	got, err := normalizeTags([]string{" decision ", "Decision", "", "token=abc123", "open"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "decision|token=[masked]|open" {
		t.Errorf("got %q", got)
	}
	if _, err := normalizeTags(strings.Fields("a b c d e f g h i j k")); !errors.Is(err, ErrInvalid) {
		t.Errorf("11 tags: %v", err)
	}
	if _, err := normalizeTags([]string{strings.Repeat("x", MaxTagChars+1)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("long tag: %v", err)
	}
}

func TestNormalizeProject(t *testing.T) {
	if p, err := normalizeProject("  TK "); err != nil || p != "TK" {
		t.Errorf("got %q %v", p, err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("p", MaxProjectChars+1)} {
		if _, err := normalizeProject(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestNew_FallsBackToDefaultTTL(t *testing.T) {
	for _, days := range []int{0, -1, MaxTTLDays + 1} {
		if got := New(nil, days, nil).TTLDays(); got != DefaultTTLDays {
			t.Errorf("%d: got %d", days, got)
		}
	}
	if got := New(nil, 7, nil).TTLDays(); got != 7 {
		t.Errorf("7: got %d", got)
	}
}

func TestClamp(t *testing.T) {
	if clamp(0, 20, 100) != 20 || clamp(500, 20, 100) != 100 || clamp(5, 20, 100) != 5 {
		t.Error("clamp")
	}
}
