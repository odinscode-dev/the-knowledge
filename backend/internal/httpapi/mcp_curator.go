package httpapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// mcpCuratorAdapter implements mcp.Curator on the core of GET /api/v1/admin/curator, behind
// the same admin-or-supervisor check.
type mcpCuratorAdapter struct {
	db      *db.DB
	curator *curator.Service
	logger  *slog.Logger
}

func (a mcpCuratorAdapter) Report(ctx context.Context, claimsJSON, kind, severity string, limit int) (any, error) {
	ok, err := callerCanSeeAll(ctx, a.db, claimsJSON)
	if err != nil {
		a.logger.Error("curator permission check failed", "err", err)
		return nil, errors.New("internal error while checking your permissions")
	}
	if !ok {
		return nil, mcp.ErrOperatorForbidden
	}
	report, err := curatorReportData(ctx, a.db, a.curator, claimsJSON, curator.Filter{
		Kind: curator.Kind(kind), Severity: curator.Severity(severity), Limit: limit,
	})
	switch {
	case errors.Is(err, curator.ErrUnknownFilter):
		return nil, err
	case err != nil:
		a.logger.Error("curator report failed", "err", err)
		return nil, errors.New("internal error while reading the curator's report")
	}
	return report, nil
}

func (a mcpCuratorAdapter) Gaps(ctx context.Context, claimsJSON string, days int) (any, error) {
	ok, err := callerCanSeeAll(ctx, a.db, claimsJSON)
	if err != nil {
		a.logger.Error("curator permission check failed", "err", err)
		return nil, errors.New("internal error while checking your permissions")
	}
	if !ok {
		return nil, mcp.ErrOperatorForbidden
	}
	if days == 0 {
		days = curator.GapDaysDefault
	}
	report, err := curatorGapData(ctx, a.db, a.curator, claimsJSON, days, "", curator.GapPageDefault)
	switch {
	case errors.Is(err, curator.ErrGapDays):
		return nil, err
	case err != nil:
		a.logger.Error("curator gaps failed", "err", err)
		return nil, errors.New("internal error while reading the knowledge gaps")
	}
	return report, nil
}
