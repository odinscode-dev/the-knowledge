// Group/membership management for MCP agents — the same capabilities the
// frontend's Groups/Members screens give a human, wrapped as mcp.GroupManager.
// Every query here mirrors the corresponding REST handler in
// reference.go/admin_memberships.go exactly (same SQL, same RLS), so behavior
// cannot drift between the two entry points — this file only adds name/login
// resolution on top, since an agent works with names, not ids.
package httpapi

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/mcp"
)

// mcpGroupAdapter implements mcp.GroupManager.
type mcpGroupAdapter struct {
	db *db.DB
}

func (a mcpGroupAdapter) ListGroups(ctx context.Context, claimsJSON string) ([]mcp.Group, error) {
	groups := []mcp.Group{}
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select g.id::text, g.name, coalesce(g.description, ''),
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
			var g mcp.Group
			if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.MemberCount); err != nil {
				return err
			}
			groups = append(groups, g)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return groups, nil
}

func (a mcpGroupAdapter) CreateGroup(ctx context.Context, claimsJSON, name, description string) (mcp.Group, error) {
	validName, nameErr := validateEntityName(name)
	if nameErr != nil {
		return mcp.Group{}, nameErr
	}
	name = validName

	var g mcp.Group
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select g.id::text, g.name, coalesce(g.description, ''),
			       (select count(*) from public.memberships m where m.group_id = g.id)
			from knowledge.create_group($1, nullif($2, '')) g
		`, name, description).Scan(&g.ID, &g.Name, &g.Description, &g.MemberCount)
	})
	switch {
	case isRLSDenied(err):
		return mcp.Group{}, errors.New("not allowed to create groups")
	case isUniqueViolation(err):
		return mcp.Group{}, errors.New("a group with this name already exists")
	case err != nil:
		return mcp.Group{}, errors.New("internal error while creating the group")
	}
	return g, nil
}

func (a mcpGroupAdapter) RenameGroup(ctx context.Context, claimsJSON, groupRef, name, description string) (mcp.Group, error) {
	groupID, err := resolveGroup(ctx, a.db, claimsJSON, groupRef)
	if err != nil {
		return mcp.Group{}, err
	}
	validName, nameErr := validateEntityName(name)
	if nameErr != nil {
		return mcp.Group{}, nameErr
	}
	name = validName

	var g mcp.Group
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			update public.groups g
			set name = $1, description = nullif($2, ''), updated_at = now()
			where id = $3::uuid
			returning g.id::text, g.name, coalesce(g.description, ''),
			          (select count(*) from public.memberships m where m.group_id = g.id)
		`, name, description, groupID).Scan(&g.ID, &g.Name, &g.Description, &g.MemberCount)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return mcp.Group{}, errors.New("no such group")
	case isRLSDenied(err):
		return mcp.Group{}, errors.New("not allowed to rename this group")
	case isUniqueViolation(err):
		return mcp.Group{}, errors.New("a group with this name already exists")
	case err != nil:
		return mcp.Group{}, errors.New("internal error while renaming the group")
	}
	return g, nil
}

func (a mcpGroupAdapter) DeleteGroup(ctx context.Context, claimsJSON, groupRef string) error {
	groupID, err := resolveGroup(ctx, a.db, claimsJSON, groupRef)
	if err != nil {
		return err
	}

	var deleted bool
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `delete from public.groups where id = $1::uuid`, groupID)
		if err != nil {
			return err
		}
		deleted = tag.RowsAffected() > 0
		return nil
	})
	switch {
	case isRLSDenied(err):
		return errors.New("not allowed to delete this group")
	case err != nil:
		return errors.New("internal error while deleting the group")
	case !deleted:
		return errors.New("no such group")
	}
	return nil
}

func (a mcpGroupAdapter) AddGroupMember(ctx context.Context, claimsJSON, groupRef, userRef string) error {
	groupID, err := resolveGroup(ctx, a.db, claimsJSON, groupRef)
	if err != nil {
		return err
	}
	userID, err := resolveUser(ctx, a.db, claimsJSON, userRef)
	if err != nil {
		return err
	}

	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			insert into public.memberships (user_id, group_id) values ($1::uuid, $2::uuid)
		`, userID, groupID)
		return err
	})
	switch {
	case isRLSDenied(err):
		return errors.New("not allowed to add this member")
	case isUniqueViolation(err):
		return errors.New("already a member of this group")
	case err != nil:
		return errors.New("internal error while adding the member")
	}
	return nil
}

func (a mcpGroupAdapter) RemoveGroupMember(ctx context.Context, claimsJSON, groupRef, userRef string) error {
	groupID, err := resolveGroup(ctx, a.db, claimsJSON, groupRef)
	if err != nil {
		return err
	}
	userID, err := resolveUser(ctx, a.db, claimsJSON, userRef)
	if err != nil {
		return err
	}

	var deleted bool
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			delete from public.memberships where group_id = $1::uuid and user_id = $2::uuid
		`, groupID, userID)
		if err != nil {
			return err
		}
		deleted = tag.RowsAffected() > 0
		return nil
	})
	switch {
	case isRLSDenied(err):
		return errors.New("not allowed to remove this member")
	case err != nil:
		return errors.New("internal error while removing the member")
	case !deleted:
		return errors.New("no such membership")
	}
	return nil
}

// ListUsers is the account directory for admin, supervisor and user1
// (knowledge.user_directory, migration 0037); a user2 account gets an empty list.
func (a mcpGroupAdapter) ListUsers(ctx context.Context, claimsJSON string) ([]mcp.UserInfo, error) {
	users := []mcp.UserInfo{}
	err := a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select u.email, u.display_name, u.role,
			       coalesce((select array_agg(g.name order by g.name)
			                 from public.memberships m join public.groups g on g.id = m.group_id
			                 where m.user_id = u.user_id), '{}'::text[])
			from knowledge.user_directory() u
			order by u.email
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var u mcp.UserInfo
			var email string
			if err := rows.Scan(&email, &u.DisplayName, &u.Role, &u.Groups); err != nil {
				return err
			}
			u.Login = emailToLogin(email)
			users = append(users, u)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, errors.New("internal error while listing the accounts")
	}
	return users, nil
}

// ListGroupMembers lists the members of one group the caller can see.
func (a mcpGroupAdapter) ListGroupMembers(ctx context.Context, claimsJSON, groupRef string) ([]mcp.GroupMember, error) {
	groupID, err := resolveGroup(ctx, a.db, claimsJSON, groupRef)
	if err != nil {
		return nil, err
	}
	members := []mcp.GroupMember{}
	err = a.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select u.email, u.display_name, u.role, m.created_at
			from public.memberships m
			join knowledge.user_directory() u on u.user_id = m.user_id
			where m.group_id = $1::uuid
			order by m.created_at
		`, groupID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m mcp.GroupMember
			var email string
			if err := rows.Scan(&email, &m.DisplayName, &m.Role, &m.Since); err != nil {
				return err
			}
			m.Login = emailToLogin(email)
			members = append(members, m)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, errors.New("internal error while listing the members")
	}
	return members, nil
}
