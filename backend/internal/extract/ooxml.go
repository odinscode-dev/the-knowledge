package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// OOXML formats (DOCX/XLSX/PPTX) are a ZIP archive of XML parts — no
// LibreOffice, no external tool needed just to read the text back out, so
// this is hand-rolled rather than reaching for a dependency (and its license)
// for something this mechanical. Matching is by XML LOCAL name only (never
// the namespace prefix), because real-world files vary in which prefix they
// declare for the same namespace (w:, ns0:, ...) — the local name is stable.
//
// This extracts plain text for search, not layout; a stored document's exact
// visual formatting is preserved separately as the original file
// (internal/storage) and, for DOCX/XLSX/PPTX, a rendered preview
// (internal/convert) — this package never needs to reproduce it.

var errZipEntryNotFound = errors.New("zip entry not found")

func findZipFile(zr *zip.Reader, name string) (*zip.File, error) {
	for _, f := range zr.File {
		if f.Name == name {
			return f, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", errZipEntryNotFound, name)
}

// openZip wraps a corrupt/non-ZIP upload as ErrNotText: the content type
// claimed OOXML but the bytes are not a readable archive.
func openZip(data []byte) (*zip.Reader, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotText, err)
	}
	if err := checkArchiveSize(zr); err != nil {
		return nil, err
	}
	return zr, nil
}

// docxHeaderFooterPattern matches word/header1.xml, word/footer2.xml, etc. —
// Word stores these as separate parts, only referenced from document.xml by
// relationship id, never inlined into it.
var docxHeaderFooterPattern = regexp.MustCompile(`^word/(?:header|footer)(\d+)\.xml$`)

// docxText reads word/document.xml plus every header/footer part and
// concatenates every <w:t> run, with a newline per paragraph (<w:p>) and a
// tab per explicit <w:tab/>. A confidentiality notice or page-number footer
// is exactly the kind of text a compliance-focused search should find, so
// headers/footers are not skipped just because they sit outside the body.
//
// Footnotes and endnotes (word/footnotes.xml, word/endnotes.xml)
// are appended after the body under a clearly
// labelled heading, each tagged with its own w:id. Not inlined at the
// reference point: a <w:footnoteReference> in the body carries no visible
// text run of its own (only a Word-rendered, auto-numbered marker), so there
// is nothing in the body's own <w:t> stream to splice into — appending,
// clearly marked, is what the ticket's own "or at least clearly labelled"
// fallback describes, and a reader can still match a note to its place in
// the document via the original file (always available — see
// internal/storage) if the exact position matters.
//
// Comments (word/comments.xml) are deliberately NOT extracted: unlike a
// footnote, a comment is a reviewer's discussion/annotation about the
// document, not part of its actual content — the same distinction Word's
// own UI draws (footnotes print, comments don't). Decided here explicitly
// per the ticket's own request, not left unstated: revisit only if a real
// need for reviewer commentary in search turns up.
func docxText(data []byte) (string, error) {
	zr, err := openZip(data)
	if err != nil {
		return "", err
	}
	f, err := findZipFile(zr, "word/document.xml")
	if err != nil {
		return "", fmt.Errorf("%w: no word/document.xml", ErrNotText)
	}
	rc, err := openEntry(f)
	if err != nil {
		return "", fmt.Errorf("open word/document.xml: %w", err)
	}
	body, err := extractRunText(rc, "p")
	rc.Close()
	if err != nil {
		return "", err
	}

	var b strings.Builder
	for _, hf := range orderedZipFiles(zr, docxHeaderFooterPattern) {
		rc, err := openEntry(hf)
		if err != nil {
			return "", fmt.Errorf("open %s: %w", hf.Name, err)
		}
		text, err := extractRunText(rc, "p")
		rc.Close()
		if err != nil {
			return "", fmt.Errorf("parse %s: %w", hf.Name, err)
		}
		b.WriteString(text)
	}
	b.WriteString(body)

	footnotes, err := docxNotesText(zr, "word/footnotes.xml", "footnote", "Footnote")
	if err != nil {
		return "", err
	}
	if footnotes != "" {
		b.WriteString("\n\n--- Footnotes ---\n")
		b.WriteString(footnotes)
	}
	endnotes, err := docxNotesText(zr, "word/endnotes.xml", "endnote", "Endnote")
	if err != nil {
		return "", err
	}
	if endnotes != "" {
		b.WriteString("\n\n--- Endnotes ---\n")
		b.WriteString(endnotes)
	}
	return b.String(), nil
}

// docxNoteSkipTypes are w:type values for a footnote/endnote wrapper that
// carries no real content — the separator line and the "continued on next
// page" marker Word inserts into every document whether or not it has any
// actual notes. Never real knowledge, always skipped.
var docxNoteSkipTypes = map[string]bool{
	"separator":             true,
	"continuationSeparator": true,
	"continuationNotice":    true,
}

// docxNotesText reads partName (word/footnotes.xml or word/endnotes.xml —
// both share the same shape: a sequence of <w:footnote>/<w:endnote> wrappers,
// each with its own w:id, containing ordinary paragraphs). Missing part = no
// footnotes/endnotes in this document at all, not an error. elementLocal is
// the wrapper's local name ("footnote" or "endnote"); label is what each
// entry is tagged with in the output ("Footnote 1", "Endnote 2", ...).
func docxNotesText(zr *zip.Reader, partName, elementLocal, label string) (string, error) {
	f, err := findZipFile(zr, partName)
	if errors.Is(err, errZipEntryNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	rc, err := openEntry(f)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", partName, err)
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var out strings.Builder
	var cur strings.Builder
	inNote, inText, skip, inTabStops := false, false, false, false
	var noteID string

	flush := func() {
		if !inNote || skip {
			return
		}
		text := strings.TrimSpace(cur.String())
		if text != "" {
			fmt.Fprintf(&out, "[%s %s] %s\n", label, noteID, text)
		}
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrNotText, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case elementLocal:
				inNote = true
				cur.Reset()
				noteID = attrValue(t.Attr, "id")
				skip = docxNoteSkipTypes[attrValue(t.Attr, "type")]
			case "t":
				inText = inNote
			case "tabs", "tabLst":
				inTabStops = true
			case "tab":
				if inNote && !inTabStops {
					cur.WriteByte('\t')
				}
			case "br", "cr":
				if inNote {
					cur.WriteByte('\n')
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case elementLocal:
				flush()
				inNote = false
			case "tabs", "tabLst":
				inTabStops = false
			case "t":
				inText = false
			case "p":
				if inNote {
					cur.WriteByte(' ')
				}
			}
		case xml.CharData:
			if inNote && inText {
				cur.Write(t)
			}
		}
	}
	return out.String(), nil
}

// pptxText reads every ppt/slides/slideN.xml, in slide order, and
// concatenates the <a:t> text runs, one slide per paragraph break.
func pptxText(data []byte) (string, error) {
	zr, err := openZip(data)
	if err != nil {
		return "", err
	}
	slides := orderedZipFiles(zr, regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`))
	if len(slides) == 0 {
		return "", fmt.Errorf("%w: no slides found", ErrNotText)
	}
	var b strings.Builder
	for _, f := range slides {
		rc, err := openEntry(f)
		if err != nil {
			return "", fmt.Errorf("open %s: %w", f.Name, err)
		}
		text, err := extractRunText(rc, "p")
		rc.Close()
		if err != nil {
			return "", fmt.Errorf("parse %s: %w", f.Name, err)
		}
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// extractRunText streams XML tokens and collects character data found inside
// any <t> element, regardless of namespace prefix — shared by DOCX (w:t) and
// PPTX (a:t), whose text runs have the same shape. breakOnLocal additionally
// emits a newline at the end of that element (paragraphs: w:p / a:p); a
// <w:tab/> anywhere becomes a literal tab, a <w:br/> or <w:cr/> a newline.
func extractRunText(r io.Reader, breakOnLocal string) (string, error) {
	dec := xml.NewDecoder(r)
	var b strings.Builder
	inText, inTabStops := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrNotText, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText = true
			case "tabs", "tabLst":
				inTabStops = true
			case "tab":
				// A tab character in a run, not a tab stop of the paragraph's
				// layout (w:pPr/w:tabs/w:tab, a:pPr/a:tabLst/a:tab).
				if !inTabStops {
					b.WriteByte('\t')
				}
			case "br", "cr":
				b.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "tabs", "tabLst":
				inTabStops = false
			case "t":
				inText = false
			case breakOnLocal:
				b.WriteByte('\n')
			}
		case xml.CharData:
			if inText {
				b.Write(t)
			}
		}
	}
	return b.String(), nil
}

// xlsxText reads xl/sharedStrings.xml (if present) and each worksheet,
// resolving each cell to its text: a shared-string index, an inline string,
// or the literal value (a number, or a formula's cached result — Excel
// always writes one; a file with none, e.g. from a library that never
// opened it in a real spreadsheet app, yields an empty cell here, same as it
// would show as blank in Excel itself). A cell's formula itself (<f>, as
// opposed to its cached <v> result) is deliberately not extracted — the
// computed value is what a reader/search would actually want to match on;
// the formula text is presentation/derivation detail, the spreadsheet
// equivalent of a footnote's separator wrapper rather than content.
//
// Sheets are grouped under a "=== Sheet: NAME ===" heading each
// instead of being concatenated as one
// context-free wall of cell values — see xlsxTextBySheet's doc comment.
func xlsxText(data []byte) (string, error) {
	zr, err := openZip(data)
	if err != nil {
		return "", err
	}

	shared, err := readSharedStrings(zr)
	if err != nil {
		return "", err
	}

	// prefer reading sheets by their real name and
	// display order (xl/workbook.xml + xl/_rels/workbook.xml.rels) — the
	// sheetN.xml file numbering is assigned once and never renamed even after
	// a person reorders or renames tabs in Excel, so it is neither the display
	// order nor a stand-in for the name. If either part is missing or
	// unreadable (a malformed but otherwise recoverable file), fall back to
	// the old file-order/no-names behavior rather than failing a file that
	// used to extract fine.
	if sheets, err := readWorkbookSheets(zr); err == nil && len(sheets) > 0 {
		if rels, err := readWorkbookRels(zr); err == nil {
			return xlsxTextBySheet(zr, sheets, rels, shared)
		}
	}

	sheetFiles := orderedZipFiles(zr, regexp.MustCompile(`^xl/worksheets/sheet(\d+)\.xml$`))
	if len(sheetFiles) == 0 {
		return "", fmt.Errorf("%w: no worksheets found", ErrNotText)
	}
	var b strings.Builder
	for _, f := range sheetFiles {
		rc, err := openEntry(f)
		if err != nil {
			return "", fmt.Errorf("open %s: %w", f.Name, err)
		}
		text, err := extractSheetText(rc, shared)
		rc.Close()
		if err != nil {
			return "", fmt.Errorf("parse %s: %w", f.Name, err)
		}
		b.WriteString(text)
	}
	return b.String(), nil
}

// xlsxSheetMeta is one <sheet> entry from xl/workbook.xml, in display order —
// the order the tabs appear in when the workbook is opened, resolved via its
// r:id rather than assumed from the sheetN.xml file name.
type xlsxSheetMeta struct {
	name   string
	rID    string
	hidden bool
}

// readWorkbookSheets reads xl/workbook.xml's <sheet> list in document (=
// display) order. A hidden/veryHidden sheet
// (state attribute) is deliberately still included — nothing here should
// silently disappear — but xlsxTextBySheet marks it as hidden in its output
// heading, so a reader (or a chunking agent) can tell "this came from a
// sheet nobody currently sees" apart from an ordinary one.
func readWorkbookSheets(zr *zip.Reader) ([]xlsxSheetMeta, error) {
	f, err := findZipFile(zr, "xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	rc, err := openEntry(f)
	if err != nil {
		return nil, fmt.Errorf("open xl/workbook.xml: %w", err)
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var sheets []xlsxSheetMeta
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotText, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "sheet" {
			continue
		}
		state := attrValue(se.Attr, "state")
		sheets = append(sheets, xlsxSheetMeta{
			name:   attrValue(se.Attr, "name"),
			rID:    attrValue(se.Attr, "id"),
			hidden: state == "hidden" || state == "veryHidden",
		})
	}
	return sheets, nil
}

// readWorkbookRels maps a relationship id (as xl/workbook.xml's <sheet>
// elements reference it via r:id) to the sheet's zip path. Target in the
// .rels file is relative to xl/ — the directory of the part the
// relationships belong to (xl/workbook.xml), per the OPC packaging
// convention — so "worksheets/sheet3.xml" becomes "xl/worksheets/sheet3.xml".
func readWorkbookRels(zr *zip.Reader) (map[string]string, error) {
	f, err := findZipFile(zr, "xl/_rels/workbook.xml.rels")
	if err != nil {
		return nil, err
	}
	rc, err := openEntry(f)
	if err != nil {
		return nil, fmt.Errorf("open xl/_rels/workbook.xml.rels: %w", err)
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	targets := map[string]string{}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotText, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		id := attrValue(se.Attr, "Id")
		target := attrValue(se.Attr, "Target")
		if id == "" || target == "" {
			continue
		}
		if strings.HasPrefix(target, "/") {
			// Package-absolute (root-relative), as some writers emit it —
			// e.g. "/xl/worksheets/sheet1.xml" — already a full zip path.
			targets[id] = strings.TrimPrefix(target, "/")
		} else {
			// The common case: relative to xl/, the directory workbook.xml
			// (the relationship source) itself lives in.
			targets[id] = "xl/" + target
		}
	}
	return targets, nil
}

// xlsxTextBySheet renders each sheet under its own "=== Sheet: NAME ==="
// heading, in display order — a search hit now carries which tab it came
// from instead of a context-free wall of cell values.
// One heading per sheet is also exactly the boundary a chunking agent needs
// to treat a sheet change as a section break
// — no special chunking-side logic required, the structure is just visible
// in the text now. A sheet whose r:id has no matching relationship (a
// malformed but non-fatal inconsistency) or whose content is entirely blank
// is skipped rather than emitting an empty or mislabeled block.
func xlsxTextBySheet(zr *zip.Reader, sheets []xlsxSheetMeta, rels map[string]string, shared []string) (string, error) {
	var b strings.Builder
	for _, sheet := range sheets {
		path, ok := rels[sheet.rID]
		if !ok {
			continue
		}
		f, err := findZipFile(zr, path)
		if err != nil {
			continue
		}
		rc, err := openEntry(f)
		if err != nil {
			return "", fmt.Errorf("open %s: %w", path, err)
		}
		text, err := extractSheetText(rc, shared)
		rc.Close()
		if err != nil {
			return "", fmt.Errorf("parse %s: %w", path, err)
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		label := sheet.name
		if label == "" {
			label = path
		}
		if sheet.hidden {
			fmt.Fprintf(&b, "=== Sheet: %s (hidden) ===\n", label)
		} else {
			fmt.Fprintf(&b, "=== Sheet: %s ===\n", label)
		}
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// readSharedStrings loads xl/sharedStrings.xml's <si> entries, in order —
// index i in the returned slice is what a cell's <c t="s"><v>i</v></c>
// refers to. A workbook with no shared strings at all (every cell numeric or
// inline) has no such part; that is not an error.
func readSharedStrings(zr *zip.Reader) ([]string, error) {
	f, err := findZipFile(zr, "xl/sharedStrings.xml")
	if errors.Is(err, errZipEntryNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rc, err := openEntry(f)
	if err != nil {
		return nil, fmt.Errorf("open xl/sharedStrings.xml: %w", err)
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var strs []string
	var cur strings.Builder
	inSI, inT := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotText, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				inT = inSI
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				inSI = false
				strs = append(strs, cur.String())
			case "t":
				inT = false
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		}
	}
	return strs, nil
}

// extractSheetText walks one worksheet's <row>/<c> cells, tab-separating
// cells within a row and newline-separating rows.
func extractSheetText(r io.Reader, shared []string) (string, error) {
	dec := xml.NewDecoder(r)
	var b strings.Builder
	var cellType string
	var vBuf, isBuf strings.Builder
	inV, inIS, inISText := false, false, false
	firstCellInRow := true

	flushCell := func() {
		text := cellText(cellType, vBuf.String(), isBuf.String(), shared)
		if text == "" {
			return
		}
		if !firstCellInRow {
			b.WriteByte('\t')
		}
		b.WriteString(text)
		firstCellInRow = false
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrNotText, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				firstCellInRow = true
			case "c":
				cellType = attrValue(t.Attr, "t")
				vBuf.Reset()
				isBuf.Reset()
			case "v":
				inV = true
			case "is":
				inIS = true
			case "t":
				inISText = inIS
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "is":
				inIS = false
			case "t":
				inISText = false
			case "c":
				flushCell()
			case "row":
				b.WriteByte('\n')
			}
		case xml.CharData:
			if inV {
				vBuf.Write(t)
			}
			if inIS && inISText {
				isBuf.Write(t)
			}
		}
	}
	return b.String(), nil
}

// cellText resolves one <c>'s text per its t= type: "s" = shared-string
// index, "inlineStr" = the <is><t> text, anything else (a number, or "str"/
// "b" whose <v> already carries the literal cached text) = the raw value.
func cellText(cellType, vRaw, isRaw string, shared []string) string {
	switch cellType {
	case "s":
		idx, err := strconv.Atoi(strings.TrimSpace(vRaw))
		if err != nil || idx < 0 || idx >= len(shared) {
			return ""
		}
		return shared[idx]
	case "inlineStr":
		return isRaw
	default:
		return vRaw
	}
}

func attrValue(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// orderedZipFiles returns the archive entries matching pattern (which must
// have one numeric capture group), sorted numerically — slide2 before
// slide10, unlike a lexicographic sort of the file names.
func orderedZipFiles(zr *zip.Reader, pattern *regexp.Regexp) []*zip.File {
	var files []*zip.File
	for _, f := range zr.File {
		if pattern.MatchString(f.Name) {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		return zipFileNumber(pattern, files[i].Name) < zipFileNumber(pattern, files[j].Name)
	})
	return files
}

func zipFileNumber(pattern *regexp.Regexp, name string) int {
	m := pattern.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}
