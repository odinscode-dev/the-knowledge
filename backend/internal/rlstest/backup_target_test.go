package rlstest

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

const testSecretsKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

// TestBackupTarget_StoredSealedAndInvisibleToUsers: the target round-trips
// through the database, the credentials are not readable in the table, and no
// signed-in role can read or change it.
func TestBackupTarget_StoredSealedAndInvisibleToUsers(t *testing.T) {
	requireDB(t)
	if _, err := testDB.Pool().Exec(ctx(), `delete from auth_admin.backup_target`); err != nil {
		t.Fatalf("reset: %v", err)
	}
	box, err := backup.NewSecretBox(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	target := backup.Target{Kind: backup.KindS3, Enabled: true,
		Settings: backup.Settings{Endpoint: "http://garage:3900", Bucket: "tk-backups", Path: "knowledge"},
		Secrets:  backup.Secrets{AccessKey: "GKaccess", SecretKey: "very-secret-key", CryptPassphrase: "a long enough passphrase"}}
	if err := backup.SaveTarget(ctx(), testDB.Pool(), box, target); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := backup.LoadTarget(ctx(), testDB.Pool(), box)
	if err != nil || got == nil {
		t.Fatalf("load: %v %v", got, err)
	}
	if got.Secrets != target.Secrets || got.Settings.Bucket != "tk-backups" || !got.SyncRequested {
		t.Errorf("round trip = %+v", got)
	}
	var raw string
	if err := testDB.Pool().QueryRow(ctx(),
		`select encode(secrets, 'escape') || settings::text from auth_admin.backup_target`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"very-secret-key", "GKaccess", "a long enough passphrase"} {
		if strings.Contains(raw, leak) {
			t.Errorf("%q is readable in the table", leak)
		}
	}
	pub, err := backup.LoadPublic(ctx(), testDB.Pool())
	if err != nil || pub == nil || pub.Settings.Endpoint != "http://garage:3900" {
		t.Errorf("public view = %+v %v", pub, err)
	}

	for _, role := range []string{"admin", "supervisor", "user1"} {
		uid := newUser(t, role)
		err := testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
			var n int
			return tx.QueryRow(ctx(), `select count(*) from auth_admin.backup_target`).Scan(&n)
		})
		if err == nil {
			t.Errorf("%s can read the backup target table directly", role)
		}
		err = testDB.WithUser(ctx(), claims(uid), func(tx pgx.Tx) error {
			_, e := tx.Exec(ctx(), `delete from auth_admin.backup_target`)
			return e
		})
		if err == nil {
			t.Errorf("%s can delete the backup target", role)
		}
	}

	if err := backup.ClearSyncRequest(ctx(), testDB.Pool()); err != nil {
		t.Fatal(err)
	}
	if ok, err := backup.RequestSync(ctx(), testDB.Pool()); err != nil || !ok {
		t.Errorf("request sync = %v %v", ok, err)
	}
	if err := backup.DeleteTarget(ctx(), testDB.Pool()); err != nil {
		t.Fatal(err)
	}
	if ok, _ := backup.RequestSync(ctx(), testDB.Pool()); ok {
		t.Error("a sync must not be requested without a target")
	}
}
