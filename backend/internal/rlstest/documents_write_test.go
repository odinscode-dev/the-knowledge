package rlstest

import "testing"

// TestDocumentUpdate_OwnerOrPrivileged: documents_update allows the owner and
// any admin/supervisor; a stranger's UPDATE matches no row.
func TestDocumentUpdate_OwnerOrPrivileged(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	stranger := newUser(t, "user2")
	supervisor := newUser(t, "supervisor")
	doc := newDocument(t, "to edit", owner, true, reservedDeptID(t, "public"))

	if ok, err := tryUpdateDocumentTitle(owner, doc); !ok {
		t.Errorf("owner must be able to update own document: %v", err)
	}
	if ok, _ := tryUpdateDocumentTitle(stranger, doc); ok {
		t.Error("a stranger must NOT be able to update someone else's document")
	}
	if ok, err := tryUpdateDocumentTitle(supervisor, doc); !ok {
		t.Errorf("supervisor must be able to update any document: %v", err)
	}
}

// TestDocumentDelete_OwnerOrPrivileged: documents_delete allows the owner and
// any admin/supervisor; a stranger's DELETE matches no row.
func TestDocumentDelete_OwnerOrPrivileged(t *testing.T) {
	requireDB(t)
	pub := reservedDeptID(t, "public")
	owner := newUser(t, "user1")
	stranger := newUser(t, "user2")
	admin := newUser(t, "admin")

	strangerBlocked := newDocument(t, "del1", owner, true, pub)
	if ok, _ := tryDeleteDocument(stranger, strangerBlocked); ok {
		t.Error("a stranger must NOT delete someone else's document")
	}
	if ok, err := tryDeleteDocument(owner, strangerBlocked); !ok {
		t.Errorf("owner must delete own document: %v", err)
	}

	adminTarget := newDocument(t, "del2", owner, true, pub)
	if ok, err := tryDeleteDocument(admin, adminTarget); !ok {
		t.Errorf("admin must delete any document: %v", err)
	}
}

// TestDocumentChunks_DeleteFollowsWriteAccess: the document_chunks_delete policy
// (migration 0013) is can_write_document — the owner may delete their own
// document's chunks (the reindex path needs this), a stranger may not.
func TestDocumentChunks_DeleteFollowsWriteAccess(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	stranger := newUser(t, "user2")
	doc := newDocument(t, "with chunks", owner, true, reservedDeptID(t, "public"))
	seedChunk(t, doc, 0)
	seedChunk(t, doc, 1)

	if ok, _ := tryDeleteChunks(stranger, doc); ok {
		t.Error("a stranger must NOT delete another document's chunks")
	}
	if n := countChunks(t, doc); n != 2 {
		t.Fatalf("stranger's denied delete must leave chunks intact, have %d", n)
	}
	if ok, err := tryDeleteChunks(owner, doc); !ok {
		t.Errorf("owner must be able to delete own document's chunks (0013 fix): %v", err)
	}
	if n := countChunks(t, doc); n != 0 {
		t.Errorf("owner's chunk delete must remove them, have %d", n)
	}
}

// TestDocumentDelete_CascadesChunks: deleting a document removes its chunks via
// the ON DELETE CASCADE foreign key (migration 0001), independent of the chunk
// RLS policy — the cascade runs at the row level.
func TestDocumentDelete_CascadesChunks(t *testing.T) {
	requireDB(t)
	owner := newUser(t, "user1")
	doc := newDocument(t, "cascade", owner, true, reservedDeptID(t, "public"))
	seedChunk(t, doc, 0)

	if ok, err := tryDeleteDocument(owner, doc); !ok {
		t.Fatalf("owner must delete own document: %v", err)
	}
	if n := countChunks(t, doc); n != 0 {
		t.Errorf("deleting a document must cascade to its chunks, have %d", n)
	}
}
