package rlstest

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/ingest"
)

// auditVersionAndEvent archives a version and audits the write in ONE
// transaction, the way the ingest service does, so both carry the same
// timestamp. detail is the audit detail as JSON; it returns the audit row's
// time.
func auditVersionAndEvent(t *testing.T, actor, docID string, version int, title, text, action, detail string) time.Time {
	t.Helper()
	var at time.Time
	err := testDB.WithUser(ctx(), claims(actor), func(tx pgx.Tx) error {
		if version > 0 {
			if _, err := tx.Exec(ctx(), `
				insert into public.document_versions (document_id, version_number, title, text)
				values ($1::uuid, $2, $3, $4)`, docID, version, title, text); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx(), `select audit.log_event('document', $1::uuid, $2, $3::jsonb)`, docID, action, detail)
		return err
	})
	if err != nil {
		t.Fatalf("archive + audit: %v", err)
	}
	// audit.event admits no role but the privileged one, so read the time back as it.
	if err := adminDB.Pool().QueryRow(ctx(), `select max(occurred_at) from audit.event where target_id = $1::uuid`, docID).Scan(&at); err != nil {
		t.Fatalf("read the audit row's time: %v", err)
	}
	return at
}

func TestChangeOf(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "admin")
	owner := newUser(t, "user1")
	doc := newDocument(t, "T2", owner, true, reservedDeptID(t, "public"))
	if _, err := adminDB.Pool().Exec(ctx(), `update public.documents set title = 'T2', text = 'text2' where id = $1::uuid`, doc); err != nil {
		t.Fatal(err)
	}
	svc := ingest.New(testDB, nil, nil, nil, nil, slog.Default(), 0, 0, 0)
	as := claims(admin)

	// The history: created as T0/text0, edited to T1/text1, edited to T2/text2
	// (the live document). The first edit's audit row names its version, the
	// second is an older row without the name; a third write changed nothing.
	created := auditVersionAndEvent(t, owner, doc, 0, "", "", "create", `{"title":"T0"}`)
	e1 := auditVersionAndEvent(t, owner, doc, 1, "T0", "text0", "update", `{"title":"T1","archived_version":1}`)
	e2 := auditVersionAndEvent(t, owner, doc, 2, "T1", "text1", "update", `{"title":"T2"}`)
	e3 := auditVersionAndEvent(t, owner, doc, 0, "", "", "update", `{"title":"T2"}`)

	t.Run("an update with a named version: before is that version, after the next one", func(t *testing.T) {
		c, err := svc.ChangeOf(ctx(), as, doc, "update", e1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if c.Before == nil || c.Before.Title != "T0" || c.Before.Text != "text0" || c.Before.Version != 1 {
			t.Errorf("before = %+v", c.Before)
		}
		if c.After.Title != "T1" || c.After.Text != "text1" || c.After.Version != 2 || c.AfterIsCurrent {
			t.Errorf("after = %+v current=%v", c.After, c.AfterIsCurrent)
		}
	})

	t.Run("a patch shows its change like an update", func(t *testing.T) {
		c, err := svc.ChangeOf(ctx(), as, doc, "patch", e1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if c.Before == nil || c.Before.Title != "T0" || c.After.Title != "T1" {
			t.Errorf("change = %+v", c)
		}
	})

	t.Run("an older row without a version number is found by its timestamp; the last change ends at the live document", func(t *testing.T) {
		c, err := svc.ChangeOf(ctx(), as, doc, "update", e2, 0)
		if err != nil {
			t.Fatal(err)
		}
		if c.Before == nil || c.Before.Title != "T1" || c.Before.Text != "text1" {
			t.Errorf("before = %+v", c.Before)
		}
		if c.After.Title != "T2" || c.After.Text != "text2" || !c.AfterIsCurrent {
			t.Errorf("after = %+v current=%v", c.After, c.AfterIsCurrent)
		}
	})

	t.Run("a write that archived nothing has no change to show", func(t *testing.T) {
		if _, err := svc.ChangeOf(ctx(), as, doc, "update", e3, 0); !errors.Is(err, ingest.ErrNoChangeRecorded) {
			t.Errorf("err = %v, want ErrNoChangeRecorded", err)
		}
	})

	t.Run("a creation has no before; its after is the state the first edit superseded", func(t *testing.T) {
		c, err := svc.ChangeOf(ctx(), as, doc, "create", created, 0)
		if err != nil {
			t.Fatal(err)
		}
		if c.Before != nil || c.After.Title != "T0" || c.After.Text != "text0" || c.AfterIsCurrent {
			t.Errorf("change = %+v", c)
		}
	})

	t.Run("a creation of a never-edited document shows the live document", func(t *testing.T) {
		fresh := newDocument(t, "F", owner, true, reservedDeptID(t, "public"))
		at := auditVersionAndEvent(t, owner, fresh, 0, "", "", "create", `{"title":"F"}`)
		c, err := svc.ChangeOf(ctx(), as, fresh, "create", at, 0)
		if err != nil {
			t.Fatal(err)
		}
		if c.After.Title != "F" || !c.AfterIsCurrent {
			t.Errorf("change = %+v", c)
		}
	})

	t.Run("a document without stored text is put together from its chunks, marked approximate", func(t *testing.T) {
		legacy := newDocument(t, "L", owner, true, reservedDeptID(t, "public"))
		seedChunk(t, legacy, 0)
		seedChunk(t, legacy, 1)
		at := auditVersionAndEvent(t, owner, legacy, 0, "", "", "create", `{"title":"L"}`)
		c, err := svc.ChangeOf(ctx(), as, legacy, "create", at, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !c.After.TextIsApproximate || c.After.Text == "" {
			t.Errorf("after = %+v", c.After)
		}
	})

	t.Run("a deleted document is gone", func(t *testing.T) {
		gone := newDocument(t, "G", owner, true, reservedDeptID(t, "public"))
		at := auditVersionAndEvent(t, owner, gone, 1, "G", "x", "update", `{"title":"G"}`)
		if ok, err := tryDeleteDocument(admin, gone); !ok {
			t.Fatal(err)
		}
		if _, err := svc.ChangeOf(ctx(), as, gone, "update", at, 1); !errors.Is(err, ingest.ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("other kinds of write have none", func(t *testing.T) {
		if _, err := svc.ChangeOf(ctx(), as, doc, "delete", e1, 0); !errors.Is(err, ingest.ErrNoChangeRecorded) {
			t.Errorf("err = %v", err)
		}
	})
}
