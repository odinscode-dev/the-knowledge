package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// mcpOperatorAdapter implements mcp.Operator on the cores the REST admin
// endpoints use, behind the same admin-or-supervisor check.
type mcpOperatorAdapter struct {
	db        *db.DB
	backupDir string
	logger    *slog.Logger
}

func (a mcpOperatorAdapter) staff(ctx context.Context, claimsJSON string) error {
	ok, err := callerCanSeeAll(ctx, a.db, claimsJSON)
	if err != nil {
		a.logger.Error("operator permission check failed", "err", err)
		return errors.New("internal error while checking your permissions")
	}
	if !ok {
		return mcp.ErrOperatorForbidden
	}
	return nil
}

func (a mcpOperatorAdapter) fail(what string, err error) error {
	a.logger.Error("operator view failed", "view", what, "err", err)
	return errors.New("internal error while reading " + what)
}

func (a mcpOperatorAdapter) Settings(ctx context.Context, claimsJSON string) (any, error) {
	s, err := readSettings(ctx, a.db, claimsJSON)
	if err != nil {
		return nil, a.fail("the settings", err)
	}
	return s, nil
}

func (a mcpOperatorAdapter) SystemOverview(ctx context.Context, claimsJSON string) (any, error) {
	if err := a.staff(ctx, claimsJSON); err != nil {
		return nil, err
	}
	return systemOverviewData(ctx, a.db, a.logger), nil
}

func (a mcpOperatorAdapter) BackupStatus(ctx context.Context, claimsJSON string) (any, error) {
	if err := a.staff(ctx, claimsJSON); err != nil {
		return nil, err
	}
	ov, err := backupOverview(ctx, a.db, a.backupDir)
	if err != nil {
		return nil, a.fail("the backup status", err)
	}
	return ov, nil
}

// securityAlertView is an alert as the tool shows it: the login, not the
// internal e-mail address or id.
type securityAlertView struct {
	Login           string    `json:"login"`
	EventCount      int       `json:"event_count"`
	FirstOccurredAt time.Time `json:"first_occurred_at"`
	LastOccurredAt  time.Time `json:"last_occurred_at"`
}

func (a mcpOperatorAdapter) SecurityAlerts(ctx context.Context, claimsJSON string, windowHours, threshold int) (any, error) {
	if err := a.staff(ctx, claimsJSON); err != nil {
		return nil, err
	}
	window := alertWindow(windowHours)
	if threshold <= 0 {
		threshold = defaultAlertThreshold
	}
	alerts, err := securityAlertData(ctx, a.db, window, threshold)
	if err != nil {
		return nil, a.fail("the security alerts", err)
	}
	views := make([]securityAlertView, 0, len(alerts))
	for _, al := range alerts {
		views = append(views, securityAlertView{
			Login: emailToLogin(al.Email), EventCount: al.EventCount,
			FirstOccurredAt: al.FirstOccurredAt, LastOccurredAt: al.LastOccurredAt,
		})
	}
	return map[string]any{"window_hours": int(window.Hours()), "threshold": threshold, "alerts": views}, nil
}
