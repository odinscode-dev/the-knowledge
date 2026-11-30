package latency

import (
	"testing"
	"time"
)

func TestRecorder_Quantiles(t *testing.T) {
	r := New()
	for i := 1; i <= 100; i++ {
		r.Observe("tool", time.Duration(i)*time.Millisecond)
	}
	r.Observe("fast", time.Millisecond)
	s := r.Snapshot()
	if len(s) != 2 || s[0].Name != "tool" {
		t.Fatalf("slowest first: %+v", s)
	}
	if got := s[0]; got.Count != 100 || got.P50Ms != 50 || got.P95Ms != 95 || got.MaxMs != 100 {
		t.Errorf("tool stats: %+v", got)
	}
}

func TestRecorder_KeepsOnlyTheWindow(t *testing.T) {
	r := New()
	for i := 0; i < window; i++ {
		r.Observe("x", time.Second)
	}
	for i := 0; i < window; i++ {
		r.Observe("x", time.Millisecond)
	}
	s := r.Snapshot()[0]
	if s.Count != 2*window || s.MaxMs != 1 {
		t.Errorf("old durations must fall out of the window: %+v", s)
	}
}
