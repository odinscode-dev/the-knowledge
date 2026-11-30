package backup

import (
	"archive/tar"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// sealFile seals src into dst (mode 0600).
func sealFile(box *SecretBox, src, dst string) error {
	plain, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	sealed, err := box.Seal(plain)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, sealed, 0o600)
}

// openFile reads and opens a file sealed by sealFile.
func openFile(box *SecretBox, path string) ([]byte, error) {
	sealed, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return box.Open(sealed)
}

// archiveSealed archives dir like ArchiveDir but leaves only the sealed result
// at dst: the plain archive exists as a private temporary file for as long as
// sealing takes. Returns the number of entries.
func archiveSealed(dir, dst string, box *SecretBox) (int, error) {
	scratch, err := os.MkdirTemp("", "ks-backup-archive-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(scratch)
	name := filepath.Join(scratch, "archive.tar.gz")
	n, err := ArchiveDir(dir, name)
	if err != nil {
		return 0, err
	}
	if err := sealFile(box, name, dst); err != nil {
		return 0, err
	}
	return n, nil
}

// withOpened opens the sealed file into a private temporary file, runs fn on its
// path and removes it again.
func withOpened(box *SecretBox, path string, fn func(plainPath string) (int, error)) (int, error) {
	plain, err := openFile(box, path)
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp("", "ks-backup-open-*")
	if err != nil {
		return 0, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(plain); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	return fn(name)
}

// readSealedArchive reads a sealed tar.gz to the end (see ReadArchive).
func readSealedArchive(path string, box *SecretBox, visit func(*tar.Header, io.Reader) error) (int, error) {
	return withOpened(box, path, func(plain string) (int, error) { return ReadArchive(plain, visit) })
}

// RestoreSealedArchive opens a sealed archive and unpacks it into dst.
func RestoreSealedArchive(archive, dst string, box *SecretBox) (int, error) {
	return withOpened(box, archive, func(plain string) (int, error) { return RestoreArchive(plain, dst) })
}

// OpenConfig returns the deployment's .env from a set: opened with box when the
// set is sealed, as it is when the set predates sealing.
func OpenConfig(dir string, box *SecretBox) ([]byte, error) {
	sealed := filepath.Join(dir, ConfigFileSealed)
	if _, err := os.Stat(sealed); err == nil {
		if box == nil {
			return nil, ErrNoSealKey
		}
		return openFile(box, sealed)
	}
	plain, err := os.ReadFile(filepath.Join(dir, ConfigFile))
	if err != nil {
		return nil, fmt.Errorf("the set has no deployment config: %w", err)
	}
	return plain, nil
}
