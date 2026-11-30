package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/giraffesyo/pdf"

	"github.com/odinscode-dev/the-knowledge/internal/subproc"
)

// Page-by-page reading for the scan import: every page of a scanned PDF or a
// photo becomes an image to show and a text with how sure the recognition was. A PDF
// page that already carries text (Adobe Scan and most scanner apps add an OCR layer)
// keeps that text; only pages without one are recognized here.

// ScanPage is one page: its picture (JPEG) for display, its text, and where the text
// came from. Confidence is tesseract's mean word confidence (0–100) for recognized
// pages, -1 for text taken from the PDF.
type ScanPage struct {
	Image      []byte
	Text       string
	FromPDF    bool
	Confidence float64
}

// MaxScanPages bounds one file of the scan import.
const MaxScanPages = maxOCRPages

// ErrOCRDisabled means tesseract or pdftoppm is not configured.
var ErrOCRDisabled = errors.New("text recognition is not configured on this server")

// minLayerLetters: a PDF page with fewer letters in its text layer is treated as a
// scan without text (a page number or a stray mark is not a text layer).
const minLayerLetters = 40

// ScanPages reads a PDF or an image page by page. progress, when not nil, is called
// after each page with its number and the page count.
func (e *Extractor) ScanPages(ctx context.Context, contentType string, data []byte, progress func(done, total int)) ([]ScanPage, error) {
	if e.tesseractBin == "" {
		return nil, ErrOCRDisabled
	}
	media := mediaType(contentType)
	if media == "application/pdf" {
		if e.pdftoppmBin == "" {
			return nil, ErrOCRDisabled
		}
		return e.scanPDF(ctx, data, progress)
	}
	ext, ok := imageExtensions[media]
	if !ok {
		return nil, fmt.Errorf("%w: %s (PDF, JPEG, PNG, TIFF, BMP or WebP)", ErrUnsupported, media)
	}
	dir, err := os.MkdirTemp("", "scanimg-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// Phones often store a photo sideways and only note the turn in EXIF, which
	// tesseract ignores.
	if media == "image/jpeg" {
		if up := uprightJPEG(data); up != nil {
			data = up
		}
	}
	in := filepath.Join(dir, "input"+ext)
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}
	text, conf, err := e.recognize(ctx, in, data, dir)
	if err != nil {
		return nil, err
	}
	img := data
	if media != "image/jpeg" && media != "image/png" {
		// Browsers show JPEG and PNG everywhere; others are shown as recognized
		// text only (the original stays attached).
		img = nil
	}
	if progress != nil {
		progress(1, 1)
	}
	return []ScanPage{{Image: img, Text: text, Confidence: conf}}, nil
}

func (e *Extractor) scanPDF(ctx context.Context, data []byte, progress func(done, total int)) ([]ScanPage, error) {
	pctx, cancel := context.WithTimeout(ctx, pdfParseTimeout)
	doc, err := pdf.Extract(pctx, bytes.NewReader(data), int64(len(data)))
	cancel()
	if errors.Is(err, pdf.ErrPasswordRequired) {
		return nil, fmt.Errorf("%w: password-protected PDF", ErrUnsupported)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotText, err)
	}
	if doc.PageCount > MaxScanPages {
		return nil, fmt.Errorf("%w: more than %d pages in one file", ErrUnsupported, MaxScanPages)
	}

	dir, err := os.MkdirTemp("", "scanpdf-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "input.pdf")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}
	// Display pictures: 1600 px on the long side is sharp enough to read a page.
	views, err := e.rasterize(ctx, in, filepath.Join(dir, "view"), "1600", "-jpeg", "-jpegopt", "quality=80")
	if err != nil {
		return nil, err
	}

	ctx, cancelOCR := context.WithTimeout(ctx, ocrTotalTimeout)
	defer cancelOCR()
	out := make([]ScanPage, len(views))
	for i, view := range views {
		img, err := os.ReadFile(view)
		if err != nil {
			return nil, err
		}
		out[i].Image = img
		layer := ""
		if i < len(doc.Pages) {
			layer = strings.ReplaceAll(doc.Pages[i].Text(), "\x00", "")
		}
		if letters(layer) >= minLayerLetters {
			out[i].Text, out[i].FromPDF, out[i].Confidence = layer, true, -1
		} else {
			// Recognize at 300 dpi on A4 (3500 px), one page at a time.
			n := strconv.Itoa(i + 1)
			hi, err := e.rasterize(ctx, in, filepath.Join(dir, "ocr"+n), "3500", "-f", n, "-l", n, "-png")
			if err != nil {
				return nil, err
			}
			if len(hi) == 1 {
				var page []byte
				page, err = os.ReadFile(hi[0])
				if err == nil {
					out[i].Text, out[i].Confidence, err = e.recognize(ctx, hi[0], page, dir)
				}
				_ = os.Remove(hi[0])
				if err != nil {
					return nil, fmt.Errorf("ocr page %d: %w", i+1, err)
				}
			}
		}
		if progress != nil {
			progress(i+1, len(views))
		}
	}
	return out, nil
}

// recognize reads one page picture (on disk at path, data its bytes). A result that
// is uncertain, or whose lines are torn into fragments (uneven light makes tesseract
// see false columns and read a line in pieces, with high confidence all the same),
// is tried again on the thresholded picture; the better of the two is kept.
func (e *Extractor) recognize(ctx context.Context, path string, data []byte, dir string) (string, float64, error) {
	text, conf, err := ocrWithConfidence(ctx, e.tesseractBin, path, dir)
	if err != nil || (conf >= retryBelow && wordsPerLine(text) >= fragmentedBelow) {
		return text, conf, err
	}
	bw := thresholdPNG(data)
	if bw == nil {
		return text, conf, nil
	}
	alt := filepath.Join(dir, "threshold.png")
	if err := os.WriteFile(alt, bw, 0o600); err != nil {
		return text, conf, nil
	}
	defer os.Remove(alt)
	t2, c2, err := ocrWithConfidence(ctx, e.tesseractBin, alt, dir)
	if err != nil {
		return text, conf, nil
	}
	if better(t2, c2, text, conf) {
		return t2, c2, nil
	}
	return text, conf, nil
}

// fragmentedBelow: fewer words per line than this on average suggests a page read
// in pieces (a printed page has seven or more).
const fragmentedBelow = 6

func wordsPerLine(text string) float64 {
	lines, words := 0, 0
	for _, l := range strings.Split(text, "\n") {
		if n := len(strings.Fields(l)); n > 0 {
			lines++
			words += n
		}
	}
	if lines == 0 {
		return 0
	}
	return float64(words) / float64(lines)
}

// better says whether the second reading beats the first: clearly more confident, or
// as confident and clearly more connected.
func better(t2 string, c2 float64, t1 string, c1 float64) bool {
	if c2 > c1+5 {
		return true
	}
	return c2 >= c1-5 && wordsPerLine(t2) >= wordsPerLine(t1)+1.5
}

// rasterize runs pdftoppm with the long side scaled to scale pixels and returns the
// written files in page order.
func (e *Extractor) rasterize(ctx context.Context, in, prefix, scale string, args ...string) ([]string, error) {
	all := append([]string{"-scale-to", scale}, args...)
	if !containsArg(args, "-f") {
		all = append(all, "-f", "1", "-l", strconv.Itoa(MaxScanPages))
	}
	all = append(all, in, prefix)
	cmd, cancel := subproc.Command(ctx, rasterizeTimeout, e.pdftoppmBin, all...)
	defer cancel()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := subproc.Run(cmd, subproc.MemoryLimit); err != nil {
		return nil, fmt.Errorf("pdftoppm: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	files, err := filepath.Glob(prefix + "-*")
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return pageNumber(files[i]) < pageNumber(files[j]) })
	return files, nil
}

func containsArg(args []string, a string) bool {
	for _, x := range args {
		if x == a {
			return true
		}
	}
	return false
}

// pageNumber reads N out of "<prefix>-N.ext" (pdftoppm pads N per run, but two runs
// may pad differently, so compare numbers, not strings).
func pageNumber(path string) int {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	i := strings.LastIndexByte(base, '-')
	n, _ := strconv.Atoi(base[i+1:])
	return n
}

func letters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// ocrWithConfidence recognizes one image and returns its text and the mean
// confidence of the recognized words (0 when there are none).
func ocrWithConfidence(ctx context.Context, tesseractBin, imagePath, dir string) (string, float64, error) {
	base := filepath.Join(dir, "ocr-out")
	cmd, cancel := subproc.Command(ctx, ocrTimeout, tesseractBin, imagePath, base, "-l", ocrLangs, "--psm", "3", "txt", "tsv")
	defer cancel()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := subproc.Run(cmd, subproc.MemoryLimit); err != nil {
		return "", 0, fmt.Errorf("tesseract: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	defer os.Remove(base + ".txt")
	defer os.Remove(base + ".tsv")
	text, err := os.ReadFile(base + ".txt")
	if err != nil {
		return "", 0, err
	}
	tsv, err := os.ReadFile(base + ".tsv")
	if err != nil {
		return "", 0, err
	}
	return string(bytes.ReplaceAll(text, []byte{0}, nil)), meanConfidence(string(tsv)), nil
}

// meanConfidence averages the word confidences of a tesseract TSV (level 5 rows
// with text); -1 entries are layout rows, not words.
func meanConfidence(tsv string) float64 {
	var sum float64
	n := 0
	for _, line := range strings.Split(tsv, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 12 || f[0] != "5" || strings.TrimSpace(f[11]) == "" {
			continue
		}
		c, err := strconv.ParseFloat(f[10], 64)
		if err != nil || c < 0 {
			continue
		}
		sum += c
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}
