package extract

import (
	"bytes"
	"context"
	"fmt"
	"github.com/odinscode-dev/the-knowledge/internal/subproc"
	"os"
	"path/filepath"
	"time"
)

// ocrLangs are the tessdata language codes loaded for every OCR call.
// Recognition needs German
// AND English; both packs must be installed wherever tesseractBin runs, or
// the call below fails outright with a clear error rather than silently
// recognizing less than it should.
const ocrLangs = "deu+eng"

// imageExtensions are the image content types OCR accepts, mapped to the file
// extension tesseract needs to see (it has no --format flag, only reads the
// suffix — same constraint as office2pdf, see internal/convert).
var imageExtensions = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/tiff": ".tiff",
	"image/bmp":  ".bmp",
	"image/webp": ".webp",
}

// SupportedImages returns the image content types OCR can process. A caller
// that needs to find documents in that set (e.g. a reindex sweep over
// documents stored before OCR existed) uses this instead of duplicating
// imageExtensions' keys and risking the two lists drifting apart.
func SupportedImages() []string {
	out := make([]string, 0, len(imageExtensions))
	for media := range imageExtensions {
		out = append(out, media)
	}
	return out
}

// ocrText runs tesseract over a single image and returns its recognized text.
// An image with no readable text (blank page, pure noise) is not an error —
// it returns an empty string, same as any other page with nothing to extract.
func ocrText(ctx context.Context, tesseractBin, media string, data []byte) (string, error) {
	ext := imageExtensions[media]

	dir, err := os.MkdirTemp("", "tesseract-*")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)

	in := filepath.Join(dir, "input"+ext)
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return "", fmt.Errorf("write input: %w", err)
	}
	return runTesseract(ctx, tesseractBin, in)
}

// ocrTimeout bounds one image (or one page of a scanned PDF).
const ocrTimeout = 2 * time.Minute

// runTesseract OCRs one image already sitting on disk (a standalone upload's
// temp copy, or one page a PDF was rasterized into) and returns its
// recognized text.
func runTesseract(ctx context.Context, tesseractBin, imagePath string) (string, error) {
	// Output base "-" makes tesseract write the recognized text to stdout
	// instead of <base>.txt; --psm 3 (fully automatic page segmentation, the
	// default) suits a full scanned page or photo rather than a single line
	// or word.
	cmd, cancel := subproc.Command(ctx, ocrTimeout, tesseractBin, imagePath, "-", "-l", ocrLangs, "--psm", "3")
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := subproc.Run(cmd, subproc.MemoryLimit); err != nil {
		return "", fmt.Errorf("tesseract: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	return stdout.String(), nil
}
