// Admin security-alert aggregation. internal/search's shadow query already
// writes one audit.security_event row per search whose terms hit material the
// caller could not see, but until now that was only a raw signal nobody
// looked at — no aggregation, no way to tell one stray near-miss apart from a
// user repeatedly probing for material they are not allowed to see. This surfaces
// only users whose hidden-hit count within a recent window crosses a
// threshold, i.e. an actual pattern.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// securityAlert is one user whose hidden-hit pattern crossed the threshold.
type securityAlert struct {
	UserID          string    `json:"user_id"`
	Email           string    `json:"email"`
	EventCount      int       `json:"event_count"`
	FirstOccurredAt time.Time `json:"first_occurred_at"`
	LastOccurredAt  time.Time `json:"last_occurred_at"`
}

// Defaults chosen to surface a real pattern (repeated probing) rather than
// one unlucky near-miss: 3 hidden-hit events within a day.
const (
	defaultAlertWindow    = 24 * time.Hour
	defaultAlertThreshold = 3
)

// securityAlertsHandler aggregates audit.security_event per user, admin only —
// the table has row security enabled with no policies (deny-all to
// `authenticated`, same pattern as auth_admin.mcp_tokens), so this always
// queries the privileged pool and must check admin status itself first,
// there is no RLS to fall back on.
func securityAlertsHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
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

		window := defaultAlertWindow
		if raw := r.URL.Query().Get("window_hours"); raw != "" {
			if h, err := strconv.Atoi(raw); err == nil {
				window = alertWindow(h)
			}
		}
		threshold := defaultAlertThreshold
		if raw := r.URL.Query().Get("threshold"); raw != "" {
			if t, err := strconv.Atoi(raw); err == nil && t > 0 {
				threshold = t
			}
		}

		alerts, err := securityAlertData(r.Context(), database, window, threshold)
		if err != nil {
			logger.Error("security alerts query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"window_hours": int(window.Hours()),
			"threshold":    threshold,
			"alerts":       alerts,
		})
	}
}

// securityAlertData aggregates the hidden-hit events per user within window and
// keeps those at or above threshold (shared by the REST endpoint and the MCP tool).
func securityAlertData(ctx context.Context, database *db.DB, window time.Duration, threshold int) ([]securityAlert, error) {
	rows, err := database.Pool().Query(ctx, `
		with events as (
			select e.supabase_user_id, e.occurred_at
			from audit.security_event e
			where e.occurred_at >= now() - make_interval(secs => $1::double precision)
		)
		select p.user_id::text, coalesce(p.email, ''),
		       count(*)::int as event_count,
		       min(events.occurred_at), max(events.occurred_at)
		from events
		join public.profiles p on p.user_id = events.supabase_user_id
		group by p.user_id, p.email
		having count(*) >= $2
		order by event_count desc, max(events.occurred_at) desc
	`, window.Seconds(), threshold)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// [] not nil: a nil slice marshals to null (see admin_memberships.go).
	alerts := []securityAlert{}
	for rows.Next() {
		var a securityAlert
		if err := rows.Scan(&a.UserID, &a.Email, &a.EventCount, &a.FirstOccurredAt, &a.LastOccurredAt); err != nil {
			return nil, err
		}
		alerts = append(alerts, a)
	}
	return alerts, rows.Err()
}

// maxAlertWindowHours bounds how far back alerts may be asked for. Larger
// values would overflow time.Duration (int64 nanoseconds) into a negative
// window, which the query reads as the future and answers with no alerts.
const maxAlertWindowHours = 24 * 365

// alertWindow is the window for a requested number of hours: the default when
// none (or a non-positive number) is given, capped at maxAlertWindowHours.
func alertWindow(hours int) time.Duration {
	if hours <= 0 {
		return defaultAlertWindow
	}
	return time.Duration(min(hours, maxAlertWindowHours)) * time.Hour
}
