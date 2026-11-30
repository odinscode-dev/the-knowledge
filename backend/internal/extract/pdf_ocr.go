package extract

import (
	"bytes"
	"context"
	"fmt"
	"github.com/odinscode-dev/the-knowledge/internal/subproc"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// scannedPDFText rasterizes every page of a PDF with pdftoppm (Poppler, GPL) and OCRs each page
// image, joining the results with a blank line between pages. Only called
// when pdfText found no embedded text at all: a PDF with SOME text is trusted
// as-is (see Text's switch) — a page-by-page mix of real text and scanned
// images is a known, accepted limitation, not handled here.
//
// Poppler is invoked as a CLI subprocess, same as Tesseract and office2pdf:
// no linking, so knowledge-server's own code is unaffected by Poppler's GPL.
// Distributing Poppler itself (bundled in the backend image) does carry GPL's
// source-offer obligation — see THIRD-PARTY-NOTICES.md at the repo root.
// rasterizeTimeout bounds turning a whole PDF into page images.
const rasterizeTimeout = 5 * time.Minute

// maxOCRPages and ocrTotalTimeout bound what one scanned PDF may cost: every
// page is OCRed in turn, each up to ocrTimeout.
const (
	maxOCRPages     = 100
	ocrTotalTimeout = 20 * time.Minute
)

func scannedPDFText(ctx context.Context, tesseractBin, pdftoppmBin string, data []byte) (string, error) {
	dir, err := os.MkdirTemp("", "pdfocr-*")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)

	in := filepath.Join(dir, "input.pdf")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return "", fmt.Errorf("write input: %w", err)
	}

	// -r 300: 300 DPI, a reasonable OCR-quality/speed tradeoff for a typical
	// scanned document page. Poppler names output pages <prefix>-N.png (or
	// zero-padded to the document's own page count, e.g. -01/-02 for a
	// 10+ page document) — consistent padding within one run, so a plain
	// lexicographic sort orders them correctly.
	prefix := filepath.Join(dir, "page")
	// -scale-to fits the long side of every page to a fixed number of pixels
	// instead of a resolution: a page declared a few metres wide would otherwise
	// become gigapixels and take the container's memory. 3500 px is 300 dpi on A4.
	// -l stops after maxOCRPages+1 pages, enough to tell a document over the limit.
	cmd, cancel := subproc.Command(ctx, rasterizeTimeout, pdftoppmBin,
		"-scale-to", "3500", "-f", "1", "-l", strconv.Itoa(maxOCRPages+1), "-png", in, prefix)
	defer cancel()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := subproc.Run(cmd, subproc.MemoryLimit); err != nil {
		return "", fmt.Errorf("pdftoppm: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}

	pages, err := filepath.Glob(prefix + "-*.png")
	if err != nil {
		return "", fmt.Errorf("list rasterized pages: %w", err)
	}
	sort.Strings(pages)
	if len(pages) > maxOCRPages {
		return "", fmt.Errorf("%w: scanned PDF with more than %d pages (OCR limit)", ErrUnsupported, maxOCRPages)
	}

	// One budget for the whole document, not only per page.
	ctx, cancelOCR := context.WithTimeout(ctx, ocrTotalTimeout)
	defer cancelOCR()

	var b strings.Builder
	for i, page := range pages {
		text, err := runTesseract(ctx, tesseractBin, page)
		if err != nil {
			return "", fmt.Errorf("ocr page %d: %w", i+1, err)
		}
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(text)
	}
	return b.String(), nil
}
