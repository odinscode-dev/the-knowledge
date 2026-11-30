package httpapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/memory"
)

// mcpMemoryAdapter implements mcp.Memory on internal/memory. The RLS policies
// of migration 0056 decide what the caller sees; this only translates types and keeps
// internal errors away from the model. Nothing here writes the audit log or the search
// statistics: memory entries are private scratch notes (promote_memory is audited by
// add_knowledge, which it runs).
type mcpMemoryAdapter struct {
	svc    *memory.Service
	logger *slog.Logger
}

// newMCPMemoryAdapter builds the adapter; ttlDays is KS_MEMORY_TTL_DAYS.
func newMCPMemoryAdapter(database *db.DB, ttlDays int, logger *slog.Logger) mcpMemoryAdapter {
	return mcpMemoryAdapter{svc: memory.New(database, ttlDays, logger), logger: logger}
}

func (a mcpMemoryAdapter) TTLDays() int { return a.svc.TTLDays() }

func (a mcpMemoryAdapter) Remember(ctx context.Context, claimsJSON, project, text string, tags []string) (mcp.MemoryEntry, error) {
	e, err := a.svc.Remember(ctx, claimsJSON, project, text, tags)
	if err != nil {
		return mcp.MemoryEntry{}, a.safe("remember", err)
	}
	return toMCPMemory(e), nil
}

func (a mcpMemoryAdapter) Recall(ctx context.Context, claimsJSON, project, query string, limit int) ([]mcp.MemoryEntry, error) {
	list, err := a.svc.Recall(ctx, claimsJSON, project, query, limit)
	if err != nil {
		return nil, a.safe("recall", err)
	}
	return toMCPMemories(list), nil
}

func (a mcpMemoryAdapter) Get(ctx context.Context, claimsJSON, id string) (mcp.MemoryEntry, error) {
	e, err := a.svc.Get(ctx, claimsJSON, id)
	if err != nil {
		return mcp.MemoryEntry{}, a.safe("read", err)
	}
	return toMCPMemory(e), nil
}

func (a mcpMemoryAdapter) Forget(ctx context.Context, claimsJSON, id string) error {
	if err := a.svc.Forget(ctx, claimsJSON, id); err != nil {
		return a.safe("forget", err)
	}
	return nil
}

func (a mcpMemoryAdapter) List(ctx context.Context, claimsJSON, project string, limit int) ([]mcp.MemoryEntry, int, error) {
	list, total, err := a.svc.List(ctx, claimsJSON, project, limit)
	if err != nil {
		return nil, 0, a.safe("list", err)
	}
	return toMCPMemories(list), total, nil
}

// safe passes the package's caller-facing errors on and replaces everything else.
func (a mcpMemoryAdapter) safe(op string, err error) error {
	if errors.Is(err, memory.ErrInvalid) || errors.Is(err, memory.ErrNotFound) || errors.Is(err, memory.ErrFull) {
		return err
	}
	a.logger.Error("memory "+op+" failed", "err", err)
	return errors.New("internal error in the working memory")
}

func toMCPMemory(e memory.Entry) mcp.MemoryEntry {
	return mcp.MemoryEntry{
		ID: e.ID, Project: e.Project, Text: e.Text, Tags: e.Tags,
		CreatedAt: e.CreatedAt, LastRecalledAt: e.LastRecalledAt, ExpiresAt: e.ExpiresAt,
	}
}

func toMCPMemories(list []memory.Entry) []mcp.MemoryEntry {
	out := make([]mcp.MemoryEntry, len(list))
	for i, e := range list {
		out[i] = toMCPMemory(e)
	}
	return out
}
