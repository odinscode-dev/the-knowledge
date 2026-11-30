package rlstest

import (
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/project"
)

// project_brief remembers per account which tools it last named; the row is the
// account's own.
func TestToolViews_PerAccountAndPrivate(t *testing.T) {
	requireDB(t)
	alice := newUser(t, "user2")
	bob := newUser(t, "admin")

	before, known, err := project.SeenTools(ctx(), testDB, claims(alice), []string{"a", "b"}, "v1")
	if err != nil || known || before != nil {
		t.Fatalf("first brief: before=%v known=%v err=%v", before, known, err)
	}
	before, known, err = project.SeenTools(ctx(), testDB, claims(alice), []string{"a", "b", "c"}, "v2")
	if err != nil || !known || !slices.Equal(before, []string{"a", "b"}) {
		t.Fatalf("second brief must return the first list: before=%v known=%v err=%v", before, known, err)
	}

	// Another account, even an admin, starts on its own and does not see alice's row.
	if _, known, err := project.SeenTools(ctx(), testDB, claims(bob), []string{"x"}, "v2"); err != nil || known {
		t.Fatalf("bob's first brief: known=%v err=%v", known, err)
	}
	if n := countAs(t, bob, `select count(*)::int from public.agent_tool_views`); n != 1 {
		t.Errorf("bob sees %d rows, want only his own", n)
	}
	if n := countAs(t, alice, `select count(*)::int from public.agent_tool_views where 'c' = any(tools)`); n != 1 {
		t.Errorf("alice's row must hold the latest list")
	}
}
