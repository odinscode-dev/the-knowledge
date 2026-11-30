package rlstest

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestGroupInsert_ByRole: groups_insert allows only admin/supervisor to create
// groups (0023) — user1 keeps department creation (0019) but lost groups.
func TestGroupInsert_ByRole(t *testing.T) {
	requireDB(t)
	for _, role := range []string{"admin", "supervisor"} {
		u := newUser(t, role)
		if ok, err := tryInsertGroup(u); !ok {
			t.Errorf("%s must be allowed to create a group: %v", role, err)
		}
	}
	for _, role := range []string{"user1", "user2"} {
		u := newUser(t, role)
		if ok, _ := tryInsertGroup(u); ok {
			t.Errorf("%s must NOT be allowed to create a group", role)
		}
	}
}

// TestGroupRead_OpenToAll: groups_read is USING (true) — every authenticated user
// sees every group, regardless of membership (the picker needs the full list).
func TestGroupRead_OpenToAll(t *testing.T) {
	requireDB(t)
	stranger := newUser(t, "user2")
	g := newGroup(t, "visible-to-all")

	var visible bool
	if err := testDB.WithUser(ctx(), claims(stranger), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx(),
			`select exists (select 1 from public.groups where id = $1::uuid)`, g).Scan(&visible)
	}); err != nil {
		t.Fatalf("read groups: %v", err)
	}
	if !visible {
		t.Error("every authenticated user must see every group")
	}
}

// TestMembership_AdminSupervisorOnly: since 0023 membership management is
// admin/supervisor-only — a user1, even one already a member of a group (put
// there directly, since they can no longer create or join one themselves via
// the app), may not add anyone; nor may a plain user2.
func TestMembership_AdminSupervisorOnly(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	g := newGroup(t, "owned")
	addMember(t, owner, g)

	newMember := newUser(t, "user2")
	if ok, _ := tryAddMember(owner, newMember, g); ok {
		t.Error("a user1 must NOT manage membership, even of a group they belong to")
	}

	plainUser := newUser(t, "user2")
	if ok, _ := tryAddMember(plainUser, newMember, g); ok {
		t.Error("a user2 must NOT manage membership")
	}

	admin := newUser(t, "admin")
	if ok, err := tryAddMember(admin, newMember, g); !ok {
		t.Errorf("an admin must manage membership of any group: %v", err)
	}
}

// TestMembership_CannotAddPrivilegedRole: memberships_insert forbids adding a
// user with a role above user2 (role_of(user) in ('user1','user2')) even for
// an admin/supervisor caller — can_see_all() already covers every group for
// them, so an explicit membership row for a privileged role stays pointless.
func TestMembership_CannotAddPrivilegedRole(t *testing.T) {
	requireDB(t)
	g := newGroup(t, "owned2")
	admin := newUser(t, "admin")

	supervisor := newUser(t, "supervisor")
	if ok, _ := tryAddMember(admin, supervisor, g); ok {
		t.Error("nobody must add a supervisor as a member")
	}
	u1 := newUser(t, "user1")
	if ok, err := tryAddMember(admin, u1, g); !ok {
		t.Errorf("an admin may add a user1 as a member: %v", err)
	}
}

// TestMembershipRead_MembersSeeCoMembers: memberships_read (migration 0008) lets
// a user see a membership row when it is their own, OR they can_see_all, OR they
// belong to that group. So a member of a group sees all co-members of that group,
// a user outside the group sees none of its rows, and an admin sees everything.
func TestMembershipRead_MembersSeeCoMembers(t *testing.T) {
	requireDB(t)
	a := newUser(t, "user2")
	b := newUser(t, "user2")
	outsider := newUser(t, "user2")
	g := newGroup(t, "member-vis")
	addMember(t, a, g)
	addMember(t, b, g)

	count := func(viewer string) int {
		t.Helper()
		var n int
		if err := testDB.WithUser(ctx(), claims(viewer), func(tx pgx.Tx) error {
			return tx.QueryRow(ctx(),
				`select count(*) from public.memberships where group_id = $1::uuid`, g).Scan(&n)
		}); err != nil {
			t.Fatalf("count memberships: %v", err)
		}
		return n
	}
	if got := count(a); got != 2 {
		t.Errorf("a member must see all co-members of their group (2), saw %d", got)
	}
	if got := count(outsider); got != 0 {
		t.Errorf("a non-member must see none of a group's membership rows, saw %d", got)
	}
	admin := newUser(t, "admin")
	if got := count(admin); got != 2 {
		t.Errorf("admin must see all memberships (2), saw %d", got)
	}
}
