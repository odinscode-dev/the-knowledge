package rlstest

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/memory"
)

// an agent's working memory belongs to the account that wrote it. Nobody
// else sees, changes or deletes it — administrators and supervisors included —
// entries expire, a recall extends them, and the retention job removes them.

func memoryService(t *testing.T) *memory.Service {
	t.Helper()
	return memory.New(testDB, 30, slog.Default())
}

// memoryRow reads an entry past RLS, as the operator would.
func memoryRow(t *testing.T, id string) (exists bool, expires time.Time, recalled *time.Time) {
	t.Helper()
	err := adminDB.Pool().QueryRow(ctx(),
		`select expires_at, last_recalled_at from memory.entry where id = $1::uuid`, id,
	).Scan(&expires, &recalled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, time.Time{}, nil
	}
	if err != nil {
		t.Fatalf("read memory row: %v", err)
	}
	return true, expires, recalled
}

func TestMemory_OnlyTheOwnerSeesChangesOrDeletes(t *testing.T) {
	requireDB(t)
	svc := memoryService(t)
	owner := newUser(t, "user2")
	project := "TK-" + randSuffix()

	e, err := svc.Remember(ctx(), claims(owner), project, "Decided: memory is private", []string{"decision"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if got, err := svc.Recall(ctx(), claims(owner), strings.ToLower(project), "", 0); err != nil || len(got) != 1 || got[0].ID != e.ID {
		t.Fatalf("the owner must recall their entry (project ignoring case): %v %v", got, err)
	}

	for _, role := range []string{"user1", "user2", "supervisor", "admin"} {
		other := newUser(t, role)
		c := claims(other)

		if got, err := svc.Recall(ctx(), c, project, "", 0); err != nil || len(got) != 0 {
			t.Errorf("%s recalls someone else's memory: %v %v", role, got, err)
		}
		if got, total, err := svc.List(ctx(), c, "", 0); err != nil || len(got) != 0 || total != 0 {
			t.Errorf("%s lists someone else's memory: %v %d %v", role, got, total, err)
		}
		if _, err := svc.Get(ctx(), c, e.ID); !errors.Is(err, memory.ErrNotFound) {
			t.Errorf("%s reads someone else's entry: %v", role, err)
		}
		if err := svc.Forget(ctx(), c, e.ID); !errors.Is(err, memory.ErrNotFound) {
			t.Errorf("%s forgets someone else's entry: %v", role, err)
		}
		if n := countAs(t, other, `select count(*)::int from memory.entry`); n != 0 {
			t.Errorf("%s sees %d rows of memory.entry directly", role, n)
		}

		// Straight SQL, past the service: no update, no delete, no insert in another's name.
		var updated, deleted int64
		err := testDB.WithUser(ctx(), c, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx(), `update memory.entry set expires_at = now() + interval '10 years' where id = $1::uuid`, e.ID)
			if err != nil {
				return err
			}
			updated = tag.RowsAffected()
			tag, err = tx.Exec(ctx(), `delete from memory.entry where id = $1::uuid`, e.ID)
			deleted = tag.RowsAffected()
			return err
		})
		if err != nil || updated != 0 || deleted != 0 {
			t.Errorf("%s changed someone else's entry: updated %d, deleted %d, err %v", role, updated, deleted, err)
		}
		err = testDB.WithUser(ctx(), c, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(), `insert into memory.entry (owner_user_id, project, text, expires_at)
				values ($1::uuid, $2, 'planted', now() + interval '1 day')`, owner, project)
			return err
		})
		if !isRLSViolation(err) {
			t.Errorf("%s planted an entry in someone else's memory: %v", role, err)
		}
	}

	if ok, _, _ := memoryRow(t, e.ID); !ok {
		t.Fatal("the entry is gone after the other accounts' attempts")
	}
	if got, _ := svc.Recall(ctx(), claims(owner), project, "", 0); len(got) != 1 || got[0].Text != "Decided: memory is private" {
		t.Errorf("the owner's entry changed: %v", got)
	}
	if err := svc.Forget(ctx(), claims(owner), e.ID); err != nil {
		t.Fatalf("the owner forgets: %v", err)
	}
	if ok, _, _ := memoryRow(t, e.ID); ok {
		t.Error("forget left the row")
	}
}

// isRLSViolation: a WITH CHECK failure is "new row violates row-level security
// policy" (42501).
func isRLSViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "row-level security")
}

func TestMemory_OwnerCannotRewriteANote(t *testing.T) {
	requireDB(t)
	svc := memoryService(t)
	owner := newUser(t, "user1")
	e, err := svc.Remember(ctx(), claims(owner), "TK", "original", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = testDB.WithUser(ctx(), claims(owner), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx(), `update memory.entry set text = 'rewritten' where id = $1::uuid`, e.ID)
		return err
	})
	if err == nil {
		t.Error("only the expiry and the recall time may be updated, not the text")
	}
}

func TestMemory_AppRoleCannotReadEntries(t *testing.T) {
	requireDB(t)
	// ks_app bypasses RLS on its own connection; it must hold no grant on the table.
	var n int
	if err := testDB.Pool().QueryRow(ctx(), `select count(*) from memory.entry`).Scan(&n); err == nil {
		t.Error("the backend's own connection reads memory.entry")
	}
}

func TestMemory_ExpiryRecallExtendsAndRetentionRemoves(t *testing.T) {
	requireDB(t)
	svc := memoryService(t)
	owner := newUser(t, "user1")
	project := "exp-" + randSuffix()

	e, err := svc.Remember(ctx(), claims(owner), project, "assumption: the job runs hourly", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(e.ExpiresAt); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Errorf("a new entry should expire in 30 days, got %v", d)
	}

	// Close to expiry: a list does not extend, a recall does.
	if _, err := adminDB.Pool().Exec(ctx(), `update memory.entry set expires_at = now() + interval '1 day' where id = $1::uuid`, e.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.List(ctx(), claims(owner), project, 0); err != nil {
		t.Fatal(err)
	}
	if _, exp, rec := memoryRow(t, e.ID); time.Until(exp) > 2*24*time.Hour || rec != nil {
		t.Errorf("list_memory extended the entry: %v %v", exp, rec)
	}
	got, err := svc.Recall(ctx(), claims(owner), project, "hourly", 0)
	if err != nil || len(got) != 1 {
		t.Fatalf("recall: %v %v", got, err)
	}
	_, exp, rec := memoryRow(t, e.ID)
	if time.Until(exp) < 29*24*time.Hour || rec == nil {
		t.Errorf("recall did not extend the entry: expires %v, recalled %v", exp, rec)
	}
	if !got[0].ExpiresAt.Equal(exp) {
		t.Errorf("recall reports expiry %v, stored %v", got[0].ExpiresAt, exp)
	}
	// A recall never shortens a longer expiry.
	if _, err := adminDB.Pool().Exec(ctx(), `update memory.entry set expires_at = now() + interval '100 days' where id = $1::uuid`, e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Recall(ctx(), claims(owner), project, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, exp, _ := memoryRow(t, e.ID); time.Until(exp) < 99*24*time.Hour {
		t.Errorf("recall shortened the expiry to %v", exp)
	}

	// Expired: invisible at once, removed by the job.
	if _, err := adminDB.Pool().Exec(ctx(), `update memory.entry set expires_at = now() - interval '1 minute' where id = $1::uuid`, e.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Recall(ctx(), claims(owner), project, "", 0); len(got) != 0 {
		t.Errorf("an expired entry is still recalled: %v", got)
	}
	if _, err := svc.Get(ctx(), claims(owner), e.ID); !errors.Is(err, memory.ErrNotFound) {
		t.Errorf("an expired entry is still readable: %v", err)
	}
	if err := svc.Forget(ctx(), claims(owner), e.ID); !errors.Is(err, memory.ErrNotFound) {
		t.Errorf("forgetting an expired entry: %v", err)
	}
	keep, err := svc.Remember(ctx(), claims(owner), project, "still current", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := svc.PurgeExpired(ctx()); n < 1 {
		t.Errorf("the retention job removed %d entries", n)
	}
	if ok, _, _ := memoryRow(t, e.ID); ok {
		t.Error("the expired row is still there after the retention job")
	}
	if ok, _, _ := memoryRow(t, keep.ID); !ok {
		t.Error("the retention job removed a live entry")
	}
}

func TestMemory_RecallFullTextAndOrder(t *testing.T) {
	requireDB(t)
	svc := memoryService(t)
	owner := newUser(t, "user1")
	project := "fts-" + randSuffix()
	remember := func(text string, tags ...string) string {
		e, err := svc.Remember(ctx(), claims(owner), project, text, tags)
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	deploy := remember("The deployment uses docker compose")
	lunch := remember("Lunch is at noon")
	tagged := remember("Ask Alex about the backup window", "open")
	other := "other-" + randSuffix()
	if _, err := svc.Remember(ctx(), claims(owner), other, "deployment in the other project", nil); err != nil {
		t.Fatal(err)
	}

	got, err := svc.Recall(ctx(), claims(owner), project, "deploy", 0)
	if err != nil || len(got) != 1 || got[0].ID != deploy {
		t.Errorf("prefix match within the project: %v %v", got, err)
	}
	got, _ = svc.Recall(ctx(), claims(owner), project, "open", 0)
	if len(got) != 1 || got[0].ID != tagged {
		t.Errorf("tags are searched: %v", got)
	}
	// Any word, not every word; only stop words = the newest.
	got, _ = svc.Recall(ctx(), claims(owner), project, "lunch deployment", 0)
	if len(got) != 2 {
		t.Errorf("any-word match: %v", got)
	}
	got, _ = svc.Recall(ctx(), claims(owner), project, "the and", 0)
	if len(got) != 3 || got[0].ID != tagged || got[2].ID != deploy {
		t.Errorf("stop words only: newest first, got %v", got)
	}
	got, _ = svc.Recall(ctx(), claims(owner), project, "", 2)
	if len(got) != 2 || got[0].ID != tagged || got[1].ID != lunch {
		t.Errorf("no query: newest first, limited: %v", got)
	}
	if _, total, _ := svc.List(ctx(), claims(owner), "", 0); total != 4 {
		t.Errorf("list over all projects: %d", total)
	}
}

func TestMemory_SecretsAreMasked(t *testing.T) {
	requireDB(t)
	svc := memoryService(t)
	owner := newUser(t, "user1")
	e, err := svc.Remember(ctx(), claims(owner), "TK", "deploy with password=hunter2x and ks_0123456789abcdefghij", []string{"token=abc123"})
	if err != nil {
		t.Fatal(err)
	}
	var text string
	var tags []string
	if err := adminDB.Pool().QueryRow(ctx(), `select text, tags from memory.entry where id = $1::uuid`, e.ID).Scan(&text, &tags); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "hunter2x") || strings.Contains(text, "ks_0123456789") || !strings.Contains(text, "[masked]") {
		t.Errorf("stored unmasked: %q", text)
	}
	if strings.Contains(strings.Join(tags, " "), "abc123") {
		t.Errorf("tag stored unmasked: %v", tags)
	}
}

func TestMemory_CapPerAccount(t *testing.T) {
	requireDB(t)
	svc := memoryService(t)
	owner := newUser(t, "user1")
	// Fill to the cap past RLS (fast), plus expired rows that must not count.
	if _, err := adminDB.Pool().Exec(ctx(), `insert into memory.entry (owner_user_id, project, text, expires_at)
		select $1::uuid, 'cap', 'n' || g, now() + interval '1 day' from generate_series(1, $2::int) g`, owner, memory.MaxEntries-1); err != nil {
		t.Fatal(err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `insert into memory.entry (owner_user_id, project, text, expires_at)
		select $1::uuid, 'cap', 'old' || g, now() - interval '1 day' from generate_series(1, 5) g`, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Remember(ctx(), claims(owner), "cap", "the last one that fits", nil); err != nil {
		t.Fatalf("entry %d must fit: %v", memory.MaxEntries, err)
	}
	if _, err := svc.Remember(ctx(), claims(owner), "cap", "one too many", nil); !errors.Is(err, memory.ErrFull) {
		t.Errorf("want ErrFull, got %v", err)
	}
	// Someone else is not affected by this account's cap.
	if _, err := svc.Remember(ctx(), claims(newUser(t, "user1")), "cap", "mine", nil); err != nil {
		t.Errorf("another account hit the first one's cap: %v", err)
	}
}

func TestMemory_RejectsBadArguments(t *testing.T) {
	requireDB(t)
	svc := memoryService(t)
	owner := newUser(t, "user1")
	for name, call := range map[string]func() error{
		"empty project": func() error { _, err := svc.Remember(ctx(), claims(owner), " ", "x", nil); return err },
		"empty text":    func() error { _, err := svc.Remember(ctx(), claims(owner), "TK", " ", nil); return err },
		"long text": func() error {
			_, err := svc.Remember(ctx(), claims(owner), "TK", strings.Repeat("a", memory.MaxTextChars+1), nil)
			return err
		},
		"too many tags": func() error {
			_, err := svc.Remember(ctx(), claims(owner), "TK", "x", strings.Fields("a b c d e f g h i j k"))
			return err
		},
	} {
		if err := call(); !errors.Is(err, memory.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	if _, err := svc.Remember(ctx(), claims(owner), "TK", strings.Repeat("ä", memory.MaxTextChars), nil); err != nil {
		t.Errorf("exactly %d characters (not bytes) must fit: %v", memory.MaxTextChars, err)
	}
}
