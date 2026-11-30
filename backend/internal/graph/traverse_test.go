package graph

import (
	"context"
	"errors"
	"testing"
)

// A seed too short to name anything is refused before the database is asked,
// so a client without a pool is enough.
func TestTraverse_RefusesShortSeed(t *testing.T) {
	c := &Client{}
	for _, seed := range []string{"", "a", "  ab  ", "äö"} {
		if _, err := c.Traverse(context.Background(), seed, 1); !errors.Is(err, ErrSeedTooShort) {
			t.Errorf("seed %q: error = %v, want ErrSeedTooShort", seed, err)
		}
	}
}
