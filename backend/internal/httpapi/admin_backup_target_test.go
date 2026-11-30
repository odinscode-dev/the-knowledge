package httpapi

import (
	"strings"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/backup"
)

func TestMergeSecrets(t *testing.T) {
	old := backup.Secrets{AccessKey: "ak", SecretKey: "sk", CryptPassphrase: "the original passphrase"}

	// Editing without retyping the keys keeps them.
	got, err := mergeSecrets(backup.KindS3, backup.Secrets{}, old)
	if err != nil || got != old {
		t.Errorf("blank input = %+v %v, want the stored secrets", got, err)
	}
	// A new key replaces only that key.
	got, _ = mergeSecrets(backup.KindS3, backup.Secrets{SecretKey: "sk2"}, old)
	if got.AccessKey != "ak" || got.SecretKey != "sk2" {
		t.Errorf("partial update = %+v", got)
	}
	// The passphrase is set once: a different one is refused, the same one is fine.
	if _, err := mergeSecrets(backup.KindS3, backup.Secrets{CryptPassphrase: "another passphrase!!"}, old); err == nil ||
		!strings.Contains(err.Error(), "cannot be changed") {
		t.Errorf("changing the passphrase: %v", err)
	}
	if _, err := mergeSecrets(backup.KindS3, backup.Secrets{CryptPassphrase: old.CryptPassphrase}, old); err != nil {
		t.Errorf("repeating the passphrase: %v", err)
	}
	// First save: the passphrase comes from the input.
	first, _ := mergeSecrets(backup.KindS3, backup.Secrets{AccessKey: "a", SecretKey: "b", CryptPassphrase: "a fresh passphrase!!"}, backup.Secrets{})
	if first.CryptPassphrase != "a fresh passphrase!!" {
		t.Errorf("first save = %+v", first)
	}
	// Switching to SFTP drops the S3 keys; a password replaces the key pair wholesale.
	sftp, _ := mergeSecrets(backup.KindSFTP, backup.Secrets{Password: "pw"}, old)
	if sftp.AccessKey != "" || sftp.SecretKey != "" || sftp.Password != "pw" || sftp.CryptPassphrase != old.CryptPassphrase {
		t.Errorf("s3 -> sftp = %+v", sftp)
	}
}
