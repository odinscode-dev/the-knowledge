package convert

import (
	"context"
	"os"
	"testing"
)

// findOffice2PDF locates a usable office2pdf binary for the test: the
// KS_OFFICE2PDF_BIN env var (matching the server's own config knob) or, when
// unset, the path the Dockerfile installs it at. The binary is not vendored
// into the repo (it's a 20+ MB download — see the Dockerfile's office2pdf
// stage), so a machine without it skips rather than fails.
func findOffice2PDF(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv("KS_OFFICE2PDF_BIN"); bin != "" {
		if _, err := os.Stat(bin); err == nil {
			return bin
		}
	}
	const dockerPath = "/usr/local/bin/office2pdf"
	if _, err := os.Stat(dockerPath); err == nil {
		return dockerPath
	}
	t.Skip("office2pdf binary not found (set KS_OFFICE2PDF_BIN) — skipping conversion test")
	return ""
}

func TestToPDF_DOCX(t *testing.T) {
	bin := findOffice2PDF(t)
	data, err := os.ReadFile("../extract/testdata/sample.docx")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}

	pdf, err := New(bin).ToPDF(context.Background(), "application/vnd.openxmlformats-officedocument.wordprocessingml.document", data)
	if err != nil {
		t.Fatalf("ToPDF: %v", err)
	}
	if len(pdf) < 4 || string(pdf[:4]) != "%PDF" {
		t.Fatalf("output does not start with a PDF header: %q", pdf[:min(len(pdf), 20)])
	}
}

func TestToPDF_XLSX(t *testing.T) {
	bin := findOffice2PDF(t)
	data, err := os.ReadFile("../extract/testdata/sample.xlsx")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}

	pdf, err := New(bin).ToPDF(context.Background(), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", data)
	if err != nil {
		t.Fatalf("ToPDF: %v", err)
	}
	if len(pdf) < 4 || string(pdf[:4]) != "%PDF" {
		t.Fatalf("output does not start with a PDF header")
	}
}

func TestToPDF_PPTX(t *testing.T) {
	bin := findOffice2PDF(t)
	data, err := os.ReadFile("../extract/testdata/sample.pptx")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}

	pdf, err := New(bin).ToPDF(context.Background(), "application/vnd.openxmlformats-officedocument.presentationml.presentation", data)
	if err != nil {
		t.Fatalf("ToPDF: %v", err)
	}
	if len(pdf) < 4 || string(pdf[:4]) != "%PDF" {
		t.Fatalf("output does not start with a PDF header")
	}
}

func TestSupports(t *testing.T) {
	cases := map[string]bool{
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   true,
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         true,
		"application/vnd.openxmlformats-officedocument.presentationml.presentation": true,
		"application/pdf": false,
		"text/plain":      false,
	}
	for ct, want := range cases {
		if got := Supports(ct); got != want {
			t.Errorf("Supports(%q) = %v, want %v", ct, got, want)
		}
	}
}

func TestToPDF_Unsupported(t *testing.T) {
	bin := findOffice2PDF(t)
	_, err := New(bin).ToPDF(context.Background(), "application/pdf", []byte("whatever"))
	if err == nil {
		t.Fatal("expected ErrUnsupported for a PDF (nothing to convert)")
	}
}
