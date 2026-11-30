package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
)

// Similar documents on add_knowledge. An agent should search before it adds,
// so it updates instead of duplicating; it often does not, or searches with other
// words. After a document is stored, the server looks for visible documents that are
// very close to it and names them in the answer — a hint, never a refusal: whether two
// documents are the same point is the agent's call (and the curator's report of
// near-identical passages remains the check over the whole corpus).

// similarityTool is the tool name the lookup passes to the searcher: the search
// statistics and the gaps analysis leave it out (it is not a question anyone asked).
const similarityTool = "add_knowledge_similarity"

// IsSimilarityCheck reports whether a search came from the similar-documents lookup
// rather than from someone asking (for the transport's search statistics).
func IsSimilarityCheck(tool string) bool { return tool == similarityTool }

const (
	// similarMaxDistance: a cosine distance between the new document's opening and a
	// stored passage at or below this counts as "very close". Deliberately strict —
	// BGE-M3 puts passages on the same topic around 0.3 to 0.45 and near-copies well
	// below 0.3; a hint that fires on every related document would be ignored.
	similarMaxDistance = 0.30
	// similarMax: at most this many documents are named.
	similarMax = 3
	// similarQueryRunes: the lookup query is the title and the start of the text.
	similarQueryRunes = 400
	// similarTimeout: the hint is not worth a slow answer.
	similarTimeout = 2 * time.Second
)

// similarDoc is one document named as very close to a new one.
type similarDoc struct {
	DocumentID string  `json:"document_id"`
	Title      string  `json:"title"`
	Distance   float64 `json:"distance"`
}

// similarDocuments returns up to similarMax visible documents other than docID that
// are very close to title and body. Any failure yields none: the hint must never
// cost the write.
func (s *Server) similarDocuments(ctx context.Context, claimsJSON, docID, title, body string) []similarDoc {
	if s.search == nil {
		return nil
	}
	query := strings.TrimSpace(title) + "\n" + strings.TrimSpace(body)
	if utf8.RuneCountInString(query) > similarQueryRunes {
		query = string([]rune(query)[:similarQueryRunes])
	}
	ctx, cancel := context.WithTimeout(ctx, similarTimeout)
	defer cancel()
	results, _, err := s.search.Search(ctx, claimsJSON, similarityTool, query, 10, nil, nil, docfilter.Filter{})
	if err != nil {
		if s.logger != nil {
			s.logger.Debug("similar documents lookup failed", "err", err)
		}
		return nil
	}
	var out []similarDoc
	seen := map[string]bool{docID: true}
	for _, r := range results {
		if seen[r.DocumentID] || r.VectorDistance == nil || *r.VectorDistance > similarMaxDistance {
			continue
		}
		seen[r.DocumentID] = true
		out = append(out, similarDoc{DocumentID: r.DocumentID, Title: r.Title, Distance: *r.VectorDistance})
		if len(out) == similarMax {
			break
		}
	}
	return out
}

// similarNote is the sentence the write answer carries about similar documents.
func similarNote(docs []similarDoc) string {
	if len(docs) == 0 {
		return ""
	}
	parts := make([]string, len(docs))
	for i, d := range docs {
		parts[i] = fmt.Sprintf("%q (document_id=%s, distance %.2f)", d.Title, d.DocumentID, d.Distance)
	}
	return " Very similar documents already exist: " + strings.Join(parts, "; ") +
		". Check whether they make the same point — if so, merge into one (patch_knowledge or update_knowledge) and delete the other, or link them via a document entity."
}
