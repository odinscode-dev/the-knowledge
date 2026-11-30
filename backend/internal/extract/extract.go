// Package extract turns an uploaded file's bytes into plain text for chunking
// and embedding. Handles UTF-8 text/Markdown, PDF (internal/extract/pdf.go),
// DOCX/XLSX/PPTX (internal/extract/ooxml.go), standalone scanned images
// (internal/extract/ocr.go) and a fully-scanned PDF — one with no embedded
// text layer at all — by rasterizing every page (Poppler's pdftoppm,
// internal/extract/pdf_ocr.go) and OCRing each. A PDF that mixes real text
// pages with scanned image pages is a known, accepted limitation: any
// embedded text at all is trusted as the whole document, not merged with
// OCR. Genuinely unrecognized content types return ErrUnsupported so the
// caller can answer clearly instead of indexing garbage.
package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ErrUnsupported means the content type cannot be extracted at all (a format
// with no parser here yet), or — for a format that IS supported in general —
// this particular file can't be (e.g. a password-protected PDF).
var ErrUnsupported = errors.New("unsupported content type for extraction")

// ErrNotText means the bytes don't parse as the format the content type
// claims: not valid UTF-8 for a text/* upload, not a readable ZIP/XML for a
// DOCX/XLSX/PPTX upload, not a parseable PDF for a PDF upload.
var ErrNotText = errors.New("content is not valid UTF-8 text")

const (
	mediaPDF  = "application/pdf"
	mediaDOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	mediaXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	mediaPPTX = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

// Extractor extracts text, carrying the OCR dependencies (a tesseract and a
// pdftoppm binary path) that the pure-text/PDF/OOXML extraction below does
// not need.
type Extractor struct {
	tesseractBin string
	pdftoppmBin  string
}

// New builds an Extractor. tesseractBin (internal/extract/ocr.go) OCRs
// standalone scanned images; pdftoppmBin (internal/extract/pdf_ocr.go)
// additionally rasterizes a fully-scanned PDF's pages so they can be OCRed
// too. Either empty disables just that path — an image, or a scanned PDF,
// then behaves exactly as before OCR existed: stored, but ErrUnsupported
// (not indexed) — rather than failing to start. pdftoppmBin without
// tesseractBin is pointless (rasterizing a page nobody then OCRs) and is
// treated as OCR-disabled too.
func New(tesseractBin, pdftoppmBin string) *Extractor {
	return &Extractor{tesseractBin: tesseractBin, pdftoppmBin: pdftoppmBin}
}

// Text extracts plain text from data given its MIME content type. A content
// type may include parameters (e.g. "text/plain; charset=utf-8"); only the
// media type is inspected. An empty content type is treated as text (best
// effort) and validated as UTF-8.
func (e *Extractor) Text(ctx context.Context, contentType string, data []byte) (string, error) {
	text, err := e.extract(ctx, contentType, data)
	// A NUL cannot be stored in PostgreSQL text. Broken PDF fonts and office files produce
	// some; they carry no meaning, so they are dropped.
	return strings.ReplaceAll(text, "\x00", ""), err
}

func (e *Extractor) extract(ctx context.Context, contentType string, data []byte) (string, error) {
	media := mediaType(contentType)

	switch {
	case media == "" || media == "text/plain" || media == "text/markdown" || strings.HasPrefix(media, "text/"):
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 { // a NUL: a binary file under a text name
			return "", ErrNotText
		}
		return string(data), nil
	case media == mediaPDF:
		text, err := pdfText(ctx, data)
		if err != nil || strings.TrimSpace(text) != "" {
			return text, err
		}
		// No embedded text at all — likely a fully-scanned PDF. Fall back to
		// rasterize-then-OCR if configured; otherwise the same ErrUnsupported
		// a scanned image gets without OCR configured.
		if e.tesseractBin == "" || e.pdftoppmBin == "" {
			return "", fmt.Errorf("%w: %s with no text layer (OCR not configured)", ErrUnsupported, media)
		}
		return scannedPDFText(ctx, e.tesseractBin, e.pdftoppmBin, data)
	case media == mediaDOCX:
		return docxText(data)
	case media == mediaXLSX:
		return xlsxText(data)
	case media == mediaPPTX:
		return pptxText(data)
	case imageExtensions[media] != "":
		if e.tesseractBin == "" {
			return "", fmt.Errorf("%w: %s (OCR not configured)", ErrUnsupported, media)
		}
		return ocrText(ctx, e.tesseractBin, media, data)
	default:
		return "", fmt.Errorf("%w: %s", ErrUnsupported, media)
	}
}

// ReindexCandidateTypes returns every content type a reindex sweep should
// consider: OCR's own image types, plus PDF — a PDF can now yield text it
// couldn't before (a fully-scanned PDF falling back to rasterize-then-OCR),
// exactly like an image can. A caller doing such a sweep (a document stored
// with 0 chunks, from before this existed) uses this instead of hardcoding
// "application/pdf" a second time next to SupportedImages().
func ReindexCandidateTypes() []string {
	return append(SupportedImages(), mediaPDF)
}

func mediaType(contentType string) string {
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	return strings.ToLower(strings.TrimSpace(contentType))
}
