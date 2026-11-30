package httpapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/tickets"
)

// mcpTicketsAdapter implements mcp.TicketStore on internal/tickets.
type mcpTicketsAdapter struct {
	svc    *tickets.Service
	logger *slog.Logger
}

func (a mcpTicketsAdapter) CheckerOn() bool { return a.svc.CheckerOn() }

func (a mcpTicketsAdapter) Link(ctx context.Context, claimsJSON, docID string, add, remove []string) ([]string, error) {
	out, err := a.svc.Link(ctx, claimsJSON, docID, add, remove)
	return out, a.safe("link", err)
}

func (a mcpTicketsAdapter) ForDocument(ctx context.Context, claimsJSON, docID string) ([]string, error) {
	out, err := a.svc.ForDocument(ctx, claimsJSON, docID)
	return out, a.safe("read", err)
}

func (a mcpTicketsAdapter) DocumentsFor(ctx context.Context, claimsJSON, ticket string) ([]mcp.TicketDoc, error) {
	docs, err := a.svc.DocumentsFor(ctx, claimsJSON, ticket)
	if err != nil {
		return nil, a.safe("lookup", err)
	}
	out := make([]mcp.TicketDoc, len(docs))
	for i, d := range docs {
		out[i] = mcp.TicketDoc{DocumentID: d.DocumentID, Title: d.Title}
	}
	return out, nil
}

func (a mcpTicketsAdapter) Hints(ctx context.Context, claimsJSON, prefix string) ([]mcp.TicketHint, error) {
	hints, err := a.svc.Hints(ctx, claimsJSON, prefix)
	if err != nil {
		return nil, a.safe("hints", err)
	}
	out := make([]mcp.TicketHint, len(hints))
	for i, h := range hints {
		docs := make([]mcp.TicketDoc, len(h.Documents))
		for j, d := range h.Documents {
			docs[j] = mcp.TicketDoc{DocumentID: d.DocumentID, Title: d.Title}
		}
		out[i] = mcp.TicketHint{Ticket: h.Ticket, Summary: h.Summary, ResolvedAt: h.ResolvedAt, Documents: docs}
	}
	return out, nil
}

func (a mcpTicketsAdapter) safe(op string, err error) error {
	if err == nil || errors.Is(err, tickets.ErrInvalid) || errors.Is(err, tickets.ErrNotAllowed) {
		return err
	}
	a.logger.Error("tickets "+op+" failed", "err", err)
	return errors.New("internal error in the ticket links")
}
