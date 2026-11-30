// Membership management: who belongs to which group. Membership carries no
// role any more — it is simply the read/publish grant that feeds
// knowledge.user_group_ids() (migration 0007). Writes are role-gated in RLS:
// admin/supervisor manage anyone; user1 manages members of groups they belong
// to (memberships_insert/_delete, migration 0007).
package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// membership is one row of the group-membership list. CreatedAt is when the
// user joined the group — shown in the admin UI as "member since".
type membership struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	GroupID   string    `json:"group_id"`
	CreatedAt time.Time `json:"created_at"`
}

// membershipsListHandler lists every membership — admin sees all
// (memberships_read_self_or_admin already limits a non-admin to their own
// row; this screen is only offered to admins in the frontend). The frontend
// cross-references user_id/group_id against the users/groups lists it
// already fetched, rather than this endpoint joining and denormalizing names
// itself — the dataset is small enough that client-side joining is simpler
// than adding two more columns here.
func membershipsListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		// A plain `var` slice stays nil until the first append, and a nil slice
		// marshals to JSON `null` rather than `[]` — broke the frontend, which
		// calls .filter() on this straight off the fetch. Zero memberships is
		// an ordinary state (a fresh group, or migration 0011's cleanup), not
		// an edge case to special-case away — so it is initialized empty here.
		memberships := []membership{}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			rows, err := tx.Query(r.Context(), `
				select id::text, user_id::text, group_id::text, created_at
				from public.memberships
				order by created_at
			`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var m membership
				if err := rows.Scan(&m.ID, &m.UserID, &m.GroupID, &m.CreatedAt); err != nil {
					return err
				}
				memberships = append(memberships, m)
			}
			return rows.Err()
		})
		if err != nil {
			logger.Error("memberships query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"memberships": memberships})
	}
}

// membershipCreateBody is the JSON body for POST /api/v1/memberships.
type membershipCreateBody struct {
	UserID  string `json:"user_id"`
	GroupID string `json:"group_id"`
}

// membershipCreateHandler adds a user to a group. RLS decides whether the
// caller may (admin/supervisor, or a user1 adding a user1/user2 into a group
// they belong to) — a rejected write surfaces as 403.
func membershipCreateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var body membershipCreateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		if body.UserID == "" || body.GroupID == "" {
			writeError(w, http.StatusBadRequest, errUserAndGroupRequired)
			return
		}
		if !validIDs(body.UserID, body.GroupID) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}

		var m membership
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				insert into public.memberships (user_id, group_id)
				values ($1::uuid, $2::uuid)
				returning id::text, user_id::text, group_id::text, created_at
			`, body.UserID, body.GroupID).Scan(&m.ID, &m.UserID, &m.GroupID, &m.CreatedAt)
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errMemberAddForbidden)
			return
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, errAlreadyGroupMember)
			return
		case err != nil:
			logger.Error("membership create failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusCreated, m)
	}
}

// membershipDeleteHandler removes a membership — admin/supervisor, or a user1
// managing a group they belong to (memberships_delete).
func membershipDeleteHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		id := r.PathValue("id")

		var deleted bool
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			tag, err := tx.Exec(r.Context(), `delete from public.memberships where id = $1::uuid`, id)
			if err != nil {
				return err
			}
			deleted = tag.RowsAffected() > 0
			return nil
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errMemberRemoveForbidden)
			return
		case err != nil:
			logger.Error("membership delete failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		case !deleted:
			writeError(w, http.StatusNotFound, errMembershipNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
