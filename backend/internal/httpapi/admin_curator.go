package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// curatorFinding is a finding with the document's title, as far as the caller may see it.
type curatorFinding struct {
	curator.Finding
	// Title is "" for a document the caller cannot see.
	Title string `json:"title"`
}

// curatorMute is a mute with the document's title, as far as the caller may see it.
type curatorMute struct {
	curator.MuteInfo
	Title string `json:"title"`
}

// curatorReport is curator.Report with titles added to the findings and mutes.
type curatorReport struct {
	curator.Report
	Findings []curatorFinding `json:"findings"`
	Resolved []curatorFinding `json:"resolved"`
	Mutes    []curatorMute    `json:"mutes"`
}

// curatorReportData reads the report for an admin or supervisor: the findings on the
// backend's own connection (the curator schema is deny-all through RLS), the titles under the
// caller's own rights, so the report never shows a title the person could not read anyway.
func curatorReportData(ctx context.Context, database *db.DB, svc *curator.Service, claimsJSON string, f curator.Filter) (curatorReport, error) {
	r, err := svc.Report(ctx, f)
	if err != nil {
		return curatorReport{}, err
	}
	ids := make([]string, 0, len(r.Findings)+len(r.Resolved)+len(r.Mutes))
	for _, x := range r.Findings {
		ids = append(ids, x.DocumentID)
	}
	for _, x := range r.Resolved {
		ids = append(ids, x.DocumentID)
	}
	for _, m := range r.Mutes {
		ids = append(ids, m.DocumentID)
	}
	titles, err := visibleTitles(ctx, database, claimsJSON, ids)
	if err != nil {
		return curatorReport{}, err
	}
	withTitles := func(in []curator.Finding) []curatorFinding {
		out := make([]curatorFinding, 0, len(in))
		for _, x := range in {
			out = append(out, curatorFinding{Finding: x, Title: titles[x.DocumentID]})
		}
		return out
	}
	out := curatorReport{
		Report:   r,
		Findings: withTitles(r.Findings),
		Resolved: withTitles(r.Resolved),
		Mutes:    make([]curatorMute, 0, len(r.Mutes)),
	}
	for _, m := range r.Mutes {
		out.Mutes = append(out.Mutes, curatorMute{MuteInfo: m, Title: titles[m.DocumentID]})
	}
	return out, nil
}

// visibleTitles reads the titles of the documents the caller may see, by id.
func visibleTitles(ctx context.Context, database *db.DB, claimsJSON string, ids []string) (map[string]string, error) {
	titles := map[string]string{}
	if len(ids) == 0 {
		return titles, nil
	}
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id::text, title from public.documents where id = any ($1::uuid[])`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, title string
			if err := rows.Scan(&id, &title); err != nil {
				return err
			}
			titles[id] = title
		}
		return rows.Err()
	})
	return titles, err
}

// curatorHandler answers GET /api/v1/admin/curator — admin and supervisor only, checked here,
// since the curator's tables have no policy to fall back on. Optional filters: kind,
// severity, limit; format=json or format=markdown answers a file to save (the export). Switched off, the answer says so and holds no findings.
func curatorHandler(database *db.DB, svc *curator.Service, logger *slog.Logger) http.HandlerFunc {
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
		if format := r.URL.Query().Get("format"); format != "" && format != "json" && format != "markdown" {
			writeError(w, http.StatusBadRequest, errCuratorFormatInvalid)
			return
		}
		limit, ok := boundedIntParam(w, r, "limit", curator.DefaultReportLimit, curator.MaxReportLimit)
		if !ok {
			return
		}
		q := r.URL.Query()
		report, err := curatorReportData(r.Context(), database, svc, principal.ClaimsJSON, curator.Filter{
			Kind: curator.Kind(q.Get("kind")), Severity: curator.Severity(q.Get("severity")), Limit: limit,
		})
		switch {
		case errors.Is(err, curator.ErrUnknownFilter):
			writeError(w, http.StatusBadRequest, errCuratorFilterInvalid)
		case err != nil:
			logger.Error("curator report failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			writeCuratorReport(w, r.URL.Query().Get("format"), report)
		}
	}
}
