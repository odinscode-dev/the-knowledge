package search

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

// Both refusals come before the embedder or the database are touched, so a
// zero Service is enough.
func TestSearch_RefusesBlankAndOverlongQueries(t *testing.T) {
	s := &Service{}
	if _, _, err := s.Search(context.Background(), "{}", "t", "   ", 5, nil, nil, docfilter.Filter{}); !errors.Is(err, ErrEmptyQuery) {
		t.Errorf("blank: err = %v", err)
	}
	long := strings.Repeat("ä ", MaxQueryRunes) // 2000 runes, 4000 bytes
	if _, _, err := s.Search(context.Background(), "{}", "t", long, 5, nil, nil, docfilter.Filter{}); !errors.Is(err, ErrQueryTooLong) {
		t.Errorf("overlong: err = %v", err)
	}
}

func TestSetVectorMaxDistance(t *testing.T) {
	s := &Service{vectorMaxDistance: DefaultVectorMaxDistance}
	for _, bad := range []float64{0, -0.1, 2.5, math.NaN()} {
		if err := s.SetVectorMaxDistance(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if s.vectorMaxDistance != DefaultVectorMaxDistance {
		t.Errorf("a refused value changed the cutoff to %v", s.vectorMaxDistance)
	}
	if err := s.SetVectorMaxDistance(0.4); err != nil || s.vectorMaxDistance != 0.4 {
		t.Errorf("0.4: %v, cutoff %v", err, s.vectorMaxDistance)
	}
}
