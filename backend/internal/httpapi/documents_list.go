package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/docfilter"
	"github.com/odinscode-dev/the-knowledge/internal/doclist"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// documentsListHandler serves GET /api/v1/documents:
// one page of the documents the caller may see, without a search term. Query
// parameters: department (id or name; repeat it for several), title (fragment), sort (created, updated
// or title; default created) and order (asc or desc; default asc), limit
// (default doclist.DefaultLimit, cut to doclist.MaxLimit) and after (the
// previous page's next_cursor, asked for with the same sort and order). REST
// counterpart to the MCP list_knowledge tool — both call doclist.List, so they
// cannot drift apart.
func documentsListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		query := r.URL.Query()
		sort, err := doclist.ParseSort(query.Get("sort"))
		if err != nil {
			writeError(w, http.StatusBadRequest, errSortInvalid)
			return
		}
		order, err := doclist.ParseOrder(query.Get("order"))
		if err != nil {
			writeError(w, http.StatusBadRequest, errOrderInvalid)
			return
		}
		filter, ok := readDocFilter(w, query.Get("status"), query.Get("validity"), query.Get("attachments"))
		if !ok {
			return
		}
		q := doclist.Query{
			Departments: query["department"],
			Title:       query.Get("title"),
			Filter:      filter,
			Sort:        sort,
			Order:       order,
			After:       query.Get("after"),
		}
		if raw := query.Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				writeError(w, http.StatusBadRequest, errLimitInvalid)
				return
			}
			q.Limit = n
		}

		page, err := doclist.List(r.Context(), database, principal.ClaimsJSON, q)
		var unknownDept doclist.UnknownDepartmentError
		switch {
		case errors.Is(err, doclist.ErrInvalidCursor):
			writeError(w, http.StatusBadRequest, errCursorInvalid)
			return
		case errors.As(err, &unknownDept):
			writeError(w, http.StatusBadRequest, errUnknownDepartment, errParams{"ref": unknownDept.Ref})
			return
		case err != nil:
			logger.Error("document list failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, page)
	}
}

// mcpDocumentListAdapter implements mcp.DocumentLister on top of doclist.
type mcpDocumentListAdapter struct {
	db *db.DB
}

func (a mcpDocumentListAdapter) ListDocuments(ctx context.Context, claimsJSON string, q mcp.DocumentListQuery) (mcp.DocumentListPage, error) {
	page, err := doclist.List(ctx, a.db, claimsJSON, doclist.Query{
		Departments: nonEmpty(q.Department), Title: q.Title, Sort: doclist.Sort(q.Sort), Order: doclist.Order(q.Order),
		Limit: q.Limit, After: q.After, Filter: q.Filter,
	})
	var unknownDept doclist.UnknownDepartmentError
	switch {
	case errors.Is(err, doclist.ErrInvalidCursor):
		return mcp.DocumentListPage{}, fmt.Errorf("%w: pass the next_cursor of a previous page unchanged", mcp.ErrInvalidCursor)
	case errors.As(err, &unknownDept):
		return mcp.DocumentListPage{}, fmt.Errorf("%w: %q (see list_departments)", mcp.ErrUnknownDepartment, unknownDept.Ref)
	case err != nil:
		return mcp.DocumentListPage{}, err
	}

	out := mcp.DocumentListPage{
		Documents:  make([]mcp.DocumentSummary, 0, len(page.Documents)),
		Total:      page.Total,
		NextCursor: page.NextCursor,
	}
	for _, d := range page.Documents {
		out.Documents = append(out.Documents, summaryOf(d))
	}
	return out, nil
}

// summaryOf is a list row as the MCP tools report it.
func summaryOf(d doclist.Document) mcp.DocumentSummary {
	departments := make([]mcp.DocumentDepartment, 0, len(d.Departments))
	for _, dep := range d.Departments {
		departments = append(departments, mcp.DocumentDepartment{ID: dep.ID, Name: dep.Name})
	}
	return mcp.DocumentSummary{
		DocumentID: d.DocumentID, Title: d.Title, Departments: departments,
		Approved: d.Approved, Status: d.Status, Valid: d.Valid, Expired: d.Expired, ChunkCount: d.ChunkCount,
		CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
		ValidUntil: d.ValidUntil, InvalidatedAt: d.InvalidatedAt,
		InvalidatedByName: d.InvalidatedByName, InvalidatedReason: d.InvalidatedReason,
		Rejected: d.Rejected, RejectedAt: d.RejectedAt, RejectedByName: d.RejectedByName, RejectedReason: d.RejectedReason,
	}
}

// documentGetHandler serves GET /api/v1/documents/{id}:
// one whole document — row, stored text and every chunk — under the caller's
// row-level security. Unknown and invisible are the same 404.
func documentGetHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		detail, err := doclist.Get(r.Context(), database, principal.ClaimsJSON, r.PathValue("id"))
		switch {
		case errors.Is(err, doclist.ErrNotFound):
			writeError(w, http.StatusNotFound, errDocumentHidden)
			return
		case err != nil:
			logger.Error("document get failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, detail)
	}
}

// ReadDocument returns one whole document for the MCP read_knowledge tool,
// on the same doclist.Get as the REST GET /api/v1/documents/{id}. A
// document without a stored raw text (from before migration 0015) is put
// together from its chunks and marked approximate.
func (a mcpDocumentListAdapter) ReadDocument(ctx context.Context, claimsJSON, id string) (mcp.DocumentContent, error) {
	d, err := doclist.Get(ctx, a.db, claimsJSON, id)
	switch {
	case errors.Is(err, doclist.ErrNotFound):
		return mcp.DocumentContent{}, mcp.ErrDocumentNotFound
	case err != nil:
		return mcp.DocumentContent{}, err
	}

	out := mcp.DocumentContent{
		DocumentSummary: summaryOf(d.Document),
		ContentType:     d.ContentType,
		Book:            d.Book,
		IndexStatus:     d.IndexStatus,
		GraphStatus:     d.GraphStatus,
	}
	if d.IndexStatusDetail != nil {
		out.IndexStatusDetail = *d.IndexStatusDetail
	}
	if d.GraphStatusDetail != nil {
		out.GraphStatusDetail = *d.GraphStatusDetail
	}
	if d.Text != nil {
		out.Text = *d.Text
		return out, nil
	}
	parts := make([]string, 0, len(d.Chunks))
	for _, c := range d.Chunks {
		parts = append(parts, c.Content)
	}
	out.Text = strings.Join(parts, "\n\n")
	out.TextIsApproximate = len(parts) > 0
	return out, nil
}

// nonEmpty is s as a one-element list, or nil for an empty s: list_knowledge
// names at most one department, doclist takes any number.
func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// readDocFilter reads the document filters shared by the list and the search
// and answers a malformed one with 400; ok is false then.
func readDocFilter(w http.ResponseWriter, status, validity, attachments string) (docfilter.Filter, bool) {
	f, err := docfilter.Parse(status, validity, attachments)
	switch {
	case errors.Is(err, docfilter.ErrInvalidStatus):
		writeError(w, http.StatusBadRequest, errStatusInvalid)
	case errors.Is(err, docfilter.ErrInvalidValidity):
		writeError(w, http.StatusBadRequest, errValidityInvalid)
	case errors.Is(err, docfilter.ErrInvalidAttachments):
		writeError(w, http.StatusBadRequest, errAttachmentsInvalid)
	default:
		return f, true
	}
	return docfilter.Filter{}, false
}

// mcpBooksAdapter backs the list_books tool with doclist.Books.
type mcpBooksAdapter struct{ db *db.DB }

func (a mcpBooksAdapter) Books(ctx context.Context, claimsJSON string) ([]mcp.BookUse, error) {
	books, err := doclist.Books(ctx, a.db, claimsJSON)
	if err != nil {
		return nil, err
	}
	out := make([]mcp.BookUse, len(books))
	for i, b := range books {
		out[i] = mcp.BookUse(b)
	}
	return out, nil
}

// booksHandler lists the books visible documents name (GET /api/v1/books),
// for the import form's choice of books.
func booksHandler(database *db.DB, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		books, err := doclist.Books(r.Context(), database, principal.ClaimsJSON)
		if err != nil {
			logger.Error("list books failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"books": books})
	})
}
