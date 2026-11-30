// REST view of the write-audit trail for the admin dashboard
// — the same data and the same admin-or-supervisor rule as
// the MCP read_audit_log tool (mcp_audit.go), paged for a table instead of a
// model. audit.event is deny-all under RLS, so the admin check is explicit and
// the read goes through the privileged pool.
package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

const (
	auditPageDefault = 50
	auditPageMax     = 200
)

type auditRecord struct {
	ID             string         `json:"id"`
	OccurredAt     string         `json:"occurred_at"`
	SupabaseUserID string         `json:"supabase_user_id"`
	ActorName      string         `json:"actor_name"`
	TargetType     string         `json:"target_type"`
	TargetID       string         `json:"target_id"`
	Action         string         `json:"action"`
	Detail         map[string]any `json:"detail"`
	ActorRole      string         `json:"actor_role"`
	Channel        string         `json:"channel"`
	TokenID        string         `json:"token_id"`
	TokenLabel     string         `json:"token_label"`
}

type auditPage struct {
	Events []auditRecord `json:"events"`
	// NextCursor is set when more rows follow; pass it back as ?cursor=.
	NextCursor string `json:"next_cursor,omitempty"`
}

// auditCursor is the keyset position after the last row of a page. Ordering by
// (occurred_at, id) makes paging stable even when several events share a
// timestamp.
type auditCursor struct {
	At time.Time
	ID string
}

func (c auditCursor) encode() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.At.UTC().Format(time.RFC3339Nano) + "|" + c.ID))
}

func decodeAuditCursor(s string) (auditCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return auditCursor{}, err
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return auditCursor{}, fmt.Errorf("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return auditCursor{}, err
	}
	if !uuidPattern.MatchString(id) {
		return auditCursor{}, fmt.Errorf("malformed cursor")
	}
	return auditCursor{At: t, ID: id}, nil
}

// parseAuditTime accepts RFC 3339 or a plain date. A date given as the upper
// bound means "through the end of that day".
func parseAuditTime(s string, endOfDay bool) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t, nil
	}
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil, fmt.Errorf("expected RFC 3339 or YYYY-MM-DD, got %q", s)
	}
	if endOfDay {
		d = d.Add(24*time.Hour - time.Microsecond)
	}
	return &d, nil
}

// auditListHandler serves GET /api/v1/admin/audit — admin or supervisor.
func auditListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		canSee, err := callerCanSeeAll(r.Context(), database, principal.ClaimsJSON)
		if err != nil {
			logger.Error("admin check failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		if !canSee {
			writeError(w, http.StatusForbidden, errStaffOnly)
			return
		}

		q := r.URL.Query()
		badRequest := func(e *apiErr, params ...errParams) {
			writeError(w, http.StatusBadRequest, e, params...)
		}
		filter := mcp.AuditFilter{
			TargetType: q.Get("target_type"),
			TargetID:   q.Get("target_id"),
			Action:     q.Get("action"),
			Actor:      strings.TrimSpace(q.Get("actor")),
			Channel:    q.Get("channel"),
			Query:      q.Get("q"),
		}
		if filter.TargetID != "" && !uuidPattern.MatchString(filter.TargetID) {
			badRequest(errAuditTargetInvalid)
			return
		}
		if !validAuditChannel(filter.Channel) {
			badRequest(errAuditChannelInvalid)
			return
		}
		if filter.Since, err = parseAuditTime(q.Get("since"), false); err != nil {
			badRequest(errAuditSinceInvalid, errParams{"detail": err.Error()})
			return
		}
		if filter.Until, err = parseAuditTime(q.Get("until"), true); err != nil {
			badRequest(errAuditUntilInvalid, errParams{"detail": err.Error()})
			return
		}
		limit := auditPageDefault
		if v := q.Get("limit"); v != "" {
			n, convErr := strconv.Atoi(v)
			if convErr != nil || n < 1 || n > auditPageMax {
				badRequest(errQueryParamRange, errParams{"name": "limit", "max": auditPageMax})
				return
			}
			limit = n
		}

		where, args := auditWhere(filter)
		if c := q.Get("cursor"); c != "" {
			cur, cerr := decodeAuditCursor(c)
			if cerr != nil {
				badRequest(errAuditCursorInvalid)
				return
			}
			args = append(args, cur.At, cur.ID)
			where = append(where, fmt.Sprintf("(occurred_at, id) < ($%d, $%d::uuid)", len(args)-1, len(args)))
		}
		query := `
			select id::text, occurred_at, coalesce(supabase_user_id::text, ''), actor_name,
			       target_type, coalesce(target_id::text, ''), action, detail,
			       coalesce(channel, ''), coalesce(token_id::text, ''), coalesce(token_label, ''),
			       ` + AuditActorRoleSQL + `
			from audit.event`
		if len(where) > 0 {
			query += " where " + strings.Join(where, " and ")
		}
		// One extra row tells whether another page follows.
		args = append(args, limit+1)
		query += fmt.Sprintf(" order by occurred_at desc, id desc limit $%d", len(args))

		rows, err := database.Pool().Query(r.Context(), query, args...)
		if err != nil {
			logger.Error("audit query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		defer rows.Close()

		page := auditPage{Events: []auditRecord{}}
		var lastAt time.Time
		for rows.Next() {
			var (
				e          auditRecord
				occurredAt time.Time
				detailRaw  []byte
			)
			if err := rows.Scan(&e.ID, &occurredAt, &e.SupabaseUserID, &e.ActorName,
				&e.TargetType, &e.TargetID, &e.Action, &detailRaw,
				&e.Channel, &e.TokenID, &e.TokenLabel, &e.ActorRole); err != nil {
				logger.Error("audit scan failed", "err", err)
				writeError(w, http.StatusInternalServerError, errInternal)
				return
			}
			e.OccurredAt = occurredAt.UTC().Format(time.RFC3339)
			if len(detailRaw) > 0 {
				if err := json.Unmarshal(detailRaw, &e.Detail); err != nil {
					logger.Error("audit detail decode failed", "id", e.ID, "err", err)
					writeError(w, http.StatusInternalServerError, errInternal)
					return
				}
			}
			if e.Detail == nil {
				e.Detail = map[string]any{}
			}
			if len(page.Events) == limit {
				page.NextCursor = auditCursor{At: lastAt, ID: page.Events[limit-1].ID}.encode()
				break
			}
			page.Events = append(page.Events, e)
			lastAt = occurredAt
		}
		if err := rows.Err(); err != nil {
			logger.Error("audit rows failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, page)
	}
}

// validAuditChannel accepts the empty string (no filter) or one of the
// origins audit.log_event records.
func validAuditChannel(c string) bool {
	switch c {
	case "", "web", "api", "system":
		return true
	}
	return false
}
