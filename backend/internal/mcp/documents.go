package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/source"
)

// Listing and reading whole documents, and what is about to expire.

func expiringToolDefinition() map[string]any {
	return map[string]any{
		"name":        expiringToolName,
		"title":       "Expiring knowledge",
		"description": "Lists documents whose valid_until falls within the given lead time — the deliberately narrow answer to \"what's about to fall out of search\", not a general browse tool. Once valid_until passes, a document stops appearing in search_knowledge for an ordinary user (admin/supervisor keep seeing it, marked expired); check this periodically or when told to review a document's owner so a renewal or successor can be prepared before that happens. Only lists what the calling user may already see (same visibility rules as everywhere else).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"days": map[string]any{
					"type":        "integer",
					"description": fmt.Sprintf("How many days ahead to look (1-%d, default %d).", expiringMaxDays, expiringDefaultDays),
					"minimum":     1,
					"maximum":     expiringMaxDays,
				},
			},
		},
	}
}

func (s *Server) callExpiringSoon(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.expiry == nil {
		return toolError("expiry checking is not available on this server"), nil
	}
	var a struct {
		Days int `json:"days"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	days := a.Days
	if days <= 0 {
		days = expiringDefaultDays
	}
	if days > expiringMaxDays {
		days = expiringMaxDays
	}

	docs, err := s.expiry.ExpiringSoon(ctx, claimsJSON, days)
	if err != nil {
		s.logger.Error("mcp expiring_knowledge failed", "err", err)
		return toolError("internal error while listing expiring documents"), nil
	}

	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatExpiringDocs(docs, days)}},
		"structuredContent": map[string]any{"documents": docs, "days": days},
		"isError":           false,
	}, nil
}

func listKnowledgeToolDefinition() map[string]any {
	return map[string]any{
		"name":        listKnowledgeToolName,
		"title":       "List knowledge",
		"description": "Lists documents page by page without a search term: id, title, the departments each is filed under, and its status (approved, pending, or rejected with the reason an admin/supervisor gave; valid; expired). Use it to go through everything — for example to file documents under departments with assign_document_to_department — where search_knowledge cannot, because it needs a query and returns at most 50 hits. Oldest first unless `sort` and `order` say otherwise (by creation date, change date or title; ascending or descending). Pages are cursor-based: pass the previous result's next_cursor as `after` to get the next page, with the same `sort` and `order`; an empty next_cursor means the last page. The cursor keeps working while you change departments in between, so filing documents away never makes a page skip one. `total` is the number of documents matching the filters, not only this page. Only lists what the calling user may see (same visibility rules as everywhere else), and only the departments they may see.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"department": map[string]any{
					"type":        "string",
					"description": "Optional. Only documents filed under this department — id or name (see list_departments). A department the caller cannot see is reported as unknown.",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "Optional. Only documents whose title contains this text, ignoring case.",
				},
				"sort": map[string]any{
					"type":        "string",
					"enum":        []string{"created", "updated", "title"},
					"description": "Optional. Order by creation date (default), last change, or title (dictionary order).",
				},
				"order": map[string]any{
					"type":        "string",
					"enum":        []string{"asc", "desc"},
					"description": "Optional. asc (default: oldest first, A to Z) or desc.",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": fmt.Sprintf("Page size (1-%d, default %d).", listKnowledgeMaxLimit, listKnowledgeDefaultLimit),
					"minimum":     1,
					"maximum":     listKnowledgeMaxLimit,
				},
				"after": map[string]any{
					"type":        "string",
					"description": "Optional. The next_cursor of the previous page. Omit for the first page.",
				},
				"status":      filterFieldSchemas()["status"],
				"validity":    filterFieldSchemas()["validity"],
				"attachments": filterFieldSchemas()["attachments"],
			},
		},
	}
}

func (s *Server) callListKnowledge(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.lister == nil {
		return toolError("listing documents is not available on this server"), nil
	}
	var a struct {
		Department  string `json:"department"`
		Title       string `json:"title"`
		Sort        string `json:"sort"`
		Order       string `json:"order"`
		Limit       int    `json:"limit"`
		After       string `json:"after"`
		Status      string `json:"status"`
		Validity    string `json:"validity"`
		Attachments string `json:"attachments"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	filter, problem := parseFilter(a.Status, a.Validity, a.Attachments)
	if problem != "" {
		return toolError(problem), nil
	}
	switch a.Sort {
	case "", "created", "updated", "title":
	default:
		return toolError("sort must be created, updated or title"), nil
	}
	switch a.Order {
	case "", "asc", "desc":
	default:
		return toolError("order must be asc or desc"), nil
	}
	limit := a.Limit
	if limit <= 0 {
		limit = listKnowledgeDefaultLimit
	}
	if limit > listKnowledgeMaxLimit {
		limit = listKnowledgeMaxLimit
	}

	page, err := s.lister.ListDocuments(ctx, claimsJSON, DocumentListQuery{
		Department: a.Department, Title: a.Title, Sort: a.Sort, Order: a.Order, Limit: limit, After: a.After,
		Filter: filter,
	})
	if err != nil {
		if errors.Is(err, ErrUnknownDepartment) || errors.Is(err, ErrInvalidCursor) {
			return toolError(err.Error()), nil
		}
		s.logger.Error("mcp list_knowledge failed", "err", err)
		return toolError("internal error while listing documents"), nil
	}
	if page.Documents == nil {
		page.Documents = []DocumentSummary{}
	}

	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": formatDocumentList(page)}},
		"structuredContent": page,
		"isError":           false,
	}, nil
}

// formatDocumentList renders list_knowledge's result as readable text.
func formatDocumentList(page DocumentListPage) string {
	if len(page.Documents) == 0 {
		return "No documents (either none match, or none you may see)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d document(s):\n", len(page.Documents), page.Total)
	for i, d := range page.Documents {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, d.Title)
		names := make([]string, 0, len(d.Departments))
		for _, dep := range d.Departments {
			names = append(names, dep.Name)
		}
		fmt.Fprintf(&b, "   document_id=%s, chunks=%d, departments=[%s]", d.DocumentID, d.ChunkCount, strings.Join(names, ", "))
		b.WriteString(draftMark(d))
		if !d.Valid {
			b.WriteString(", invalidated")
		}
		if d.Expired {
			b.WriteString(", expired")
		}
		b.WriteString("\n")
		for _, note := range lapseNotes(d) {
			fmt.Fprintf(&b, "   %s\n", note)
		}
		if note := rejectionNote(d); note != "" {
			fmt.Fprintf(&b, "   %s\n", note)
		}
	}
	if page.NextCursor != "" {
		fmt.Fprintf(&b, "\nMore documents follow: pass after=%q for the next page.\n", page.NextCursor)
	}
	return b.String()
}

// readKnowledgeDefaultChars / readKnowledgeMaxChars bound one page of
// read_knowledge, in characters (not bytes): a long document comes in pages so
// one call cannot flood the agent's context.
const (
	readKnowledgeDefaultChars = 30000
	readKnowledgeMaxChars     = 100000
)

func readKnowledgeToolDefinition() map[string]any {
	return map[string]any{
		"name":  readKnowledgeToolName,
		"title": "Read knowledge",
		"description": fmt.Sprintf(
			"Reads ONE whole document by id: its complete text, not passages. search_knowledge finds; this reads. Use it when you must know everything a document says — before update_knowledge (which replaces the whole text), when a search hit is only a fragment (a hit names its place, e.g. `chunk=3 of 12`), or to follow a document you were pointed to. The text is returned in pages of up to %d characters (default %d): if `complete` is false, call again with `offset` set to the returned `next_offset` — pages follow each other exactly, nothing repeats and nothing is skipped. A document stored before raw texts were kept is put together from its chunks and marked `text_is_approximate` (passages may repeat, paragraph breaks may be lost). Only what the calling user may see (same visibility rules as everywhere else); an id you may not see is reported as unknown. Its status is in the header: pending (awaiting approval) or rejected — then the reason is given, and update_knowledge resubmits it. Documents can be expired or invalidated — `expired`/`valid` say so.",
			readKnowledgeMaxChars, readKnowledgeDefaultChars,
		),
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"document_id"},
			"properties": map[string]any{
				"document_id": map[string]any{
					"type":        "string",
					"description": "The document's id, from search_knowledge, list_knowledge or an earlier add_knowledge.",
				},
				"offset": map[string]any{
					"type":        "integer",
					"description": "Optional. Character position to start at (0 = the beginning). Pass the previous page's next_offset for the next page.",
					"minimum":     0,
				},
				"max_chars": map[string]any{
					"type":        "integer",
					"description": fmt.Sprintf("Optional. Page size in characters (1-%d, default %d).", readKnowledgeMaxChars, readKnowledgeDefaultChars),
					"minimum":     1,
					"maximum":     readKnowledgeMaxChars,
				},
			},
		},
	}
}

// documentPage is one page of a read_knowledge answer.
type documentPage struct {
	DocumentSummary
	Book              *source.Book `json:"book,omitempty"`
	ContentType       string       `json:"content_type,omitempty"`
	TextIsApproximate bool         `json:"text_is_approximate"`
	IndexStatus       string       `json:"index_status,omitempty"`
	IndexStatusDetail string       `json:"index_status_detail,omitempty"`
	GraphStatus       string       `json:"graph_status,omitempty"`
	GraphStatusDetail string       `json:"graph_status_detail,omitempty"`
	// Tickets are the tickets the document is linked to.
	Tickets []string `json:"tickets,omitempty"`
	// TextLength is the whole text's length in characters; Offset and NextOffset
	// are positions in it. NextOffset is 0 (omitted) on the last page.
	TextLength int    `json:"text_length"`
	Offset     int    `json:"offset"`
	NextOffset int    `json:"next_offset,omitempty"`
	Complete   bool   `json:"complete"`
	Text       string `json:"text"`
}

// pageOf cuts one page out of a whole text by characters (never inside a
// multi-byte character), and reports where the next one starts.
func pageOf(text string, offset, maxChars int) (page string, next int, complete bool, total int) {
	runes := []rune(text)
	total = len(runes)
	if offset > total {
		offset = total
	}
	end := offset + maxChars
	if end >= total {
		return string(runes[offset:]), 0, true, total
	}
	return string(runes[offset:end]), end, false, total
}

func (s *Server) callReadKnowledge(ctx context.Context, claimsJSON string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.lister == nil {
		return toolError("reading documents is not available on this server"), nil
	}
	var a struct {
		DocumentID string `json:"document_id"`
		Offset     int    `json:"offset"`
		MaxChars   int    `json:"max_chars"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	if strings.TrimSpace(a.DocumentID) == "" {
		return toolError("document_id is required"), nil
	}
	if a.Offset < 0 {
		return toolError("offset must not be negative"), nil
	}
	maxChars := a.MaxChars
	if maxChars <= 0 {
		maxChars = readKnowledgeDefaultChars
	}
	if maxChars > readKnowledgeMaxChars {
		maxChars = readKnowledgeMaxChars
	}

	doc, err := s.lister.ReadDocument(ctx, claimsJSON, strings.TrimSpace(a.DocumentID))
	if err != nil {
		if errors.Is(err, ErrDocumentNotFound) {
			return toolError(ErrDocumentNotFound.Error()), nil
		}
		s.logger.Error("mcp read_knowledge failed", "err", err)
		return toolError("internal error while reading the document"), nil
	}

	text, next, complete, total := pageOf(doc.Text, a.Offset, maxChars)
	if doc.Departments == nil {
		doc.Departments = []DocumentDepartment{}
	}
	page := documentPage{
		DocumentSummary: doc.DocumentSummary, ContentType: doc.ContentType,
		Book:              doc.Book,
		TextIsApproximate: doc.TextIsApproximate,
		IndexStatus:       doc.IndexStatus,
		IndexStatusDetail: doc.IndexStatusDetail,
		GraphStatus:       doc.GraphStatus,
		GraphStatusDetail: doc.GraphStatusDetail,
		TextLength:        total, Offset: min(a.Offset, total), NextOffset: next, Complete: complete, Text: text,
	}
	rendered := formatDocumentPage(page)
	if s.tickets != nil {
		if tickets, err := s.tickets.ForDocument(ctx, claimsJSON, doc.DocumentID); err == nil && len(tickets) > 0 {
			page.Tickets = tickets
			rendered = "Tickets: " + strings.Join(tickets, ", ") + "\n" + rendered
		}
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": rendered}},
		"structuredContent": page,
		"isError":           false,
	}, nil
}

// formatDocumentPage renders one page of read_knowledge as readable text: a
// header, the text, and what to do next.
func formatDocumentPage(p documentPage) string {
	var b strings.Builder
	names := make([]string, 0, len(p.Departments))
	for _, dep := range p.Departments {
		names = append(names, dep.Name)
	}
	fmt.Fprintf(&b, "%s\n(document_id=%s, chunks=%d, departments=[%s]", p.Title, p.DocumentID, p.ChunkCount, strings.Join(names, ", "))
	b.WriteString(draftMark(p.DocumentSummary))
	if !p.Valid {
		b.WriteString(", invalidated")
	}
	if p.Expired {
		b.WriteString(", expired")
	}
	if p.IndexStatus != "" {
		fmt.Fprintf(&b, ", index=%s", p.IndexStatus)
	}
	b.WriteString(")\n")
	if p.Book != nil {
		fmt.Fprintf(&b, "Source: book %q, %s (pages are marked in the text as <!-- page N -->)\n", p.Book.Title, p.Book.Edition)
	}
	if note := rejectionNote(p.DocumentSummary); note != "" {
		fmt.Fprintf(&b, "%s\n", note)
	}
	if note := indexNote(p.IndexStatus, p.IndexStatusDetail, p.GraphStatus, p.GraphStatusDetail); note != "" {
		fmt.Fprintf(&b, "%s\n", note)
	}
	if p.TextIsApproximate {
		b.WriteString("Note: this document has no stored raw text; the text below is put together from its chunks, so passages may repeat and paragraph breaks may be lost.\n")
	}
	if p.TextLength == 0 {
		b.WriteString("\n(This document has no text.)\n")
		return b.String()
	}
	fmt.Fprintf(&b, "\n%s\n", p.Text)
	if p.Complete {
		fmt.Fprintf(&b, "\n— end of document (%d characters).\n", p.TextLength)
	} else {
		fmt.Fprintf(&b, "\n— characters %d-%d of %d. NOT the whole document yet: call read_knowledge again with offset=%d for the next page.\n", p.Offset, p.NextOffset, p.TextLength, p.NextOffset)
	}
	return b.String()
}

// formatExpiringDocs renders expiring_knowledge's result as readable text.
func formatExpiringDocs(docs []ExpiringDocument, days int) string {
	if len(docs) == 0 {
		return fmt.Sprintf("Nothing expiring in the next %d day(s) (either none do, or none you may see).", days)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d document(s) expiring within %d day(s):\n", len(docs), days)
	for i, d := range docs {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, d.Title)
		fmt.Fprintf(&b, "   valid_until=%s, document_id=%s\n", d.ValidUntil.Format(time.RFC3339), d.DocumentID)
		if d.CreatedByName != nil {
			fmt.Fprintf(&b, "   created by %s\n", *d.CreatedByName)
		}
	}
	return b.String()
}
