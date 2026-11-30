package ingest

import (
	"testing"
	"time"
)

// TestBackoff: the wait doubles from backoffBase with every failed attempt and stops
// growing at backoffMax, so a long outage of the embedding service is retried every
// half hour rather than given up.
func TestBackoff(t *testing.T) {
	cases := map[int]time.Duration{
		1:   10 * time.Second,
		2:   20 * time.Second,
		3:   40 * time.Second,
		8:   1280 * time.Second,
		9:   backoffMax,
		500: backoffMax,
	}
	for failed, want := range cases {
		if got := backoff(failed); got != want {
			t.Errorf("backoff(%d) = %s, want %s", failed, got, want)
		}
	}
}
