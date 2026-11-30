package rlstest

import (
	"log/slog"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/seed"
)

func defaultLanguage(t *testing.T) string {
	t.Helper()
	var l string
	if err := adminDB.Pool().QueryRow(ctx(), `select default_language from public.app_settings where id`).Scan(&l); err != nil {
		t.Fatal(err)
	}
	return l
}

func setDefaultLanguage(t *testing.T, l string) {
	t.Helper()
	if _, err := adminDB.Pool().Exec(ctx(), `update public.app_settings set default_language = $1 where id`, l); err != nil {
		t.Fatal(err)
	}
}

// TestInitialLanguage: KS_DEFAULT_LANGUAGE sets the instance language on a
// fresh deployment only — while no document exists — and never overrides a
// language once anything has been stored.
func TestInitialLanguage(t *testing.T) {
	requireDB(t)
	logger := slog.Default()
	owner := newUser(t, "admin")

	t.Run("on a fresh database it sets the language", func(t *testing.T) {
		if _, err := adminDB.Pool().Exec(ctx(), `delete from public.documents`); err != nil {
			t.Fatal(err)
		}
		setDefaultLanguage(t, "en")
		if err := seed.InitialLanguage(ctx(), testDB, "de", logger); err != nil {
			t.Fatal(err)
		}
		if got := defaultLanguage(t); got != "de" {
			t.Errorf("default language = %q, want de", got)
		}
	})

	t.Run("once a document exists it changes nothing", func(t *testing.T) {
		newDocument(t, "already here", owner, true, reservedDeptID(t, "public"))
		setDefaultLanguage(t, "en")
		if err := seed.InitialLanguage(ctx(), testDB, "es", logger); err != nil {
			t.Fatal(err)
		}
		if got := defaultLanguage(t); got != "en" {
			t.Errorf("default language = %q, want en (untouched)", got)
		}
	})

	t.Run("empty and unsupported values change nothing", func(t *testing.T) {
		if _, err := adminDB.Pool().Exec(ctx(), `delete from public.documents`); err != nil {
			t.Fatal(err)
		}
		setDefaultLanguage(t, "en")
		for _, l := range []string{"", "fr", "DE"} {
			if err := seed.InitialLanguage(ctx(), testDB, l, logger); err != nil {
				t.Fatalf("%q: %v", l, err)
			}
			if got := defaultLanguage(t); got != "en" {
				t.Errorf("%q changed the language to %q", l, got)
			}
		}
	})
}
