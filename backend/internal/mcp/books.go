package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Books used as sources of learning material: which books the visible
// documents name, so a new import reuses the exact title and edition instead of
// spelling the same book a second way.

const listBooksToolName = "list_books"

// BookUse is one book and how many visible documents name it.
type BookUse struct {
	Title     string `json:"title"`
	Edition   string `json:"edition"`
	Documents int    `json:"documents"`
}

// BookLister lists the books of the documents the caller may see.
type BookLister interface {
	Books(ctx context.Context, claimsJSON string) ([]BookUse, error)
}

// SetBooks adds the list_books tool's backing store to the server.
func (s *Server) SetBooks(b BookLister) { s.books = b }

func bookToolDefinitions() []any {
	return []any{map[string]any{
		"name":  listBooksToolName,
		"title": "List books",
		"description": "Lists the books that visible documents were taken from (title, edition, number of documents). " +
			"Before adding material from a book, look here and reuse the exact title and edition in add_knowledge's book, " +
			"so all passages of one book are found together.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	}}
}

func (s *Server) callBooks(ctx context.Context, claimsJSON, _ string, _ json.RawMessage) (map[string]any, *rpcError) {
	if s.books == nil {
		return toolError("books are not available on this server"), nil
	}
	books, err := s.books.Books(ctx, claimsJSON)
	if err != nil {
		s.logger.Error("mcp list_books failed", "err", err)
		return toolError("internal error while listing the books"), nil
	}
	var b strings.Builder
	if len(books) == 0 {
		b.WriteString("No document names a book yet.")
	} else {
		fmt.Fprintf(&b, "%d book(s):\n", len(books))
		for _, bk := range books {
			fmt.Fprintf(&b, "- %q, %s (%d document(s))\n", bk.Title, bk.Edition, bk.Documents)
		}
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": b.String()}},
		"structuredContent": map[string]any{"books": books},
		"isError":           false,
	}, nil
}
