package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/giraffesyo/pdf"
)

// pdfText extracts plain text from a born-digital PDF using giraffesyo/pdf
// (MIT, pure Go, no external dependencies) — chosen after verifying its
// output against a real multi-column academic paper and our own generated
// contract, both with correct reading order and umlauts intact. Scanned pages
// (images with no embedded text) yield no text here; OCR is a separate
// step (scannedPDFText).
func pdfText(ctx context.Context, data []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, pdfParseTimeout)
	defer cancel()
	doc, err := pdf.Extract(ctx, bytes.NewReader(data), int64(len(data)))
	if errors.Is(err, pdf.ErrPasswordRequired) {
		// A password-protected PDF is a format we support in principle, just
		// not this particular file without its password — same bucket as an
		// unsupported format: the file is still stored, just not indexed.
		return "", fmt.Errorf("%w: password-protected PDF", ErrUnsupported)
	}
	if err != nil {
		// A file that claims to be a PDF but doesn't parse as one — same
		// bucket as text that isn't valid UTF-8: the format claim was wrong.
		return "", fmt.Errorf("%w: %v", ErrNotText, err)
	}
	return doc.Text(), nil
}

// pdfParseTimeout bounds parsing one PDF; the parser is handed the request's
// context too, so a caller that goes away stops it.
const pdfParseTimeout = 2 * time.Minute
