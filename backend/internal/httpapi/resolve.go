package httpapi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// unknownGroupError names a group reference (id or name) that matched no group,
// so the caller — or the agent that sent a name it made up — gets told exactly
// which one to fix.
type unknownGroupError struct{ ref string }

func (e unknownGroupError) Error() string { return fmt.Sprintf("unknown group: %q", e.ref) }

// resolveGroups turns a caller's list of group references — each either a group
// id or a group name — into the corresponding group ids. Group names are unique
// (public.groups.name), so resolution is unambiguous. It runs under the caller's
// RLS, but groups are readable by everyone, so it resolves against every group;
// whether the caller may actually restrict a document to a resolved group is a
// separate check the documents RLS makes on write. An empty/omitted list stays
// empty (a public document). The first unmatched reference yields an
// unknownGroupError.
func resolveGroups(ctx context.Context, database *db.DB, claimsJSON string, refs []string) ([]string, error) {
	// Trim and drop blanks first; an empty result means "public", not an error.
	cleaned := make([]string, 0, len(refs))
	for _, ref := range refs {
		if t := strings.TrimSpace(ref); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	if len(cleaned) == 0 {
		return nil, nil
	}

	seen := make(map[string]bool)
	ids := make([]string, 0, len(cleaned))
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select r.ref, g.id::text
			from unnest($1::text[]) as r(ref)
			left join public.groups g
			  on g.id::text = r.ref or lower(g.name) = lower(r.ref)
		`, cleaned)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var ref string
			var id *string
			if err := rows.Scan(&ref, &id); err != nil {
				return err
			}
			if id == nil {
				return unknownGroupError{ref: ref}
			}
			if !seen[*id] {
				seen[*id] = true
				ids = append(ids, *id)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// unknownUserError names a user reference (id or login) that matched no
// profile.
type unknownUserError struct{ ref string }

func (e unknownUserError) Error() string { return fmt.Sprintf("unknown user: %q", e.ref) }

// resolveUser turns a single caller-given user reference — a user id OR a
// login name (NOT a display name: unlike group names, display names are not
// guaranteed unique, so matching on one could silently pick the wrong
// person) — into the user's id. loginDomain/loginToEmail (login.go) build the
// synthetic email a login maps to; profiles.email carries that value already
// (see admin_users.go), so no join into auth.users is needed.
func resolveUser(ctx context.Context, database *db.DB, claimsJSON, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", unknownUserError{ref: ref}
	}
	email := loginToEmail(strings.ToLower(ref))

	var id string
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select user_id::text from knowledge.user_directory()
			where user_id::text = $1 or lower(email) = lower($2)
			limit 1
		`, ref, email).Scan(&id)
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", unknownUserError{ref: ref}
		}
		return "", err
	}
	return id, nil
}

// unknownDepartmentError names a department reference (id or name) that matched
// no visible department.
type unknownDepartmentError struct{ ref string }

func (e unknownDepartmentError) Error() string { return fmt.Sprintf("unknown department: %q", e.ref) }

// resolveDepartment turns a single department reference (id or name) into its
// id, under the caller's RLS — a department they may not see resolves to
// nothing (unknownDepartmentError), same shape as resolveGroup.
// Department names are unique.
func resolveDepartment(ctx context.Context, database *db.DB, claimsJSON, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", unknownDepartmentError{ref: ref}
	}
	var id string
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select id::text from public.departments
			where id::text = $1 or lower(name) = lower($1)
			limit 1
		`, ref).Scan(&id)
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", unknownDepartmentError{ref: ref}
		}
		return "", err
	}
	return id, nil
}

// resolveGroup is resolveGroups for exactly one, required reference — used by
// the group-management and department-group MCP tools (rename/delete/add
// member/attach to department), where an empty reference is not a valid case,
// it is a missing argument.
func resolveGroup(ctx context.Context, database *db.DB, claimsJSON, ref string) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", unknownGroupError{ref: ref}
	}
	ids, err := resolveGroups(ctx, database, claimsJSON, []string{ref})
	if err != nil {
		return "", err
	}
	return ids[0], nil
}
