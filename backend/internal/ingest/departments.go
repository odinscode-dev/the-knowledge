package ingest

// Departments: filing a new document under the departments it names.

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// assignDepartments files a freshly inserted document under its departments,
// inside the caller's ingest transaction. Without references it fails with
// ErrDepartmentRequired, and while no department besides the reserved ones
// exists with ErrNoDepartments. Otherwise each
// reference (id or name) is resolved under the caller's RLS — an unresolvable or
// invisible one aborts the write with UnknownDepartmentError — and the resolved
// departments are inserted; the exclusivity trigger reconciles public/orphan and
// the deferred documents_require_department constraint guarantees at least one at
// commit. Duplicate references are de-duplicated so a repeated name/id is not a
// unique-constraint error.
func assignDepartments(ctx context.Context, tx pgx.Tx, docID string, refs []string, seed bool) error {
	if seed {
		if _, err := tx.Exec(ctx, `
			insert into public.document_departments (document_id, department_id)
			values ($1::uuid, (select id from public.departments where system_slug = 'public'))
		`, docID); err != nil {
			return fmt.Errorf("assign public department: %w", err)
		}
		return nil
	}
	cleaned := make([]string, 0, len(refs))
	seen := make(map[string]bool)
	for _, ref := range refs {
		if t := strings.TrimSpace(ref); t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			cleaned = append(cleaned, t)
		}
	}

	var custom bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from public.departments where system_slug is null)`).Scan(&custom); err != nil {
		return fmt.Errorf("count departments: %w", err)
	}
	if !custom {
		return ErrNoDepartments
	}
	if len(cleaned) == 0 {
		return ErrDepartmentRequired
	}

	// Resolve every reference in one pass; a LEFT JOIN yields a null id for any
	// reference that matched no department the caller may see, which is reported
	// as UnknownDepartmentError rather than silently dropped.
	rows, err := tx.Query(ctx, `
		select r.ref, d.id::text
		from unnest($1::text[]) as r(ref)
		left join public.departments d
		  on d.id::text = r.ref or lower(d.name) = lower(r.ref)
	`, cleaned)
	if err != nil {
		return fmt.Errorf("resolve departments: %w", err)
	}
	ids := make([]string, 0, len(cleaned))
	for rows.Next() {
		var ref string
		var id *string
		if err := rows.Scan(&ref, &id); err != nil {
			rows.Close()
			return fmt.Errorf("resolve departments: %w", err)
		}
		if id == nil {
			rows.Close()
			return UnknownDepartmentError{Ref: ref}
		}
		ids = append(ids, *id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("resolve departments: %w", err)
	}

	for _, id := range ids {
		if _, err := tx.Exec(ctx, `
			insert into public.document_departments (document_id, department_id)
			values ($1::uuid, $2::uuid)
		`, docID, id); err != nil {
			return fmt.Errorf("assign department %s: %w", id, err)
		}
	}
	return nil
}
