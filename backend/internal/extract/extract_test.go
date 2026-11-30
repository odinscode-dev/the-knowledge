package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// noOCR is used by every test below that doesn't care about OCR — an empty
// tesseractBin only disables the image branch, nothing else.
var noOCR = New("", "")

func TestTextPlain(t *testing.T) {
	got, err := noOCR.Text(context.Background(), "text/plain", []byte("hallo welt"))
	if err != nil || got != "hallo welt" {
		t.Fatalf("text/plain: got %q, err %v", got, err)
	}
}

func TestTextWithCharsetParam(t *testing.T) {
	got, err := noOCR.Text(context.Background(), "text/plain; charset=utf-8", []byte("äöü"))
	if err != nil || got != "äöü" {
		t.Fatalf("charset param: got %q, err %v", got, err)
	}
}

func TestTextEmptyContentTypeTreatedAsText(t *testing.T) {
	if _, err := noOCR.Text(context.Background(), "", []byte("plain")); err != nil {
		t.Fatalf("empty content type should be text, got %v", err)
	}
}

func TestTextMarkdown(t *testing.T) {
	if _, err := noOCR.Text(context.Background(), "text/markdown", []byte("# Titel")); err != nil {
		t.Fatalf("markdown: %v", err)
	}
}

func TestTextUnsupported(t *testing.T) {
	// A format with no extractor at all is ErrUnsupported. PDF/DOCX/XLSX/PPTX
	// moved out of this bucket once their own extractors landed, and
	// image/png moved out of it once an Extractor is given a tesseractBin —
	// see TestText_PDF/_DOCX/_XLSX/_PPTX/_Image below.
	_, err := noOCR.Text(context.Background(), "application/x-made-up", []byte("whatever"))
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("made-up type: want ErrUnsupported, got %v", err)
	}
}

func TestTextImageWithoutTesseractConfigured(t *testing.T) {
	// Without a tesseractBin, an image is stored (by the caller) but not
	// indexed — same ErrUnsupported outcome as before OCR existed, not a
	// crash or a silent empty result.
	_, err := noOCR.Text(context.Background(), "image/png", []byte("\x89PNG"))
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("image/png without OCR configured: want ErrUnsupported, got %v", err)
	}
}

func TestTextInvalidUTF8(t *testing.T) {
	_, err := noOCR.Text(context.Background(), "text/plain", []byte{0xff, 0xfe, 0xfd})
	if !errors.Is(err, ErrNotText) {
		t.Fatalf("invalid utf8: want ErrNotText, got %v", err)
	}
}

// testdata/sample.{docx,xlsx,pptx,pdf} are representative documents (a
// contract-style DOCX with a header/footer/table, a budget-style XLSX with
// formatting, a multi-slide PPTX, and the DOCX rendered to PDF) — the same
// fixtures used to evaluate office2pdf's conversion fidelity, reused
// here so extraction is checked against real structure, not a trivial file.

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read testdata/%s: %v", name, err)
	}
	return data
}

func requireContains(t *testing.T, text, substr string) {
	t.Helper()
	if !strings.Contains(text, substr) {
		t.Errorf("extracted text missing %q\ngot: %s", substr, text)
	}
}

func TestText_DOCX(t *testing.T) {
	data := readTestdata(t, "sample.docx")
	text, err := noOCR.Text(context.Background(), mediaDOCX, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Dienstleistungsvertrag Nr. 2026-0091")
	requireContains(t, text, "Muster Wartungsdienste GmbH")
	// Table cells must come through too, not just body paragraphs.
	requireContains(t, text, "Klimaanlagen-Inspektion")
	requireContains(t, text, "quartalsweise")
	// Header and footer.
	requireContains(t, text, "growdog GmbH")
	requireContains(t, text, "Vertraulich, nur für interne Verwendung")
}

// buildMinimalZip zips just the named parts — enough for the OOXML parsers,
// which only ever look for specific part names and never validate
// [Content_Types].xml or _rels against a real Office installation. Used
// where a real Office-authored fixture isn't available/needed: this
// exercises our own OOXML parser against the file format's documented shape
// (ECMA-376/OPC), not against a specific application's real-world quirks —
// that job belongs to the testdata/sample.* fixtures above.
func buildMinimalZip(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// footnotes/endnotes were silently dropped
// entirely — the exact kind of detail/exception/citation a compliance search
// needs — and comments were never a considered decision either way.
func TestText_DOCX_FootnotesEndnotesAppended(t *testing.T) {
	data := buildMinimalZip(t, map[string]string{
		"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>Hauptsatz mit einer Ausnahme.</w:t></w:r>
      <w:r><w:footnoteReference w:id="1"/></w:r></w:p>
  </w:body>
</w:document>`,
		"word/footnotes.xml": `<?xml version="1.0" encoding="UTF-8"?>
<w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:footnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:footnote>
  <w:footnote w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:footnote>
  <w:footnote w:id="1"><w:p><w:r><w:t>Ausnahme gilt nur für Bestandskunden vor 2020.</w:t></w:r></w:p></w:footnote>
</w:footnotes>`,
		"word/endnotes.xml": `<?xml version="1.0" encoding="UTF-8"?>
<w:endnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:endnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:endnote>
  <w:endnote w:id="1"><w:p><w:r><w:t>Quelle: interne Revision 2026.</w:t></w:r></w:p></w:endnote>
</w:endnotes>`,
		"word/comments.xml": `<?xml version="1.0" encoding="UTF-8"?>
<w:comments xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:comment w:id="1" w:author="Reviewer"><w:p><w:r><w:t>Bitte prüfen ob das noch aktuell ist.</w:t></w:r></w:p></w:comment>
</w:comments>`,
	})

	text, err := noOCR.Text(context.Background(), mediaDOCX, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Hauptsatz mit einer Ausnahme.")
	requireContains(t, text, "Ausnahme gilt nur für Bestandskunden vor 2020.")
	requireContains(t, text, "Quelle: interne Revision 2026.")
	if strings.Contains(text, "Bitte prüfen ob das noch aktuell ist.") {
		t.Fatalf("comments must NOT be extracted (deliberate decision, see docxText's doc comment): %s", text)
	}
	// The separator/continuationSeparator wrappers Word inserts into every
	// document (real content or not) must never surface as fake notes.
	if strings.Contains(text, "Footnote -1") || strings.Contains(text, "Footnote 0") {
		t.Fatalf("separator/continuationSeparator footnotes must be skipped: %s", text)
	}
	if strings.Contains(text, "Endnote -1") {
		t.Fatalf("separator endnote must be skipped: %s", text)
	}
	requireContains(t, text, "--- Footnotes ---")
	requireContains(t, text, "--- Endnotes ---")
	requireContains(t, text, "[Footnote 1]")
	requireContains(t, text, "[Endnote 1]")
}

func TestText_DOCX_NoFootnotesOrEndnotesIsNotAnError(t *testing.T) {
	data := buildMinimalZip(t, map[string]string{
		"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body><w:p><w:r><w:t>Kein Fußnotenteil in diesem Dokument.</w:t></w:r></w:p></w:body>
</w:document>`,
	})
	text, err := noOCR.Text(context.Background(), mediaDOCX, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Kein Fußnotenteil in diesem Dokument.")
	if strings.Contains(text, "---") {
		t.Fatalf("no Footnotes/Endnotes heading should appear when neither part exists: %s", text)
	}
}

func TestText_XLSX(t *testing.T) {
	data := readTestdata(t, "sample.xlsx")
	text, err := noOCR.Text(context.Background(), mediaXLSX, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Kategorie")
	requireContains(t, text, "Serverraum-Wartung")
	requireContains(t, text, "Embedding-Infrastruktur")
	requireContains(t, text, "2400")
	// The one sheet in this fixture is named "Budget 2026" in Excel, not just
	// numbered.
	requireContains(t, text, "=== Sheet: Budget 2026 ===")
}

// sheet names were never read at all, and sheets
// were iterated by sheetN.xml file order — which Excel assigns once and
// never updates when a person renames or reorders tabs, so it is NOT the
// same as display order. This fixture deliberately mismatches the two: the
// FIRST sheet by display order ("Zusammenfassung", rId1) lives in the file
// sheet2.xml, and the SECOND display sheet ("Archiv", hidden, rId2) lives in
// sheet1.xml — plus one relationship given as a package-absolute Target
// ("/xl/...", as sample.xlsx's own real writer emits) and one as the more
// common xl/-relative form, to cover both.
func TestText_XLSX_SheetNamesDisplayOrderAndHidden(t *testing.T) {
	data := buildMinimalZip(t, map[string]string{
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheets>
    <sheet xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" name="Zusammenfassung" sheetId="1" r:id="rId1"/>
    <sheet xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" name="Archiv" sheetId="2" state="hidden" r:id="rId2"/>
  </sheets>
</workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet2.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet1.xml"/>
</Relationships>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData><row><c t="inlineStr"><is><t>AltDaten-2024-Marker</t></is></c></row></sheetData>
</worksheet>`,
		"xl/worksheets/sheet2.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData><row><c t="inlineStr"><is><t>GesamtSumme-Marker</t></is></c></row></sheetData>
</worksheet>`,
	})

	text, err := noOCR.Text(context.Background(), mediaXLSX, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "=== Sheet: Zusammenfassung ===")
	requireContains(t, text, "=== Sheet: Archiv (hidden) ===")
	requireContains(t, text, "GesamtSumme-Marker")
	requireContains(t, text, "AltDaten-2024-Marker")

	summaryAt := strings.Index(text, "Zusammenfassung")
	archiveAt := strings.Index(text, "Archiv")
	if summaryAt == -1 || archiveAt == -1 || summaryAt > archiveAt {
		t.Fatalf("want Zusammenfassung (rId1, display order 1) before Archiv (rId2), got: %s", text)
	}
}

// A workbook.xml/rels-less file (missing or unreadable) falls back to the
// older file-order/no-names behavior instead of failing outright — a
// malformed-but-recoverable file should keep extracting, just without names.
func TestText_XLSX_FallsBackWithoutWorkbookXML(t *testing.T) {
	data := buildMinimalZip(t, map[string]string{
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData><row><c t="inlineStr"><is><t>Fallback-Marker</t></is></c></row></sheetData>
</worksheet>`,
	})
	text, err := noOCR.Text(context.Background(), mediaXLSX, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Fallback-Marker")
	if strings.Contains(text, "=== Sheet:") {
		t.Fatalf("no sheet heading expected without workbook.xml: %s", text)
	}
}

func TestText_PPTX(t *testing.T) {
	data := readTestdata(t, "sample.pptx")
	text, err := noOCR.Text(context.Background(), mediaPPTX, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Serverraum-Ausbau Q4 2026")
	requireContains(t, text, "Hybride Suche verifiziert")
	requireContains(t, text, "Nächste Schritte")
	requireContains(t, text, "Konvertierungsdienst")
}

func TestText_PDF(t *testing.T) {
	data := readTestdata(t, "sample.pdf")
	text, err := noOCR.Text(context.Background(), mediaPDF, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Dienstleistungsvertrag Nr. 2026-0091")
	requireContains(t, text, "Klimaanlagen-Inspektion")
	// Reading order across the table's three columns must stay sane —
	// "Intervall" (last column, header row) must not be interleaved mid-word.
	requireContains(t, text, "Position Leistung Intervall")
}

func TestText_PDF_Malformed(t *testing.T) {
	_, err := noOCR.Text(context.Background(), mediaPDF, []byte("not a pdf"))
	if err == nil {
		t.Fatal("expected an error for a non-PDF claiming to be one")
	}
}

func TestText_DOCX_Malformed(t *testing.T) {
	_, err := noOCR.Text(context.Background(), mediaDOCX, []byte("not a zip"))
	if err == nil {
		t.Fatal("expected an error for a non-ZIP claiming to be DOCX")
	}
}

// findTesseract locates a usable tesseract binary for OCR tests: the
// KS_TESSERACT_BIN env var (matching the server's own config knob) or,
// failing that, whatever "tesseract" resolves to on PATH. Not every dev
// machine or CI runner has it (or the deu/eng language packs) installed, so a
// machine without it skips rather than fails — same pattern as
// internal/convert's findOffice2PDF for office2pdf.
func findTesseract(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv("KS_TESSERACT_BIN"); bin != "" {
		if _, err := os.Stat(bin); err == nil {
			return bin
		}
	}
	if bin, err := exec.LookPath("tesseract"); err == nil {
		return bin
	}
	t.Skip("tesseract binary not found (set KS_TESSERACT_BIN) — skipping OCR test")
	return ""
}

func TestText_Image_OCR(t *testing.T) {
	bin := findTesseract(t)
	data := readTestdata(t, "sample_scan.png")

	text, err := New(bin, "").Text(context.Background(), "image/png", data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Wartungsprotokoll Serverraum")
	requireContains(t, text, "15.03.2026")
}

func TestText_Image_NoText(t *testing.T) {
	bin := findTesseract(t)
	// A blank image has nothing to recognize — that's a valid empty result,
	// not an error (a page with genuinely no text looks the same to OCR as a
	// page it failed to read, and we can't tell those apart from here).
	text, err := New(bin, "").Text(context.Background(), "image/png", blankPNG(t))
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	if strings.TrimSpace(text) != "" {
		t.Fatalf("expected no text from a blank image, got %q", text)
	}
}

// findPdftoppm locates a usable pdftoppm binary (Poppler) for scanned-PDF OCR
// tests, same pattern as findTesseract.
func findPdftoppm(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv("KS_PDFTOPPM_BIN"); bin != "" {
		if _, err := os.Stat(bin); err == nil {
			return bin
		}
	}
	if bin, err := exec.LookPath("pdftoppm"); err == nil {
		return bin
	}
	t.Skip("pdftoppm binary not found (set KS_PDFTOPPM_BIN) — skipping scanned-PDF OCR test")
	return ""
}

func TestText_ScannedPDF_OCR(t *testing.T) {
	tesseractBin := findTesseract(t)
	pdftoppmBin := findPdftoppm(t)
	// testdata/scanned_sample.pdf wraps sample_scan.png as a PDF page with no
	// text layer at all (built with `magick sample_scan.png -density 150
	// scanned_sample.pdf`) — a stand-in for a real scanned document.
	data := readTestdata(t, "scanned_sample.pdf")

	text, err := New(tesseractBin, pdftoppmBin).Text(context.Background(), mediaPDF, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Wartungsprotokoll Serverraum")
	requireContains(t, text, "15.03.2026")
}

func TestText_PDF_WithTextLayer_SkipsOCR(t *testing.T) {
	// sample.pdf has a real text layer — even with OCR fully configured, it
	// must come back via pdfText, not through pdftoppm/tesseract at all (a
	// PDF with any embedded text is trusted as-is, see Text's doc comment).
	tesseractBin := findTesseract(t)
	pdftoppmBin := findPdftoppm(t)
	data := readTestdata(t, "sample.pdf")

	text, err := New(tesseractBin, pdftoppmBin).Text(context.Background(), mediaPDF, data)
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	requireContains(t, text, "Dienstleistungsvertrag Nr. 2026-0091")
}

func TestText_ScannedPDF_WithoutOCRConfigured(t *testing.T) {
	data := readTestdata(t, "scanned_sample.pdf")
	_, err := noOCR.Text(context.Background(), mediaPDF, data)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("scanned PDF without OCR configured: want ErrUnsupported, got %v", err)
	}
}

// blankPNG renders a plain white 200x100 image on the fly — no testdata file
// needed, since a solid color needs no fixture to describe it.
func blankPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode blank png: %v", err)
	}
	return buf.Bytes()
}

// A NUL cannot be stored in PostgreSQL text: plain text with one is not text, and an extractor's
// output has them dropped.
func TestText_NUL(t *testing.T) {
	e := New("", "")
	if _, err := e.Text(context.Background(), "text/plain", []byte("a\x00b")); !errors.Is(err, ErrNotText) {
		t.Errorf("plain text with a NUL: %v, want ErrNotText", err)
	}
}

// Tab stops in a paragraph's layout are not text; a tab in a run is.
func TestExtractRunText_skipsTabStopDefinitions(t *testing.T) {
	doc := `<w:document xmlns:w="w"><w:body><w:p>` +
		`<w:pPr><w:tabs><w:tab w:val="left" w:pos="720"/><w:tab w:val="left" w:pos="1440"/></w:tabs></w:pPr>` +
		`<w:r><w:t>Name</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>Wert</w:t></w:r>` +
		`</w:p></w:body></w:document>`
	got, err := extractRunText(strings.NewReader(doc), "p")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Name\tWert\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
