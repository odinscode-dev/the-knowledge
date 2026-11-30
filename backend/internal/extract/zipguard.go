package extract

import (
	"archive/zip"
	"fmt"
	"io"
)

// Bounds on what an OOXML archive may unpack to. The upload limit bounds the
// compressed file only, and deflate reaches about 1000:1, so a few megabytes can
// declare (or really hold) gigabytes of XML that the text extraction would
// stream through and collect.
const (
	maxEntryBytes   = 64 << 20  // one part of the archive
	maxArchiveBytes = 256 << 20 // all parts together, as the archive declares them
)

// openEntry opens one part of an archive for reading, failing once it has
// produced more than maxEntryBytes — whatever size the archive's header claims.
func openEntry(f *zip.File) (io.ReadCloser, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	return &limitedEntry{ReadCloser: rc, name: f.Name, left: maxEntryBytes}, nil
}

type limitedEntry struct {
	io.ReadCloser
	name string
	left int64
}

func (l *limitedEntry) Read(p []byte) (int, error) {
	n, err := l.ReadCloser.Read(p)
	l.left -= int64(n)
	if l.left < 0 {
		return n, fmt.Errorf("%w: %s unpacks to more than %d MiB", ErrUnsupported, l.name, maxEntryBytes>>20)
	}
	return n, err
}

// checkArchiveSize refuses an archive whose parts declare more than
// maxArchiveBytes in total.
func checkArchiveSize(zr *zip.Reader) error {
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
		if total > maxArchiveBytes {
			return fmt.Errorf("%w: archive unpacks to more than %d MiB", ErrUnsupported, maxArchiveBytes>>20)
		}
	}
	return nil
}
