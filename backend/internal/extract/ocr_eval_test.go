package extract

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOCREval runs the scan pipeline over a directory of test pages and writes what
// it read next to them (<name>.go.txt, with the confidence in the first line). Only
// with KS_OCR_EVAL_DIR set, in an environment with tesseract and pdftoppm — a tool
// for comparing recognition settings, not part of the normal test run.
func TestOCREval(t *testing.T) {
	dir := os.Getenv("KS_OCR_EVAL_DIR")
	if dir == "" {
		t.Skip("KS_OCR_EVAL_DIR not set")
	}
	e := New("tesseract", "pdftoppm")
	files, _ := filepath.Glob(filepath.Join(dir, "*.*"))
	for _, f := range files {
		ct := map[string]string{".jpg": "image/jpeg", ".png": "image/png", ".pdf": "application/pdf"}[filepath.Ext(f)]
		if ct == "" || strings.Contains(f, ".go.") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		pages, err := e.ScanPages(context.Background(), ct, data, nil)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		var b strings.Builder
		for _, p := range pages {
			fmt.Fprintf(&b, "%.1f\n%s\n", p.Confidence, p.Text)
		}
		out := strings.TrimSuffix(f, filepath.Ext(f)) + ".go.txt"
		if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
