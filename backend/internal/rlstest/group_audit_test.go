package rlstest

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func countAudit(rows []string, action string) int {
	n := 0
	for _, r := range rows {
		if strings.HasPrefix(r, action+" ") {
			n++
		}
	}
	return n
}

// 0043: creating, renaming and deleting a group and adding and removing members
// leave audit events; a membership that only vanishes with its group does not.
func TestAudit_GroupsAndMemberships(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	member := newUser(t, "user2")

	var groupID string
	err := testDB.WithUser(ctx(), claims(admin), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx(), `select g.id::text from knowledge.create_group($1, null) g`, "audit-grp-"+randSuffix()).Scan(&groupID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx(), `insert into public.memberships (user_id, group_id) values ($1::uuid, $2::uuid)`, member, groupID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx(), `update public.groups set name = name || '-renamed' where id = $1::uuid`, groupID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx(), `update public.groups set updated_at = now() where id = $1::uuid`, groupID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx(), `delete from public.memberships where user_id = $1::uuid and group_id = $2::uuid`, member, groupID)
		return err
	})
	if err != nil {
		t.Fatalf("group changes: %v", err)
	}

	rows := auditRows(t, "group", groupID)
	if countAudit(rows, "create") != 1 {
		t.Errorf("create events = %d, want 1: %v", countAudit(rows, "create"), rows)
	}
	if countAudit(rows, "update") != 1 {
		t.Errorf("update events = %d, want 1 (the rename; touching updated_at alone is not a change): %v", countAudit(rows, "update"), rows)
	}
	if countAudit(rows, "member_add") < 1 || countAudit(rows, "member_remove") != 1 {
		t.Errorf("membership events = %v", rows)
	}
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, `"previous_name"`) || !strings.Contains(joined, `"member"`) {
		t.Errorf("the rename should carry the previous name and a member event the member: %v", rows)
	}

	// Deleting a group takes its memberships with it: one delete event, no
	// member_remove for each of them.
	other := newGroup(t, "audit-cascade")
	addMember(t, member, other)
	err = testDB.WithUser(ctx(), claims(admin), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx(), `delete from public.groups where id = $1::uuid`, other)
		return err
	})
	if err != nil {
		t.Fatalf("delete group: %v", err)
	}
	rows = auditRows(t, "group", other)
	if countAudit(rows, "delete") != 1 || countAudit(rows, "member_remove") != 0 {
		t.Errorf("deleting a group: %v, want one delete and no member_remove", rows)
	}
}
