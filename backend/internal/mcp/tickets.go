package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Tickets: documents name the tickets they belong to; a resolved ticket whose
// linked documents did not change since is a hint to record the decision.

const (
	linkTicketsToolName        = "link_tickets"
	documentsForTicketToolName = "documents_for_ticket"
	ticketHintsToolName        = "ticket_hints"
)

// TicketDoc is a document a ticket lookup or hint names.
type TicketDoc struct {
	DocumentID string `json:"document_id"`
	Title      string `json:"title"`
}

// TicketHint is a resolved ticket whose decision may not be recorded yet.
type TicketHint struct {
	Ticket     string      `json:"ticket"`
	Summary    string      `json:"summary"`
	ResolvedAt time.Time   `json:"resolved_at"`
	Documents  []TicketDoc `json:"documents"`
}

// TicketStore is the capability behind the ticket tools; errors are safe to show.
type TicketStore interface {
	Link(ctx context.Context, claimsJSON, docID string, add, remove []string) ([]string, error)
	ForDocument(ctx context.Context, claimsJSON, docID string) ([]string, error)
	DocumentsFor(ctx context.Context, claimsJSON, ticket string) ([]TicketDoc, error)
	Hints(ctx context.Context, claimsJSON, prefix string) ([]TicketHint, error)
	CheckerOn() bool
}

// SetTickets adds the ticket tools' backing store to the server.
func (s *Server) SetTickets(t TicketStore) { s.tickets = t }

func ticketToolDefinitions() []any {
	list := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 50, "description": desc}
	}
	return []any{
		map[string]any{
			"name":  linkTicketsToolName,
			"title": "Link a document to tickets",
			"description": "Adds and/or removes ticket links of a document (ticket ids like TK-15). read_knowledge shows them, documents_for_ticket finds the documents of a ticket, and when a linked ticket is resolved while none of its documents changed since, ticket_hints reminds you to record the decision. " +
				"Only who may change the document may change its links. Audited. To link back from the ticket, add a comment with the document's id there (call_with_secret, if your token may use secrets).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"document_id": map[string]any{"type": "string"},
					"add":         list("Ticket ids to link."),
					"remove":      list("Ticket ids to unlink."),
				},
				"required": []string{"document_id"},
			},
		},
		map[string]any{
			"name":        documentsForTicketToolName,
			"title":       "Documents of a ticket",
			"description": "Lists the documents you can see that are linked to a ticket.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"ticket": map[string]any{"type": "string", "description": "A ticket id like TK-15."}},
				"required":   []string{"ticket"},
			},
		},
		map[string]any{
			"name":  ticketHintsToolName,
			"title": "Resolved tickets to record",
			"description": "Tickets that were resolved after the last change of every document linked to them (that you can see): the decision or result may not be written down yet. " +
				"A hint disappears once one of its documents is updated (patch_knowledge or update_knowledge) — or unlink the ticket if nothing is to be recorded.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"ticket_project": map[string]any{"type": "string", "description": "Optional. Only tickets of this project, e.g. TK."}},
			},
		},
	}
}

func (s *Server) callTickets(ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.tickets == nil {
		return toolError("tickets are not available on this server"), nil
	}
	var a struct {
		DocumentID    string   `json:"document_id"`
		Add           []string `json:"add"`
		Remove        []string `json:"remove"`
		Ticket        string   `json:"ticket"`
		TicketProject string   `json:"ticket_project"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return argsError(err)
		}
	}
	switch name {
	case linkTicketsToolName:
		if strings.TrimSpace(a.DocumentID) == "" {
			return toolError("document_id is required"), nil
		}
		if len(a.Add)+len(a.Remove) == 0 {
			return toolError("add or remove at least one ticket"), nil
		}
		tickets, err := s.tickets.Link(ctx, claimsJSON, strings.TrimSpace(a.DocumentID), a.Add, a.Remove)
		if err != nil {
			return toolError(err.Error()), nil
		}
		text := "The document has no ticket links now."
		if len(tickets) > 0 {
			text = "The document is linked to: " + strings.Join(tickets, ", ") + "."
		}
		if !s.tickets.CheckerOn() {
			text += " (This server does not check ticket states, so no hints will appear.)"
		}
		return textResult(text, map[string]any{"tickets": tickets}), nil
	case documentsForTicketToolName:
		docs, err := s.tickets.DocumentsFor(ctx, claimsJSON, a.Ticket)
		if err != nil {
			return toolError(err.Error()), nil
		}
		if len(docs) == 0 {
			return textResult("No document you can see is linked to "+strings.ToUpper(strings.TrimSpace(a.Ticket))+".", map[string]any{"documents": docs}), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d document(s) linked to %s:", len(docs), strings.ToUpper(strings.TrimSpace(a.Ticket)))
		for _, d := range docs {
			fmt.Fprintf(&b, "\n- %q (document_id=%s)", d.Title, d.DocumentID)
		}
		return textResult(b.String(), map[string]any{"documents": docs}), nil
	case ticketHintsToolName:
		hints, err := s.tickets.Hints(ctx, claimsJSON, a.TicketProject)
		if err != nil {
			return toolError(err.Error()), nil
		}
		return textResult(formatTicketHints(hints, s.tickets.CheckerOn()), map[string]any{"hints": hints}), nil
	}
	return toolError("unknown tool: " + name), nil
}

func formatTicketHints(hints []TicketHint, checkerOn bool) string {
	if !checkerOn {
		return "This server does not check ticket states (KS_YOUTRACK_URL is not set), so there are no hints."
	}
	if len(hints) == 0 {
		return "No resolved ticket waits for its decision to be recorded."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d resolved ticket(s) whose documents did not change since:", len(hints))
	for _, h := range hints {
		fmt.Fprintf(&b, "\n- %s %q, resolved %s:", h.Ticket, h.Summary, h.ResolvedAt.Format("2006-01-02"))
		for _, d := range h.Documents {
			fmt.Fprintf(&b, " %q (document_id=%s)", d.Title, d.DocumentID)
		}
	}
	b.WriteString("\nRecord the decision or result in one of them (patch_knowledge), or unlink the ticket if nothing is to be recorded.")
	return b.String()
}
