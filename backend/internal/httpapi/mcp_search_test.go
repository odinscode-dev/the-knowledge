package httpapi

import (
	"context"
	"errors"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

type fakeSearcher struct {
	results []search.Result
	err     error
}

func (f fakeSearcher) Search(context.Context, string, string, string, int, []string, []string, docfilter.Filter) ([]search.Result, bool, error) {
	return f.results, true, f.err
}

func TestRecordingSearcher(t *testing.T) {
	t.Run("counts a successful search with its results and passes the answer through unchanged", func(t *testing.T) {
		var got []string
		var gotResults []search.Result
		s := recordingSearcher{
			inner: fakeSearcher{results: []search.Result{{DocumentID: "d1"}}},
			record: func(_ context.Context, q string, r []search.Result) {
				got = append(got, q)
				gotResults = r
			},
		}
		results, truncated, err := s.Search(context.Background(), "{}", "search_knowledge", "soil mix", 5, nil, nil, docfilter.Filter{})
		if err != nil || !truncated || len(results) != 1 || results[0].DocumentID != "d1" {
			t.Fatalf("answer changed: %v %v %v", results, truncated, err)
		}
		if len(got) != 1 || got[0] != "soil mix" {
			t.Errorf("recorded = %v, want [soil mix]", got)
		}
		if len(gotResults) != 1 || gotResults[0].DocumentID != "d1" {
			t.Errorf("recorded results = %v, want the answer's", gotResults)
		}
	})

	t.Run("a search with no hits still counts", func(t *testing.T) {
		n := 0
		s := recordingSearcher{inner: fakeSearcher{}, record: func(context.Context, string, []search.Result) { n++ }}
		if _, _, err := s.Search(context.Background(), "{}", "search_knowledge", "nothing", 5, nil, nil, docfilter.Filter{}); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("recorded %d times, want 1", n)
		}
	})

	t.Run("a failed search is not counted and its error is returned", func(t *testing.T) {
		boom := errors.New("boom")
		n := 0
		s := recordingSearcher{inner: fakeSearcher{err: boom}, record: func(context.Context, string, []search.Result) { n++ }}
		if _, _, err := s.Search(context.Background(), "{}", "search_knowledge", "x", 5, nil, nil, docfilter.Filter{}); !errors.Is(err, boom) {
			t.Errorf("err = %v, want boom", err)
		}
		if n != 0 {
			t.Errorf("a failed search was counted %d times", n)
		}
	})
}
