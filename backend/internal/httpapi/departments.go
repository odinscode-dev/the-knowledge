// REST department management — the frontend
// counterpart to the MCP department tools (mcp_departments.go). Departments are
// the project/topic categories a document is filed under, and via the groups
// attached to them the axis that decides who may see it. Same house
// style as reference.go's group handlers: each handler runs its own SQL under
// the caller's RLS (migration 0019 policies) and maps the outcome to an HTTP
// status. References in paths/bodies are ids (the frontend holds ids).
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

// departmentRecord is one department as the admin/facet screens show it.
type departmentRecord struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	SystemSlug    string    `json:"system_slug"`
	Status        string    `json:"status"`
	DocumentCount int       `json:"document_count"`
	GroupCount    int       `json:"group_count"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// departmentSelect is the column list shared by list/create/update, so the row
// shape cannot drift between them.
const departmentSelect = `
	d.id::text, d.name, coalesce(d.description, ''), coalesce(d.system_slug, ''), d.status,
	(select count(*) from public.document_departments dd where dd.department_id = d.id),
	(select count(*) from public.department_groups dg where dg.department_id = d.id),
	d.created_at, d.updated_at
`

func scanDepartment(row pgx.Row, d *departmentRecord) error {
	return row.Scan(&d.ID, &d.Name, &d.Description, &d.SystemSlug, &d.Status,
		&d.DocumentCount, &d.GroupCount, &d.CreatedAt, &d.UpdatedAt)
}

// departmentsListHandler lists the departments the caller may see (RLS:
// departments_read — the reserved public one, any approved department a group
// of theirs is attached to, their own pending ones; admin/supervisor see all).
func departmentsListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		departments := []departmentRecord{}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			rows, err := tx.Query(r.Context(), `select`+departmentSelect+`from public.departments d order by d.name`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var d departmentRecord
				if err := scanDepartment(rows, &d); err != nil {
					return err
				}
				departments = append(departments, d)
			}
			return rows.Err()
		})
		if err != nil {
			logger.Error("departments query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"departments": departments})
	}
}

type departmentCreateBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// departmentCreateHandler creates a department via knowledge.create_department:
// admin/supervisor get an approved one, a user1 a pending one they own.
func departmentCreateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		var body departmentCreateBody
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
		if isReservedDepartmentName(name) {
			writeError(w, http.StatusBadRequest, errNameReserved)
			return
		}
		description := strings.TrimSpace(body.Description)

		var d departmentRecord
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			return scanDepartment(tx.QueryRow(r.Context(),
				`select`+departmentSelect+`from knowledge.create_department($1, nullif($2, '')) d`,
				name, description), &d)
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errDepartmentCreateDenied)
			return
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, errDepartmentNameTaken)
			return
		case err != nil:
			logger.Error("department create failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusCreated, d)
	}
}

// departmentUpdateBody is a partial patch: a nil field is left unchanged, a
// present description of "" clears it. approve promotes a pending department
// (admin/supervisor — RLS rejects a non-admin trying to set 'approved').
type departmentUpdateBody struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Approve     bool    `json:"approve"`
}

func departmentUpdateHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		deptID := r.PathValue("id")

		var body departmentUpdateBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, errInvalidJSON)
			return
		}
		var namePtr *string
		if body.Name != nil {
			name, nameErr := validateEntityName(*body.Name)
			if nameErr != nil {
				writeFailure(w, http.StatusBadRequest, nameErr)
				return
			}
			if isReservedDepartmentName(name) {
				writeError(w, http.StatusBadRequest, errNameReserved)
				return
			}
			namePtr = &name
		}

		var d departmentRecord
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			if namePtr != nil {
				var systemSlug string
				if err := tx.QueryRow(r.Context(),
					`select coalesce(system_slug, '') from public.departments where id = $1::uuid`, deptID,
				).Scan(&systemSlug); err != nil {
					return err
				}
				if systemSlug != "" {
					return errReservedDepartment
				}
			}
			return scanDepartment(tx.QueryRow(r.Context(), `
				update public.departments d set
				  name        = coalesce($2, name),
				  description = case when $3::bool then nullif($4, '') else description end,
				  status      = case when $5::bool then 'approved' else status end,
				  updated_at  = now()
				where id = $1::uuid
				returning`+departmentSelect,
				deptID, namePtr, body.Description != nil, ptrOrEmpty(body.Description), body.Approve), &d)
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			writeError(w, http.StatusNotFound, errDepartmentNotChangeable)
			return
		case errors.Is(err, errReservedDepartment):
			writeError(w, http.StatusBadRequest, errDepartmentReservedName)
			return
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errDepartmentUpdateDenied)
			return
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, errDepartmentNameTaken)
			return
		case err != nil:
			logger.Error("department update failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, d)
	}
}

// departmentDeleteHandler deletes a department; any document left with no
// department is moved to `orphan` by the migration-0019 trigger. Reserved
// departments are refused by RLS (0 rows) — never deleted.
func departmentDeleteHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		deptID := r.PathValue("id")

		var deleted bool
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			var systemSlug string
			if err := tx.QueryRow(r.Context(),
				`select coalesce(system_slug, '') from public.departments where id = $1::uuid`, deptID,
			).Scan(&systemSlug); err != nil {
				return err
			}
			if systemSlug != "" {
				return errReservedDepartment
			}
			tag, err := tx.Exec(r.Context(), `delete from public.departments where id = $1::uuid`, deptID)
			if err != nil {
				return err
			}
			deleted = tag.RowsAffected() > 0
			return nil
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			writeError(w, http.StatusNotFound, errDepartmentNotDeletable)
			return
		case errors.Is(err, errReservedDepartment):
			writeError(w, http.StatusBadRequest, errDepartmentReservedDel)
			return
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errDepartmentDeleteDenied)
			return
		case err != nil:
			logger.Error("department delete failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		case !deleted:
			writeError(w, http.StatusNotFound, errDepartmentNotDeletable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// attachedGroup is one group that has access to a department.
type attachedGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// departmentGroupsListHandler lists the groups attached to a department (the
// access-management view). RLS on department_groups shows a caller their own
// groups' attachments; admin/supervisor see all.
func departmentGroupsListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		deptID := r.PathValue("id")
		groups := []attachedGroup{}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			rows, err := tx.Query(r.Context(), `
				select g.id::text, g.name
				from public.groups g
				join public.department_groups dg on dg.group_id = g.id
				where dg.department_id = $1::uuid
				order by g.name
			`, deptID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var g attachedGroup
				if err := rows.Scan(&g.ID, &g.Name); err != nil {
					return err
				}
				groups = append(groups, g)
			}
			return rows.Err()
		})
		if err != nil {
			logger.Error("department groups query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
	}
}

type attachGroupBody struct {
	GroupID string `json:"group_id"`
}

// departmentAttachGroupHandler grants a group access to a department
// (admin/supervisor — RLS on department_groups_insert).
func departmentAttachGroupHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		deptID := r.PathValue("id")
		var body attachGroupBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || strings.TrimSpace(body.GroupID) == "" {
			writeError(w, http.StatusBadRequest, errGroupIDRequired)
			return
		}
		if !validIDs(body.GroupID) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				insert into public.department_groups (department_id, group_id) values ($1::uuid, $2::uuid)
			`, deptID, body.GroupID)
			return err
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errGroupAttachForbidden)
			return
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, errGroupAlreadyAttached)
			return
		case isForeignKeyViolation(err):
			writeError(w, http.StatusNotFound, errDepartmentOrGroupNF)
			return
		case err != nil:
			logger.Error("attach group failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func departmentDetachGroupHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		deptID := r.PathValue("id")
		groupID := r.PathValue("groupId")

		var deleted bool
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			tag, err := tx.Exec(r.Context(), `
				delete from public.department_groups where department_id = $1::uuid and group_id = $2::uuid
			`, deptID, groupID)
			if err != nil {
				return err
			}
			deleted = tag.RowsAffected() > 0
			return nil
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errGroupDetachForbidden)
			return
		case err != nil:
			logger.Error("detach group failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		case !deleted:
			writeError(w, http.StatusNotFound, errGroupNotAttached)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type assignDepartmentBody struct {
	DepartmentID string `json:"department_id"`
}

// documentAssignDepartmentHandler files a document under a department. RLS
// (document_departments_insert) requires write access to the document AND that
// the target department is usable by the caller.
func documentAssignDepartmentHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		var body assignDepartmentBody
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || strings.TrimSpace(body.DepartmentID) == "" {
			writeError(w, http.StatusBadRequest, errDepartmentIDRequired)
			return
		}
		if !validIDs(body.DepartmentID) {
			writeError(w, http.StatusBadRequest, errInvalidID)
			return
		}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)
			`, docID, body.DepartmentID)
			return err
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errDocumentFileForbidden)
			return
		case isUniqueViolation(err):
			writeError(w, http.StatusConflict, errDocumentInDepartment)
			return
		case isForeignKeyViolation(err):
			writeError(w, http.StatusNotFound, errDocumentOrDepartmentNF)
			return
		case err != nil:
			logger.Error("assign department failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// documentUnassignDepartmentHandler removes a document from a department. The
// migration-0019 trigger moves it to `orphan` if that was its last one.
func documentUnassignDepartmentHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		deptID := r.PathValue("deptId")

		var deleted bool
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			tag, err := tx.Exec(r.Context(), `
				delete from public.document_departments where document_id = $1::uuid and department_id = $2::uuid
			`, docID, deptID)
			if err != nil {
				return err
			}
			deleted = tag.RowsAffected() > 0
			return nil
		})
		switch {
		case isRLSDenied(err):
			writeError(w, http.StatusForbidden, errDocumentDeptsForbidden)
			return
		case err != nil:
			logger.Error("unassign department failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		case !deleted:
			writeError(w, http.StatusNotFound, errDocumentNotInDepartment)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// documentDepartmentRef is one department a document belongs to, for the
// document viewer's "edit departments" control.
type documentDepartmentRef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	SystemSlug string `json:"system_slug"`
}

// documentDepartmentsListHandler lists the departments a document is filed
// under, restricted by RLS to the ones the caller may see (so a caller never
// learns a document also sits in a department they have no access to — the
// OR-visibility rule from the epic).
func documentDepartmentsListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docID := r.PathValue("id")
		departments := []documentDepartmentRef{}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			rows, err := tx.Query(r.Context(), `
				select d.id::text, d.name, coalesce(d.system_slug, '')
				from public.departments d
				join public.document_departments dd on dd.department_id = d.id
				where dd.document_id = $1::uuid
				order by d.name
			`, docID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var d documentDepartmentRef
				if err := rows.Scan(&d.ID, &d.Name, &d.SystemSlug); err != nil {
					return err
				}
				departments = append(departments, d)
			}
			return rows.Err()
		})
		if err != nil {
			logger.Error("document departments query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"departments": departments})
	}
}

// orphanedDocument is one document in the reserved `orphan` department.
type orphanedDocument struct {
	DocumentID    string `json:"document_id"`
	Title         string `json:"title"`
	CreatedByName string `json:"created_by_name"`
}

// orphanedDocumentsListHandler lists documents in `orphan`. RLS makes these
// visible only to admin/supervisor, so an ordinary caller gets an empty list.
func orphanedDocumentsListHandler(database *db.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := principalFrom(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		docs := []orphanedDocument{}
		err := database.WithUser(r.Context(), principal.ClaimsJSON, func(tx pgx.Tx) error {
			rows, err := tx.Query(r.Context(), `
				select dc.id::text, dc.title, coalesce(dc.created_by_name, '')
				from public.documents dc
				join public.document_departments dd on dd.document_id = dc.id
				join public.departments d on d.id = dd.department_id
				where d.system_slug = 'orphan'
				order by dc.created_at desc
			`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var o orphanedDocument
				if err := rows.Scan(&o.DocumentID, &o.Title, &o.CreatedByName); err != nil {
					return err
				}
				docs = append(docs, o)
			}
			return rows.Err()
		})
		if err != nil {
			logger.Error("orphaned documents query failed", "err", err)
			writeError(w, http.StatusInternalServerError, errInternal)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
	}
}
