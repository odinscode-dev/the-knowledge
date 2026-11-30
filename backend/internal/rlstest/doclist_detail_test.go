package rlstest

import (
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/doclist"
)

// TestDocGetRecordFields: the whole-document read carries the record fields a
// reader is shown — author, approver, original file, expiry, graph outcome —
// so a client that opens a document from the list (not from a search hit) has
// the same facts as one that came from search.
func TestDocGetRecordFields(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	dept := newDepartment(t, "doclist-detail", "approved", "")
	id := newDocument(t, "Datenblatt", admin, true, dept)
	bare := newDocument(t, "Notiz", admin, true, dept)

	validUntil := time.Date(2031, 6, 30, 0, 0, 0, 0, time.UTC)
	validFrom := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := adminDB.Pool().Exec(ctx(), `
		update public.documents set
		  created_by_name = 'Erika Muster', approved_by_name = 'Max Muster',
		  storage_path = 'docs/datenblatt.docx',
		  storage_content_type = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
		  storage_preview_path = 'docs/datenblatt.pdf',
		  valid_until = $2, valid_from = $3, graph_status = 'failed', graph_status_detail = 'timeout'
		where id = $1::uuid`, id, validUntil, validFrom); err != nil {
		t.Fatalf("set record fields: %v", err)
	}

	got, err := doclist.Get(ctx(), testDB, claims(admin), id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	checks := []struct{ name, got, want string }{
		{"created_by_name", str(got.CreatedByName), "Erika Muster"},
		{"approved_by_name", str(got.ApprovedByName), "Max Muster"},
		{"storage_path", str(got.StoragePath), "docs/datenblatt.docx"},
		{"storage_content_type", str(got.StorageContentType), "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"storage_preview_path", str(got.StoragePreviewPath), "docs/datenblatt.pdf"},
		{"graph_status", got.GraphStatus, "failed"},
		{"graph_status_detail", str(got.GraphStatusDetail), "timeout"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if got.ValidUntil == nil || !got.ValidUntil.Equal(validUntil) {
		t.Errorf("valid_until = %v, want %v", got.ValidUntil, validUntil)
	}
	if got.ValidFrom == nil || !got.ValidFrom.Equal(validFrom) {
		t.Errorf("valid_from = %v, want %v", got.ValidFrom, validFrom)
	}

	// A document without these facts reads as absent, not as empty strings.
	plain, err := doclist.Get(ctx(), testDB, claims(admin), bare)
	if err != nil {
		t.Fatalf("get bare: %v", err)
	}
	if plain.CreatedByName != nil || plain.StoragePath != nil || plain.ValidUntil != nil || plain.ValidFrom != nil || plain.StoragePreviewPath != nil {
		t.Errorf("bare document: want nil record fields, got %+v", plain)
	}
}

// TestDocGetPermissions: the whole-document read says which actions the caller
// may take, by the same rule the row-level security enforces — its creator and
// an admin/supervisor may change it, only an admin/supervisor may approve it or
// purge its archived versions.
func TestDocGetPermissions(t *testing.T) {
	requireDB(t)
	author := newUser(t, "user1")
	other := newUser(t, "user1")
	supervisor := newUser(t, "supervisor")
	dept := newDepartment(t, "doclist-permissions", "approved", "")
	group := newGroup(t, "doclist-permissions")
	addMember(t, author, group)
	addMember(t, other, group)
	attachGroup(t, dept, group)
	id := newDocument(t, "Arbeitsanweisung", author, true, dept)

	cases := []struct {
		name string
		user string
		want doclist.Permissions
	}{
		{"author", author, doclist.Permissions{Edit: true}},
		{"other user", other, doclist.Permissions{}},
		{"supervisor", supervisor, doclist.Permissions{Edit: true, Approve: true, Reject: true, PurgeVersions: true}},
	}
	for _, c := range cases {
		got, err := doclist.Get(ctx(), testDB, claims(c.user), id)
		if err != nil {
			t.Fatalf("%s: get: %v", c.name, err)
		}
		if got.Permissions != c.want {
			t.Errorf("%s: permissions = %+v, want %+v", c.name, got.Permissions, c.want)
		}
	}
}
