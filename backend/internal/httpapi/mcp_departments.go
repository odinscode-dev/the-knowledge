// Department management for MCP agents, wrapped as
// mcp.DepartmentManager. Departments are the project/topic categories a
// document is filed under, and — via the groups attached to them — the axis
// that decides who may see it. Every query runs under the caller's
// RLS (migration 0019 policies), so this adapter only adds id/name resolution
// on top; the database decides what is permitted. Mirrors mcp_groups.go.
package httpapi

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

type mcpDepartmentAdapter struct {
	db *db.DB
}

func (a mcpDepartmentAdapter) ListDepartments(ctx context.Context, claimsJSON string) ([]mcp.Department, error) {
	depts := []mcp.Department{}
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select d.id::text, d.name, coalesce(d.description, ''), coalesce(d.system_slug, ''), d.status,
			       (select count(*) from public.document_departments dd where dd.department_id = d.id),
			       (select count(*) from public.department_groups dg where dg.department_id = d.id),
			       coalesce((select array_agg(g.name order by g.name) from public.department_groups dg join public.groups g on g.id = dg.group_id where dg.department_id = d.id), '{}'::text[])
			from public.departments d
			order by d.name
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d mcp.Department
			if err := rows.Scan(&d.ID, &d.Name, &d.Description, &d.SystemSlug, &d.Status, &d.DocumentCount, &d.GroupCount, &d.Groups); err != nil {
				return err
			}
			depts = append(depts, d)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return depts, nil
}

func (a mcpDepartmentAdapter) CreateDepartment(ctx context.Context, claimsJSON, name, description string) (mcp.Department, error) {
	validName, nameErr := validateEntityName(name)
	if nameErr != nil {
		return mcp.Department{}, nameErr
	}
	if isReservedDepartmentName(validName) {
		return mcp.Department{}, newError(errNameReserved)
	}
	name = validName

	var d mcp.Department
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select r.id::text, r.name, coalesce(r.description, ''), coalesce(r.system_slug, ''), r.status, 0, 0
			from knowledge.create_department($1, nullif($2, '')) r
		`, name, description).Scan(&d.ID, &d.Name, &d.Description, &d.SystemSlug, &d.Status, &d.DocumentCount, &d.GroupCount)
	})
	switch {
	case isRLSDenied(err):
		return mcp.Department{}, errors.New("not allowed to create departments")
	case isUniqueViolation(err):
		return mcp.Department{}, errors.New("a department with this name already exists")
	case err != nil:
		return mcp.Department{}, errors.New("internal error while creating the department")
	}
	return d, nil
}

func (a mcpDepartmentAdapter) UpdateDepartment(ctx context.Context, claimsJSON, deptRef string, name, description *string, approve bool) (mcp.Department, error) {
	deptID, err := resolveDepartment(ctx, a.db, claimsJSON, deptRef)
	if err != nil {
		return mcp.Department{}, err
	}
	if name != nil {
		validName, nameErr := validateEntityName(*name)
		if nameErr != nil {
			return mcp.Department{}, nameErr
		}
		if isReservedDepartmentName(validName) {
			return mcp.Department{}, newError(errNameReserved)
		}
		name = &validName
	}

	var d mcp.Department
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		if name != nil {
			var systemSlug string
			if err := tx.QueryRow(ctx,
				`select coalesce(system_slug, '') from public.departments where id = $1::uuid`, deptID,
			).Scan(&systemSlug); err != nil {
				return err
			}
			if systemSlug != "" {
				return errReservedDepartment
			}
		}
		return tx.QueryRow(ctx, `
			update public.departments d set
			  name        = coalesce($2, name),
			  description = case when $3::bool then nullif($4, '') else description end,
			  status      = case when $5::bool then 'approved' else status end,
			  updated_at  = now()
			where id = $1::uuid
			returning d.id::text, d.name, coalesce(d.description, ''), coalesce(d.system_slug, ''), d.status,
			          (select count(*) from public.document_departments dd where dd.department_id = d.id),
			          (select count(*) from public.department_groups dg where dg.department_id = d.id)
		`, deptID, name, description != nil, ptrOrEmpty(description), approve).
			Scan(&d.ID, &d.Name, &d.Description, &d.SystemSlug, &d.Status, &d.DocumentCount, &d.GroupCount)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return mcp.Department{}, errors.New("no such department, or you may not change it")
	case errors.Is(err, errReservedDepartment):
		return mcp.Department{}, errors.New("this department is reserved by the system and cannot be renamed")
	case isRLSDenied(err):
		return mcp.Department{}, errors.New("not allowed to change this department")
	case isUniqueViolation(err):
		return mcp.Department{}, errors.New("a department with this name already exists")
	case err != nil:
		return mcp.Department{}, errors.New("internal error while updating the department")
	}
	return d, nil
}

func (a mcpDepartmentAdapter) DeleteDepartment(ctx context.Context, claimsJSON, deptRef string) error {
	deptID, err := resolveDepartment(ctx, a.db, claimsJSON, deptRef)
	if err != nil {
		return err
	}
	var deleted bool
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var systemSlug string
		if err := tx.QueryRow(ctx,
			`select coalesce(system_slug, '') from public.departments where id = $1::uuid`, deptID,
		).Scan(&systemSlug); err != nil {
			return err
		}
		if systemSlug != "" {
			return errReservedDepartment
		}
		tag, err := tx.Exec(ctx, `delete from public.departments where id = $1::uuid`, deptID)
		if err != nil {
			return err
		}
		deleted = tag.RowsAffected() > 0
		return nil
	})
	switch {
	case errors.Is(err, errReservedDepartment):
		return errors.New("this department is reserved by the system and cannot be deleted")
	case isRLSDenied(err):
		return errors.New("not allowed to delete this department")
	case err != nil:
		return errors.New("internal error while deleting the department")
	case !deleted:
		return errors.New("no such department, or you may not delete it")
	}
	return nil
}

func (a mcpDepartmentAdapter) AttachGroupToDepartment(ctx context.Context, claimsJSON, deptRef, groupRef string) error {
	deptID, err := resolveDepartment(ctx, a.db, claimsJSON, deptRef)
	if err != nil {
		return err
	}
	groupID, err := resolveGroup(ctx, a.db, claimsJSON, groupRef)
	if err != nil {
		return err
	}
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			insert into public.department_groups (department_id, group_id) values ($1::uuid, $2::uuid)
		`, deptID, groupID)
		return err
	})
	switch {
	case isRLSDenied(err):
		return errors.New("not allowed to attach groups to departments")
	case isUniqueViolation(err):
		return errors.New("this group already has access to this department")
	case err != nil:
		return errors.New("internal error while attaching the group")
	}
	return nil
}

func (a mcpDepartmentAdapter) DetachGroupFromDepartment(ctx context.Context, claimsJSON, deptRef, groupRef string) error {
	deptID, err := resolveDepartment(ctx, a.db, claimsJSON, deptRef)
	if err != nil {
		return err
	}
	groupID, err := resolveGroup(ctx, a.db, claimsJSON, groupRef)
	if err != nil {
		return err
	}
	var deleted bool
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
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
		return errors.New("not allowed to detach groups from departments")
	case err != nil:
		return errors.New("internal error while detaching the group")
	case !deleted:
		return errors.New("this group does not have access to this department")
	}
	return nil
}

func (a mcpDepartmentAdapter) AssignDocumentToDepartment(ctx context.Context, claimsJSON, docID, deptRef string) error {
	deptID, err := resolveDepartment(ctx, a.db, claimsJSON, deptRef)
	if err != nil {
		return err
	}
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			insert into public.document_departments (document_id, department_id) values ($1::uuid, $2::uuid)
		`, docID, deptID)
		return err
	})
	switch {
	case isRLSDenied(err):
		return errors.New("not allowed to file this document under that department")
	case isUniqueViolation(err):
		return errors.New("the document is already in this department")
	case err != nil:
		return errors.New("internal error while assigning the document")
	}
	return nil
}

func (a mcpDepartmentAdapter) UnassignDocumentFromDepartment(ctx context.Context, claimsJSON, docID, deptRef string) error {
	deptID, err := resolveDepartment(ctx, a.db, claimsJSON, deptRef)
	if err != nil {
		return err
	}
	var deleted bool
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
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
		return errors.New("not allowed to change this document's departments")
	case err != nil:
		return errors.New("internal error while removing the document from the department")
	case !deleted:
		return errors.New("the document is not in this department")
	}
	return nil
}

func (a mcpDepartmentAdapter) ListOrphanedKnowledge(ctx context.Context, claimsJSON string) ([]mcp.OrphanedDocument, error) {
	docs := []mcp.OrphanedDocument{}
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// RLS: the orphan department's documents are visible only to
		// admin/supervisor, so a non-privileged caller gets zero rows here.
		rows, err := tx.Query(ctx, `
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
			var o mcp.OrphanedDocument
			if err := rows.Scan(&o.DocumentID, &o.Title, &o.CreatedByName); err != nil {
				return err
			}
			docs = append(docs, o)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return docs, nil
}

// ptrOrEmpty returns the pointed-to string, or "" when the pointer is nil —
// the value is only consulted when its "provided" flag is true, so the empty
// fallback is never actually used for a nil pointer.
func ptrOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
