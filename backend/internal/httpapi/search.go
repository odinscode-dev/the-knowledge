package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/search"
	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
)

// searchBody is the JSON request for hybrid search. departments/
// exclude_departments (id or name) narrow the results within the RLS-allowed
// set; empty means no filter.
type searchBody struct {
	Query              string   `json:"query"`
	Limit              int      `json:"limit"`
	Departments        []string `json:"departments"`
	ExcludeDepartments []string `json:"exclude_departments"`
	// Status, Validity and Attachments filter like the document list.
	Status      string `json:"status"`
	Validity    string `json:"validity"`
	Attachments string `json:"attachments"`
	// Evaluation marks a measurement's search (the censor): it is answered as any other,
	// the security shadow query included, but left out of the search history, the term
	// statistics and the quality log, so a test run neither fills a person's history nor shows
	// up as a knowledge gap.
	Evaluation bool `json:"evaluation"`
}

// searchResponse wraps the results with a count for convenience.
type searchResponse struct {
	Count   int             `json:"count"`
	Results []search.Result `json:"results"`
	// Truncated means this list is not guaranteed
	// exhaustive — narrow the query rather than treat it as everything that
	// matches. See search.Service.Search's doc comment for exactly when this
	// is set.
	Truncated bool `json:"truncated"`
}

// searchHandler runs hybrid retrieval under the caller's RLS context.
func searchHandler(database *db.DB, svc *search.Service, quality *searchstats.QualityRecorder, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var body searchBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		filter, ok := readDocFilter(w, body.Status, body.Validity, body.Attachments)
		if !ok {
			return
		}

		results, truncated, err := svc.Search(r.Context(), principal.ClaimsJSON, "search", body.Query, body.Limit, body.Departments, body.ExcludeDepartments, filter)
		switch {
		case errors.Is(err, search.ErrEmptyQuery):
			writeError(w, http.StatusBadRequest, errQueryRequired)
			return
		case errors.Is(err, search.ErrQueryTooLong):
			writeError(w, http.StatusBadRequest, errQueryTooLong, errParams{"max": search.MaxQueryRunes})
			return
		case err != nil:
			logger.Error("search failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}

		// Best-effort: a recording failure is
		// logged but never fails the search itself. The hit count recorded is
		// documents matched, not chunks — the same number the UI's document
		// list shows, since that is what "N Treffer" means to a reader.
		if !body.Evaluation {
			recordSearchHistory(r.Context(), database, logger, principal.UserID, body.Query, countDistinctDocuments(results))
			recordSearchTerm(r.Context(), database, logger, searchstats.ChannelWeb, body.Query)
			// The quality of the best hit, for the curator's gap analysis:
			// written in the background, the answer does not wait for it.
			quality.Add(searchstats.ChannelWeb, body.Query, results)
		}

		writeJSON(w, http.StatusOK, searchResponse{Count: len(results), Results: results, Truncated: truncated})
	}
}

// countDistinctDocuments counts how many distinct documents a chunk-level
// result set touches — the number a reader means by "N Treffer", not the
// (usually larger) chunk count.
func countDistinctDocuments(results []search.Result) int {
	seen := make(map[string]struct{}, len(results))
	for _, r := range results {
		seen[r.DocumentID] = struct{}{}
	}
	return len(seen)
}
