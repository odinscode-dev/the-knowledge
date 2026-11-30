package backup

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func writeTar(t *testing.T, path string, entries []tar.Header, bodies map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for i := range entries {
		h := entries[i]
		if body, ok := bodies[h.Name]; ok {
			h.Size = int64(len(body))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if body, ok := bodies[h.Name]; ok {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// "l1 -> ." and "l2 -> l1/.." are each local to the eye, yet l2 is the parent of
// the target: a file written through it would land outside.
func TestRestoreArchive_RefusesASymlinkChainOutOfTheTarget(t *testing.T) {
	tmp := t.TempDir()
	archive := filepath.Join(tmp, "a.tar.gz")
	writeTar(t, archive, []tar.Header{
		{Name: "l1", Typeflag: tar.TypeSymlink, Linkname: "."},
		{Name: "l2", Typeflag: tar.TypeSymlink, Linkname: "l1/.."},
		{Name: "l2/evil", Typeflag: tar.TypeReg, Mode: 0o644},
	}, map[string]string{"l2/evil": "x"})

	dst := filepath.Join(tmp, "target")
	if _, err := RestoreArchive(archive, dst); err == nil {
		t.Fatal("the chain was restored")
	}
	if _, err := os.Stat(filepath.Join(tmp, "evil")); err == nil {
		t.Fatal("a file was written outside the target")
	}
}

func TestRestoreArchive_StillRestoresADownwardSymlink(t *testing.T) {
	tmp := t.TempDir()
	archive := filepath.Join(tmp, "a.tar.gz")
	writeTar(t, archive, []tar.Header{
		{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "dir/file", Typeflag: tar.TypeReg, Mode: 0o644},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "dir/file"},
	}, map[string]string{"dir/file": "hello"})

	dst := filepath.Join(tmp, "target")
	if _, err := RestoreArchive(archive, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "link"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("link = %q, %v", got, err)
	}
}
