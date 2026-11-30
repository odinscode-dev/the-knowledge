package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// writableGroup is one group the caller may restrict a document to. The
// admin Groups/Departments screen also uses this same shape for its
// DataGrid (member count, created/updated) — the upload picker just ignores
// the extra fields.
type writableGroup struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	MemberCount int       `json:"member_count"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// groupsHandler lists the groups the caller may restrict a document to — the
// same set documents_insert's WITH CHECK enforces (admin/supervisor see every
// group; everyone else only the groups they belong to), so the upload form
// never offers a choice the write would then reject.
func groupsHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		// []writableGroup{}, not `var groups []writableGroup` — see
		// admin_memberships.go for why a nil slice here is a bug, not a detail.
		groups := []writableGroup{}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			rows, err := tx.Query(r.Context(), `
				select g.id::text, g.name, coalesce(g.description, ''), g.created_at, g.updated_at,
				       (select count(*) from public.memberships m where m.group_id = g.id)
				from public.groups g
				where knowledge.can_see_all() or g.id = any (knowledge.user_group_ids())
				order by g.name
			`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var g writableGroup
				if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.CreatedAt, &g.UpdatedAt,
					&g.MemberCount); err != nil {
					return err
				}
				groups = append(groups, g)
			}
			return rows.Err()
		})
		if err != nil {
			logger.Error("groups query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
	}
}

// groupCreateBody is the JSON body for POST /api/v1/groups.
type groupCreateBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// groupCreateHandler creates a people group — admin/supervisor or a user1
// (knowledge.create_group, migration 0008, which also makes a user1 the
// group's first member). A caller without that right is answered 403.
func groupCreateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}

		var body groupCreateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		name, nameErr := validateEntityName(body.Name)
		if nameErr != nil {
			writeFailure(w, http.StatusBadRequest, nameErr)
			return
		}
		description := strings.TrimSpace(body.Description)

		// knowledge.create_group adds the caller as the first member for a
		// user1 (never for admin/supervisor, migration 0008/0011) — so the
		// member count is queried fresh rather than assumed to be 0.
		var g writableGroup
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				select g.id::text, g.name, coalesce(g.description, ''), g.created_at, g.updated_at,
				       (select count(*) from public.memberships m where m.group_id = g.id)
				from knowledge.create_group($1, nullif($2, '')) g
			`, name, description).
				Scan(&g.ID, &g.Name, &g.Description, &g.CreatedAt, &g.UpdatedAt, &g.MemberCount)
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errGroupCreateForbidden)
			return
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, errGroupNameTaken)
			return
		case err != nil:
			logger.Error("group create failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusCreated, g)
	}
}

// groupUpdateHandler renames a group and/or changes its description —
// admin/supervisor or a user1 who belongs to it (groups_update, migration
// 0007). Whole-record semantics like userUpdateHandler, not a partial patch.
func groupUpdateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		groupID := r.PathValue("id")

		var body groupCreateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		name, nameErr := validateEntityName(body.Name)
		if nameErr != nil {
			writeFailure(w, http.StatusBadRequest, nameErr)
			return
		}
		description := strings.TrimSpace(body.Description)

		var g writableGroup
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				update public.groups g
				set name = $1, description = nullif($2, ''), updated_at = now()
				where id = $3::uuid
				returning g.id::text, g.name, coalesce(g.description, ''), g.created_at, g.updated_at,
				          (select count(*) from public.memberships m where m.group_id = g.id)
			`, name, description, groupID).
				Scan(&g.ID, &g.Name, &g.Description, &g.CreatedAt, &g.UpdatedAt, &g.MemberCount)
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			writeError(w, http.StatusNotFound, errGroupNotFound)
			return
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errGroupRenameForbidden)
			return
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, errGroupNameTaken)
			return
		case err != nil:
			logger.Error("group update failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, g)
	}
}

// groupDeleteHandler deletes a group — admin/supervisor, or a user1 who
// belongs to it (groups_delete, migration 0007). Memberships cascade away
// (migration 0001), and the group is detached from every department it could
// access via the department_groups FK cascade (migration 0019).
func groupDeleteHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		groupID := r.PathValue("id")

		var deleted bool
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			tag, err := tx.Exec(r.Context(), `delete from public.groups where id = $1::uuid`, groupID)
			if err != nil {
				return err
			}
			deleted = tag.RowsAffected() > 0
			return nil
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errGroupDeleteForbidden)
			return
		case err != nil:
			logger.Error("group delete failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		case !deleted:
			writeError(w, http.StatusNotFound, errGroupNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
