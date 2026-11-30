// Audit-log read for the MCP read_audit_log tool —
// admin-or-supervisor. audit.event is deny-all under RLS, so this checks callerCanSeeAll
// explicitly and then reads via the privileged pool (db.Pool(), which bypasses
// RLS), exactly the shape securityAlertsHandler uses for audit.security_event.
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// auditWhere builds the WHERE clauses and their arguments for a filter, so an
// omitted field adds no constraint. $N placeholders are appended in lockstep
// with args. Shared by the MCP tool and the REST audit view so both filter
// identically; callers may append further clauses using len(args)+1.
// AuditActorRoleSQL (exported so the DB tests can run the very expression the
// read side uses) is the actor's account type: the snapshot taken when the
// event was written, or — for rows from before migration 0028 — the person's
// current role (empty when the account is gone).
const AuditActorRoleSQL = `coalesce(actor_role, (select p.role from public.profiles p where p.user_id = audit.event.supabase_user_id), '')`

func auditWhere(filter mcp.AuditFilter) (where []string, args []any) {
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	if filter.TargetType != "" {
		add("target_type = $%d", filter.TargetType)
	}
	if filter.TargetID != "" {
		add("target_id = $%d::uuid", filter.TargetID)
	}
	if filter.Action != "" {
		add("action = $%d", filter.Action)
	}
	if filter.Actor != "" {
		add("actor_name ilike '%%' || $%d || '%%'", filter.Actor)
	}
	if filter.Channel != "" {
		add("channel = $%d", filter.Channel)
	}
	for _, term := range auditSearchTerms(filter.Query) {
		add(`strpos(lower(`+auditHaystack+`), lower($%d)) > 0`, term)
	}
	if filter.Since != nil {
		add("occurred_at >= $%d", *filter.Since)
	}
	if filter.Until != nil {
		add("occurred_at <= $%d", *filter.Until)
	}
	return where, args
}

// mcpAuditAdapter implements mcp.AuditReader.
type mcpAuditAdapter struct {
	db *db.DB
}

// ReadAuditLog returns audit events matching filter, newest first. Callers who are neither admin nor supervisor
// get mcp.ErrAuditForbidden (surfaced to the model as a permission boundary),
// never rows.
func (a mcpAuditAdapter) ReadAuditLog(ctx context.Context, claimsJSON string, filter mcp.AuditFilter) ([]mcp.AuditEvent, error) {
	canSee, err := callerCanSeeAll(ctx, a.db, claimsJSON)
	if err != nil {
		return nil, err
	}
	if !canSee {
		return nil, mcp.ErrAuditForbidden
	}

	where, args := auditWhere(filter)

	query := `
		select occurred_at, coalesce(supabase_user_id::text, ''), actor_name,
		       target_type, coalesce(target_id::text, ''), action, detail,
		       coalesce(channel, ''), coalesce(token_id::text, ''), coalesce(token_label, ''),
		       ` + AuditActorRoleSQL + `
		from audit.event`
	if len(where) > 0 {
		query += " where " + strings.Join(where, " and ")
	}
	args = append(args, filter.Limit)
	query += fmt.Sprintf(" order by occurred_at desc limit $%d", len(args))

	rows, err := a.db.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []mcp.AuditEvent{}
	for rows.Next() {
		var (
			e          mcp.AuditEvent
			occurredAt time.Time
			detailRaw  []byte
		)
		if err := rows.Scan(&occurredAt, &e.SupabaseUserID, &e.ActorName,
			&e.TargetType, &e.TargetID, &e.Action, &detailRaw,
			&e.Channel, &e.TokenID, &e.TokenLabel, &e.ActorRole); err != nil {
			return nil, err
		}
		e.OccurredAt = occurredAt.UTC().Format(time.RFC3339)
		if len(detailRaw) > 0 {
			if err := json.Unmarshal(detailRaw, &e.Detail); err != nil {
				return nil, fmt.Errorf("decode audit detail: %w", err)
			}
		}
		if e.Detail == nil {
			e.Detail = map[string]any{}
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

// auditHaystack is the text a free-text search looks through: who, what, what it
// concerned (the target's id and, from the snapshot in detail, its name, title,
// reason, groups, …) and the token that was used. strpos, not LIKE, so a
// % or _ typed by the person means itself.
const auditHaystack = `actor_name || ' ' || target_type || ' ' || action || ' ' || coalesce(target_id::text, '') || ' ' || coalesce(token_label, '') || ' ' || detail::text`

// Bounds on a search: a handful of words, each of sensible length.
const (
	auditSearchMaxTerms = 8
	auditSearchMaxRunes = 100
)

// auditSearchTerms splits the search into words; every one must occur.
func auditSearchTerms(query string) []string {
	var terms []string
	for _, w := range strings.Fields(query) {
		if r := []rune(w); len(r) > auditSearchMaxRunes {
			w = string(r[:auditSearchMaxRunes])
		}
		terms = append(terms, w)
		if len(terms) == auditSearchMaxTerms {
			break
		}
	}
	return terms
}
