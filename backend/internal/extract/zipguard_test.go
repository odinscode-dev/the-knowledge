package extract

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"testing"
)

func zipWith(t *testing.T, name string, size int) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 1<<20) // zeros: a few KB compressed
	for written := 0; written < size; written += len(chunk) {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return zr
}

func TestOpenEntry_StopsAtTheEntryLimit(t *testing.T) {
	zr := zipWith(t, "word/document.xml", maxEntryBytes+(2<<20))
	rc, err := openEntry(zr.File[0])
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if _, err := io.Copy(io.Discard, rc); !errors.Is(err, ErrUnsupported) {
		t.Errorf("reading past the limit: err = %v, want ErrUnsupported", err)
	}
}

func TestOpenEntry_ReadsANormalEntry(t *testing.T) {
	zr := zipWith(t, "word/document.xml", 1<<20)
	rc, err := openEntry(zr.File[0])
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if n, err := io.Copy(io.Discard, rc); err != nil || n != 1<<20 {
		t.Errorf("n=%d err=%v", n, err)
	}
}

func TestCheckArchiveSize(t *testing.T) {
	if err := checkArchiveSize(zipWith(t, "a", 1<<20)); err != nil {
		t.Errorf("small archive refused: %v", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	chunk := make([]byte, 1<<20)
	for _, name := range []string{"a", "b", "c", "d", "e"} { // 5 x 60 MiB declared
		w, _ := zw.Create(name)
		for i := 0; i < 60; i++ {
			w.Write(chunk)
		}
	}
	zw.Close()
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkArchiveSize(zr); !errors.Is(err, ErrUnsupported) {
		t.Errorf("300 MiB archive: err = %v, want ErrUnsupported", err)
	}
}
