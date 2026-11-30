package httpapi

import (
	"context"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// recordingSearcher counts every search an agent makes over MCP in the search
// statistics, as its own channel next to the web interface's. It wraps
// the search core, so the protocol package stays as it is and every path into
// search_knowledge is counted in this one place.
type recordingSearcher struct {
	inner mcp.Searcher
	// record counts one query and logs its results' quality; best-effort, see
	// recordSearchTerm.
	record func(ctx context.Context, query string, results []search.Result)
}

func (s recordingSearcher) Search(ctx context.Context, claimsJSON, tool, query string, limit int, deptInclude, deptExclude []string, filter docfilter.Filter) ([]search.Result, bool, error) {
	results, truncated, err := s.inner.Search(ctx, claimsJSON, tool, query, limit, deptInclude, deptExclude, filter)
	// The similar-documents check after add_knowledge is not a question
	// anyone asked: it stays out of the statistics and the gaps analysis.
	if err == nil && !mcp.IsSimilarityCheck(tool) {
		s.record(ctx, query, results)
	}
	return results, truncated, err
}
