package rlstest

import "testing"

// TestDocumentRead_PublicVisibleToEveryone: a document in the reserved `public`
// department is readable by any signed-in user, member or not.
func TestDocumentRead_PublicVisibleToEveryone(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	stranger := newUser(t, "user2")
	doc := newDocument(t, "public doc", owner, true, reservedDeptID(t, "public"))

	if !canReadDocument(t, owner, doc) {
		t.Error("owner cannot read own public document")
	}
	if !canReadDocument(t, stranger, doc) {
		t.Error("a public document must be readable by everyone")
	}
}

// TestDocumentRead_RestrictedByDepartmentGroup: a document in a real department
// is visible only to members of a group attached to that department; a
// non-member user2 sees nothing, while admin and supervisor see everything.
func TestDocumentRead_RestrictedByDepartmentGroup(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	member := newUser(t, "user2")
	nonMember := newUser(t, "user2")
	admin := newUser(t, "admin")
	supervisor := newUser(t, "supervisor")

	group := newGroup(t, "eng")
	addMember(t, member, group)
	dept := newDepartment(t, "engineering", "approved", "")
	attachGroup(t, dept, group)
	doc := newDocument(t, "restricted doc", owner, true, dept)

	if !canReadDocument(t, member, doc) {
		t.Error("a member of the attached group must see the document")
	}
	if canReadDocument(t, nonMember, doc) {
		t.Error("a non-member must NOT see a department-restricted document")
	}
	if !canReadDocument(t, admin, doc) {
		t.Error("admin (can_see_all) must see every document")
	}
	if !canReadDocument(t, supervisor, doc) {
		t.Error("supervisor (can_see_all) must see every document")
	}
}

// TestDocumentRead_DraftGate: an unapproved document is a draft — visible only to
// its owner and to admins/supervisors, never to other users, even in the public
// department.
func TestDocumentRead_DraftGate(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	stranger := newUser(t, "user2")
	supervisor := newUser(t, "supervisor")
	draft := newDocument(t, "draft doc", owner, false, reservedDeptID(t, "public"))

	if !canReadDocument(t, owner, draft) {
		t.Error("owner must see own draft")
	}
	if !canReadDocument(t, supervisor, draft) {
		t.Error("supervisor must see any draft")
	}
	if canReadDocument(t, stranger, draft) {
		t.Error("a stranger must NOT see someone else's unapproved draft, even in public")
	}
}

// TestDocumentInsert_OwnOnly: documents_insert's WITH CHECK is owner = auth.uid()
// — a user may create a document owned by themselves, but not one owned by
// someone else.
func TestDocumentInsert_OwnOnly(t *testing.T) {
	requireDB(t)
	user := newUser(t, "user1")
	other := newUser(t, "user1")
	pub := reservedDeptID(t, "public")

	if ok, err := tryInsertDocument(user, user, pub); !ok {
		t.Errorf("a user must be able to create a document they own: %v", err)
	}
	if ok, _ := tryInsertDocument(user, other, pub); ok {
		t.Error("a user must NOT be able to create a document owned by someone else")
	}
}

// TestDocumentInsert_RestrictedDepartmentRequiresMembership: filing a document
// into a real department requires the caller to belong to a group attached to it
// (document_departments_insert). A member succeeds; a non-member is denied.
func TestDocumentInsert_RestrictedDepartmentRequiresMembership(t *testing.T) {
	requireDB(t)
	member := newUser(t, "user1")
	nonMember := newUser(t, "user1")
	group := newGroup(t, "sales")
	addMember(t, member, group)
	dept := newDepartment(t, "sales-dept", "approved", "")
	attachGroup(t, dept, group)

	if ok, err := tryInsertDocument(member, member, dept); !ok {
		t.Errorf("a member must be able to file a document under their department: %v", err)
	}
	if ok, _ := tryInsertDocument(nonMember, nonMember, dept); ok {
		t.Error("a non-member must NOT be able to file a document under a department they cannot access")
	}
}
