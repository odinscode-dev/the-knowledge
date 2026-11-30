package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// curatorGap is a group of searches with the title of its best hit, as far as the caller may
// see it.
type curatorGap struct {
	curator.Gap
	TopTitle string `json:"top_title"`
}

// curatorGapReport is curator.GapReport with titles added.
type curatorGapReport struct {
	curator.GapReport
	Candidates []curatorGap `json:"candidates"`
	Decided    []curatorGap `json:"decided"`
}

// curatorGapData reads the gap analysis for an admin or supervisor: the groups from
// the anonymous search log on the backend's own connection, the titles under the caller's
// rights.
func curatorGapData(ctx context.Context, database *db.DB, svc *curator.Service, claimsJSON string, days int, cursor string, limit int) (curatorGapReport, error) {
	r, err := svc.GapsPage(ctx, days, cursor, limit)
	if err != nil {
		return curatorGapReport{}, err
	}
	ids := make([]string, 0, len(r.Candidates)+len(r.Decided))
	for _, g := range slices.Concat(r.Candidates, r.Decided) {
		if g.TopDocumentID != "" {
			ids = append(ids, g.TopDocumentID)
		}
	}
	titles, err := visibleTitles(ctx, database, claimsJSON, ids)
	if err != nil {
		return curatorGapReport{}, err
	}
	withTitles := func(in []curator.Gap) []curatorGap {
		out := make([]curatorGap, 0, len(in))
		for _, g := range in {
			out = append(out, curatorGap{Gap: g, TopTitle: titles[g.TopDocumentID]})
		}
		return out
	}
	return curatorGapReport{GapReport: r, Candidates: withTitles(r.Candidates), Decided: withTitles(r.Decided)}, nil
}

// curatorGapsHandler answers GET /api/v1/admin/curator/gaps?days=30 — admin and supervisor:
// the gap candidates of the window and the decisions taken.
func curatorGapsHandler(database *db.DB, svc *curator.Service, logger *slog.Logger) http.HandlerFunc {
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
		days, ok := boundedIntParam(w, r, "days", curator.GapDaysDefault, curator.GapDaysMax)
		if !ok {
			return
		}
		limit, ok := boundedIntParam(w, r, "limit", curator.GapPageDefault, curator.GapPageMax)
		if !ok {
			return
		}
		cursor := r.URL.Query().Get("cursor")
		if len([]rune(cursor)) > 120 {
			writeError(w, http.StatusBadRequest, errCuratorGapInvalid, errParams{"reason": "cursor is too long"})
			return
		}
		report, err := curatorGapData(r.Context(), database, svc, principal.ClaimsJSON, days, cursor, limit)
		if err != nil {
			logger.Error("curator gaps failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, report)
	}
}

// curatorGapDecisionBody is an admin's decision on a gap candidate.
type curatorGapDecisionBody struct {
	Key       string `json:"key"`
	Outcome   string `json:"outcome"`
	Reason    string `json:"reason"`
	Reference string `json:"reference"`
}

// curatorGapDecideHandler answers POST /api/v1/admin/curator/gaps/decisions — admin only. It
// stores the decision (replacing one for the same group) and the audit event in one
// transaction.
func curatorGapDecideHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		var body curatorGapDecisionBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<14))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		req, err := curator.GapDecisionRequest{
			Key: body.Key, Outcome: body.Outcome, Reason: body.Reason, Reference: body.Reference,
		}.Validate()
		if err != nil {
			writeError(w, http.StatusBadRequest, errCuratorGapInvalid, errParams{"reason": err.Error()})
			return
		}
		err = poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			if err := curator.DecideGapIn(r.Context(), tx, req, principal.UserID); err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "search_term", "", "curator_gap_decide", map[string]any{
				"name": req.Key, "outcome": req.Outcome, "reason": req.Reason, "reference": req.Reference,
			})
		})
		if err != nil {
			logger.Error("curator gap decision failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// curatorGapUndecideHandler answers DELETE /api/v1/admin/curator/gaps/decisions?key= — admin
// only, audited like the decision. The key travels in the query: it holds spaces and may hold
// a slash.
func curatorGapUndecideHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := adminCaller(w, r, database, logger)
		if !ok {
			return
		}
		key := r.URL.Query().Get("key")
		if key == "" || curator.GapKey(key) != key {
			writeError(w, http.StatusBadRequest, errCuratorGapInvalid, errParams{"reason": curator.ErrGapKey.Error()})
			return
		}
		err := poolTx(r.Context(), database.Pool(), func(tx pgx.Tx) error {
			d, err := curator.UndecideGapIn(r.Context(), tx, key)
			if err != nil {
				return err
			}
			return auditEventAs(r.Context(), tx, principal.ClaimsJSON, "search_term", "", "curator_gap_undecide", map[string]any{
				"name": d.Key, "outcome": d.Outcome, "reason": d.Reason, "reference": d.Reference,
			})
		})
		switch {
		case errors.Is(err, curator.ErrNoGapDecided):
			writeError(w, http.StatusNotFound, errCuratorGapNotFound)
		case err != nil:
			logger.Error("curator gap undecide failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
