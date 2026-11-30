package mcp

import (
	"context"
	"encoding/json"
	"errors"
)

const (
	readSettingsToolName   = "read_settings"
	systemOverviewToolName = "system_overview"
	securityAlertsToolName = "security_alerts"
	backupStatusToolName   = "backup_status"
)

// ErrOperatorForbidden is what an Operator returns when the caller is neither
// admin nor supervisor — surfaced verbatim, like ErrAuditForbidden.
var ErrOperatorForbidden = errors.New("only an administrator or supervisor may read this")

// Operator is the read-only view of the installation the web dashboard gives
// admin and supervisor: settings, disk/database/storage use, security
// alerts and backup status. Each method returns the same structure the matching
// REST endpoint answers with; nothing here changes anything, and nothing here
// returns a secret (no backup credentials, no tokens).
type Operator interface {
	Settings(ctx context.Context, claimsJSON string) (any, error)
	SystemOverview(ctx context.Context, claimsJSON string) (any, error)
	SecurityAlerts(ctx context.Context, claimsJSON string, windowHours, threshold int) (any, error)
	BackupStatus(ctx context.Context, claimsJSON string) (any, error)
}

// SetOperator adds the operator read tools to the server.
func (s *Server) SetOperator(o Operator) { s.operator = o }

func emptyObjectSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func operatorToolDefinitions() []any {
	return []any{
		map[string]any{
			"name":  readSettingsToolName,
			"title": "Read settings",
			"description": "Reads the installation's settings: whether approval is required before new documents from user1/user2 accounts become visible (approval_required), the company name and the default language. " +
				"Anyone may read them; changing them is for an admin in the web interface.",
			"inputSchema": emptyObjectSchema(),
		},
		map[string]any{
			"name":  systemOverviewToolName,
			"title": "System overview",
			"description": "ADMIN OR SUPERVISOR ONLY. How full the server is: disk (total, used, available bytes), the database and the stored files (count and bytes). " +
				"A figure that could not be read is null. Use it to notice a filling disk before it becomes a problem.",
			"inputSchema": emptyObjectSchema(),
		},
		map[string]any{
			"name":  securityAlertsToolName,
			"title": "Security alerts",
			"description": "ADMIN OR SUPERVISOR ONLY. Accounts whose searches, repeatedly, had documents they may not see among their best matches: count and time span per account (login), within a window (default 24 hours) and at or above a threshold (default 3 such searches). " +
				"An empty list means no pattern. A single hit is usually a near-miss; a repeated pattern is worth asking about.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"window_hours": map[string]any{"type": "integer", "minimum": 1, "description": "Optional. How far back to look, in hours (default 24)."},
					"threshold":    map[string]any{"type": "integer", "minimum": 1, "description": "Optional. Minimum number of searches with hidden hits to report an account (default 3)."},
				},
			},
		},
		map[string]any{
			"name":  backupStatusToolName,
			"title": "Backup status",
			"description": "ADMIN OR SUPERVISOR ONLY. Whether backups run: health (ok, stale, failed, never, not configured), when the last one succeeded, what is kept, when the next one runs (schedule: time, time zone, whether it comes from the settings or the .env) and how the off-site copy is doing. " +
				"Read-only: it never shows backup contents or credentials, and cannot start or change a backup.",
			"inputSchema": emptyObjectSchema(),
		},
	}
}

func (s *Server) callOperator(ctx context.Context, claimsJSON, tool string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.operator == nil {
		return toolError("this view is not available on this server"), nil
	}
	var (
		out any
		err error
	)
	switch tool {
	case readSettingsToolName:
		out, err = s.operator.Settings(ctx, claimsJSON)
	case systemOverviewToolName:
		out, err = s.operator.SystemOverview(ctx, claimsJSON)
	case backupStatusToolName:
		out, err = s.operator.BackupStatus(ctx, claimsJSON)
	case securityAlertsToolName:
		var a struct {
			WindowHours int `json:"window_hours"`
			Threshold   int `json:"threshold"`
		}
		if len(args) > 0 {
			if jerr := json.Unmarshal(args, &a); jerr != nil {
				return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
			}
		}
		out, err = s.operator.SecurityAlerts(ctx, claimsJSON, a.WindowHours, a.Threshold)
	}
	if err != nil {
		return toolError(err.Error()), nil
	}
	pretty, merr := json.MarshalIndent(out, "", "  ")
	if merr != nil {
		s.logger.Error("mcp operator marshal failed", "tool", tool, "err", merr)
		return toolError("internal error while reading this view"), nil
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(pretty)}},
		"structuredContent": out,
		"isError":           false,
	}, nil
}
