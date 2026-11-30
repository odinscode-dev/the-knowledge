package scanimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFormulaEval writes FixFormulas' result next to every <name>.go.txt in
// KS_OCR_EVAL_DIR (from extract's TestOCREval), for comparing with the truth. Only
// with the variable set.
func TestFormulaEval(t *testing.T) {
	dir := os.Getenv("KS_OCR_EVAL_DIR")
	if dir == "" {
		t.Skip("KS_OCR_EVAL_DIR not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.go.txt"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out := strings.TrimSuffix(f, ".go.txt") + ".fixed.txt"
		if err := os.WriteFile(out, []byte(FixFormulas(string(b))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
