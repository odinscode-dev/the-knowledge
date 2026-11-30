// Package convert turns DOCX/XLSX/PPTX into a PDF for inline preview, by
// shelling out to office2pdf (Apache-2.0, github.com/developer0hye/office2pdf,
// pinned in the Dockerfile). It is a single static binary — no LibreOffice, no
// Chromium — so it runs as a subprocess against temp files (the tool has no
// stdin/stdout mode) rather than as a separate service.
//
// Chosen over LibreOffice after converting representative test documents
// (a contract-style DOCX with a header/footer/table, a budget-style XLSX with
// formulas, a multi-slide PPTX) and inspecting the actual output: DOCX and
// PPTX fidelity was excellent. XLSX has one known limitation — a cell whose
// wrapped text exceeds its row height can visually overlap the row below —
// disclosed, not silently accepted; still far better than no preview at all.
package convert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/odinscode-dev/the-knowledge/internal/subproc"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrUnsupported means the content type is not one office2pdf converts.
var ErrUnsupported = errors.New("unsupported content type for conversion")

// mediaExtensions maps a content type to the file extension office2pdf needs
// to recognize the format — it has no --format flag, only reads the suffix.
var mediaExtensions = map[string]string{
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
}

// Supports reports whether ToPDF can convert this content type.
func Supports(contentType string) bool {
	_, ok := mediaExtensions[mediaType(contentType)]
	return ok
}

// Converter runs office2pdf as a subprocess.
type Converter struct {
	binPath string
}

// New builds a Converter. binPath is the office2pdf binary (KS_OFFICE2PDF_BIN,
// defaulting to /usr/local/bin/office2pdf where the Dockerfile places it).
func New(binPath string) *Converter {
	return &Converter{binPath: binPath}
}

// conversionTimeout bounds one conversion; a document that needs longer is
// treated as failed, the original stays stored either way.
const conversionTimeout = 2 * time.Minute

// ToPDF converts data (a DOCX/XLSX/PPTX) to PDF bytes. Every call gets its own
// temp directory, removed unconditionally, so concurrent conversions and a
// failed one never leave stray files or interfere with each other.
func (c *Converter) ToPDF(ctx context.Context, contentType string, data []byte) ([]byte, error) {
	ext, ok := mediaExtensions[mediaType(contentType)]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, contentType)
	}

	dir, err := os.MkdirTemp("", "office2pdf-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)

	in := filepath.Join(dir, "input"+ext)
	out := filepath.Join(dir, "output.pdf")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, fmt.Errorf("write input: %w", err)
	}

	cmd, cancel := subproc.Command(ctx, conversionTimeout, c.binPath, in, "-o", out)
	defer cancel()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// A crafted document (one huge embedded image) must make office2pdf fail its
	// allocation, not push the backend container into the OOM killer; the original
	// stays stored and only the preview is missing.
	if err := subproc.Run(cmd, subproc.MemoryLimit); err != nil {
		return nil, fmt.Errorf("office2pdf: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}

	pdf, err := os.ReadFile(out)
	if err != nil {
		return nil, fmt.Errorf("read converted pdf: %w", err)
	}
	return pdf, nil
}

func mediaType(contentType string) string {
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	return strings.ToLower(strings.TrimSpace(contentType))
}
