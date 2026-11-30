package rlstest

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLanguage_OwnChoiceOnly: everyone may set their own interface language and
// nobody else's, the value is checked, and the installation default is the
// admin's alone.
func TestLanguage_OwnChoiceOnly(t *testing.T) {
	requireDB(t)
	alice := newUser(t, "user2")
	bob := newUser(t, "user2")
	admin := newUser(t, "admin")

	set := func(uid, lang string) error {
		return testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(), `select knowledge.update_own_language($1)`, lang)
			return err
		})
	}
	get := func(uid string) *string {
		var l *string
		if err := adminDB.Pool().QueryRow(ctx(), `select language from public.profiles where user_id = $1::uuid`, uid).Scan(&l); err != nil {
			t.Fatal(err)
		}
		return l
	}

	if err := set(alice, "de"); err != nil {
		t.Fatalf("set own language: %v", err)
	}
	if l := get(alice); l == nil || *l != "de" {
		t.Errorf("alice = %v, want de", l)
	}
	if l := get(bob); l != nil {
		t.Errorf("bob = %v, must be untouched", *l)
	}
	if err := set(alice, "fr"); err == nil {
		t.Error("an unsupported language must be rejected by the check")
	}
	if err := set(alice, ""); err != nil {
		t.Fatal(err)
	}
	if l := get(alice); l != nil {
		t.Errorf("empty string must clear the choice, got %v", *l)
	}

	// Default language: readable by everyone, changeable by an admin only.
	change := func(uid string) (int64, error) {
		var n int64
		err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx(), `update public.app_settings set default_language = 'es' where id`)
			n = tag.RowsAffected()
			return err
		})
		return n, err
	}
	if n, err := change(alice); err != nil || n != 0 {
		t.Errorf("a plain user changed the default language (%d rows, %v)", n, err)
	}
	if n, err := change(admin); err != nil || n != 1 {
		t.Errorf("admin could not change the default language (%d rows, %v)", n, err)
	}
	if _, err := adminDB.Pool().Exec(ctx(), `update public.app_settings set default_language = 'en' where id`); err != nil {
		t.Fatal(err)
	}
}
