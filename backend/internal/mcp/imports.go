package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Scan import: the person uploads scanned PDFs and photos of one work in the
// web interface; TK reads them page by page. The agent then only checks and corrects
// the pages marked as uncertain — looking at the page picture where needed — and
// stores the result, instead of reading every file itself.

const (
	listImportsToolName      = "list_imports"
	readImportToolName       = "read_import"
	updateImportPageToolName = "update_import_page"
	finishImportToolName     = "finish_import"
	importPagesPerRead       = 20
)

// ImportBook, ImportSummary, ImportPage, ImportDetail mirror internal/scanimport.
type ImportBook struct {
	Title   string `json:"title"`
	Edition string `json:"edition"`
}

type ImportSummary struct {
	ID            string      `json:"id"`
	Title         string      `json:"title"`
	Book          *ImportBook `json:"book,omitempty"`
	FirstPage     int         `json:"first_page"`
	Departments   []string    `json:"departments"`
	Status        string      `json:"status"`
	Progress      string      `json:"progress,omitempty"`
	Error         string      `json:"error,omitempty"`
	Files         int         `json:"files"`
	Pages         int         `json:"pages"`
	LowConfidence int         `json:"low_confidence"`
	DocumentID    string      `json:"document_id,omitempty"`
	CreatedAt     time.Time   `json:"created_at"`
}

type ImportPage struct {
	Position    int      `json:"position"`
	Filename    string   `json:"filename"`
	FilePage    int      `json:"file_page"`
	PrintedPage int      `json:"printed_page"`
	Skip        bool     `json:"skip"`
	Text        string   `json:"text"`
	FromPDF     bool     `json:"from_pdf"`
	Confidence  *float64 `json:"confidence,omitempty"`
	Low         bool     `json:"low_confidence"`
	Formulas    bool     `json:"check_formulas"`
	Corrected   bool     `json:"corrected"`
	HasImage    bool     `json:"has_image"`
}

type ImportDetail struct {
	ImportSummary
	Pages []ImportPage `json:"pages"`
}

// ImportPageChange changes one page; nil fields stay.
type ImportPageChange struct {
	Text    *string `json:"text"`
	Printed *int    `json:"printed_page"`
	Skip    *bool   `json:"skip"`
}

// ImportFinish says how an import becomes a document.
type ImportFinish struct {
	Title       string
	Departments []string
	Chunks      []string
	Entities    []GraphEntityArg
	Relations   []GraphRelationArg
}

// ErrImportNotFound / ErrImportNotReady are the import store's caller errors.
var (
	ErrImportNotFound = errors.New("no such import, or you cannot see it")
	ErrImportNotReady = errors.New("the import is not ready (still reading, failed, or already stored)")
)

// ImportStore backs the scan import tools.
type ImportStore interface {
	ListImports(ctx context.Context, claimsJSON string) ([]ImportSummary, error)
	ReadImport(ctx context.Context, claimsJSON, id string) (ImportDetail, error)
	ImportText(ctx context.Context, claimsJSON, id string) (string, error)
	ImportImage(ctx context.Context, claimsJSON, id string, position int) ([]byte, string, error)
	UpdateImportPage(ctx context.Context, claimsJSON, id string, position int, c ImportPageChange) (ImportPage, error)
	StoreImport(ctx context.Context, claimsJSON, id string, f ImportFinish) (docID string, chunks int, status string, err error)
}

// SetImports adds the scan import tools' backing store to the server.
func (s *Server) SetImports(st ImportStore) { s.imports = st }

func importToolDefinitions() []any {
	entities, relations := graphFieldSchemas()
	id := map[string]any{"type": "string", "description": "The import's id (from list_imports)."}
	page := map[string]any{"type": "integer", "minimum": 1, "description": "The page's position in the import (1 = first scanned page), not its printed number."}
	return []any{
		map[string]any{
			"name":  listImportsToolName,
			"title": "List scan imports",
			"description": "Lists your scan imports: scanned PDFs and photos the user uploaded in the web interface (page \"Import\"), which TK reads page by page. " +
				"Status queued/processing (still reading, see progress), ready (check and store it), failed (see error), done (stored as document_id). " +
				"low_confidence counts pages whose recognition was uncertain and not yet corrected.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		map[string]any{
			"name":  readImportToolName,
			"title": "Read a scan import",
			"description": "Reads a scan import page by page: for each page its printed number, where the text came from (the PDF's own text layer, or recognition with its confidence), whether it is marked uncertain or has formulas, skipped or corrected, and its text. " +
				"Recognition loses small counts and charges and flattens tables: on pages marked uncertain or with formulas, and wherever a table was, look at the picture. " +
				fmt.Sprintf("Without page: up to %d pages from from_page on. ", importPagesPerRead) +
				"With page and image=true you also get the page's picture, to compare an uncertain page with the original before correcting it. " +
				"assembled=true returns the whole text exactly as the document would get it (page markers <!-- page N --> included) — split THAT text if you pass your own chunks to finish_import.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"import_id": id,
					"from_page": map[string]any{"type": "integer", "minimum": 1, "description": "First page to return (default 1)."},
					"page":      page,
					"image":     map[string]any{"type": "boolean", "description": "With page: also return the page's picture."},
					"assembled": map[string]any{"type": "boolean", "description": "Return the whole assembled text instead of pages."},
				},
				"required": []string{"import_id"},
			},
		},
		map[string]any{
			"name":  updateImportPageToolName,
			"title": "Correct a page of a scan import",
			"description": "Corrects one page of a ready import: its text (recognition errors, formulas such as H₂SO₄, tables as markdown tables, headings as markdown headings — do not invent anything the page does not say), its printed page number, or skip=true for a page that should not go into the document (blank, cover, duplicate). " +
				"Your own import's draft: no need to ask the user for corrections.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"import_id":    id,
					"page":         page,
					"text":         map[string]any{"type": "string", "description": "The page's corrected text, complete."},
					"printed_page": map[string]any{"type": "integer", "minimum": 0, "description": "The page's printed number, when counting from the first page is wrong for it (0 = none)."},
					"skip":         map[string]any{"type": "boolean"},
				},
				"required": []string{"import_id", "page"},
			},
		},
		map[string]any{
			"name":  finishImportToolName,
			"title": "Store a scan import as a document",
			"description": "Turns a ready import into a document: the pages not skipped, each introduced by its page marker, with the import's book as source and the original files as attachments. " +
				"Same rules as add_knowledge: departments (default: the ones chosen at upload), entities and relations, and the preflight with the user's go-ahead. " +
				"chunks is optional: your own split of the assembled text (read_import assembled=true), one topic per chunk, at most 800 characters each; without it the text is cut at paragraphs and pages. " +
				"The title defaults to the import's title; for a book give it a title that says what the passage is about.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"import_id":   id,
					"title":       map[string]any{"type": "string"},
					"departments": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"chunks":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional: your split of the assembled text; concatenated they must give it back exactly."},
					"entities":    entities,
					"relations":   relations,
					"preflight":   preflightFieldSchema(),
				},
				"required": []string{"import_id", "entities", "relations", "preflight"},
			},
		},
	}
}

func (s *Server) callImports(ctx context.Context, claimsJSON, name string, args json.RawMessage) (map[string]any, *rpcError) {
	if s.imports == nil {
		return toolError("scan imports are not available on this server"), nil
	}
	var a struct {
		ImportID    string              `json:"import_id"`
		FromPage    int                 `json:"from_page"`
		Page        int                 `json:"page"`
		Image       bool                `json:"image"`
		Assembled   bool                `json:"assembled"`
		Text        *string             `json:"text"`
		PrintedPage *int                `json:"printed_page"`
		Skip        *bool               `json:"skip"`
		Title       string              `json:"title"`
		Departments []string            `json:"departments"`
		Chunks      []string            `json:"chunks"`
		Entities    *[]GraphEntityArg   `json:"entities"`
		Relations   *[]GraphRelationArg `json:"relations"`
		Preflight   *PreflightArg       `json:"preflight"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params"}
		}
	}
	if name != listImportsToolName && strings.TrimSpace(a.ImportID) == "" {
		return toolError("import_id is required (see list_imports)"), nil
	}
	fail := func(err error) (map[string]any, *rpcError) {
		if errors.Is(err, ErrImportNotFound) || errors.Is(err, ErrImportNotReady) {
			return toolError(err.Error()), nil
		}
		var safe safeError
		if errors.As(err, &safe) {
			return toolError(err.Error()), nil
		}
		s.logger.Error("mcp "+name+" failed", "err", err)
		return toolError("internal error in " + name), nil
	}

	switch name {
	case listImportsToolName:
		list, err := s.imports.ListImports(ctx, claimsJSON)
		if err != nil {
			return fail(err)
		}
		var b strings.Builder
		if len(list) == 0 {
			b.WriteString("No scan imports. The user uploads scans and photos in the web interface under \"Import\".")
		}
		for _, im := range list {
			fmt.Fprintf(&b, "- %s (import_id=%s): %s, %d file(s), %d page(s)", importLabel(im), im.ID, im.Status, im.Files, im.Pages)
			if im.LowConfidence > 0 {
				fmt.Fprintf(&b, ", %d uncertain", im.LowConfidence)
			}
			if im.Progress != "" {
				fmt.Fprintf(&b, ", reading %s", im.Progress)
			}
			if im.Error != "" {
				fmt.Fprintf(&b, ", error: %s", im.Error)
			}
			if im.DocumentID != "" {
				fmt.Fprintf(&b, ", stored as document_id=%s", im.DocumentID)
			}
			b.WriteString("\n")
		}
		return textResult(b.String(), map[string]any{"imports": list}), nil

	case readImportToolName:
		if a.Assembled {
			text, err := s.imports.ImportText(ctx, claimsJSON, a.ImportID)
			if err != nil {
				return fail(err)
			}
			return textResult(text, map[string]any{"text": text}), nil
		}
		d, err := s.imports.ReadImport(ctx, claimsJSON, a.ImportID)
		if err != nil {
			return fail(err)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s — %s, %d page(s)", importLabel(d.ImportSummary), d.Status, len(d.Pages))
		if d.LowConfidence > 0 {
			fmt.Fprintf(&b, ", %d uncertain", d.LowConfidence)
		}
		if len(d.Departments) > 0 {
			fmt.Fprintf(&b, ", departments [%s]", strings.Join(d.Departments, ", "))
		}
		b.WriteString("\n")
		var shown []ImportPage
		if a.Page > 0 {
			for _, p := range d.Pages {
				if p.Position == a.Page {
					shown = append(shown, p)
				}
			}
			if len(shown) == 0 {
				return toolError(fmt.Sprintf("the import has no page %d (it has %d)", a.Page, len(d.Pages))), nil
			}
		} else {
			from := max(a.FromPage, 1)
			for _, p := range d.Pages {
				if p.Position >= from && len(shown) < importPagesPerRead {
					shown = append(shown, p)
				}
			}
			if last := from + len(shown) - 1; last < len(d.Pages) {
				defer fmt.Fprintf(&b, "\nMore pages follow: call again with from_page=%d.\n", last+1)
			}
		}
		for _, p := range shown {
			fmt.Fprintf(&b, "\n--- page %d (%s p. %d", p.Position, p.Filename, p.FilePage)
			if p.PrintedPage > 0 {
				fmt.Fprintf(&b, ", printed page %d", p.PrintedPage)
			}
			switch {
			case p.FromPDF:
				b.WriteString(", text from the PDF")
			case p.Confidence != nil:
				fmt.Fprintf(&b, ", recognized %.0f%%", *p.Confidence)
			}
			if p.Low {
				b.WriteString(", UNCERTAIN: compare with the picture")
			}
			if p.Formulas {
				b.WriteString(", has formulas: check counts, charges and arrows against the picture")
			}
			if p.Corrected {
				b.WriteString(", corrected")
			}
			if p.Skip {
				b.WriteString(", skipped")
			}
			b.WriteString(") ---\n")
			b.WriteString(p.Text)
			b.WriteString("\n")
		}
		content := []any{}
		if a.Page > 0 && a.Image {
			img, ct, err := s.imports.ImportImage(ctx, claimsJSON, a.ImportID, a.Page)
			switch {
			case errors.Is(err, ErrImportNotFound):
				b.WriteString("\n(This page has no picture.)\n")
			case err != nil:
				return fail(err)
			default:
				content = append(content, map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(img), "mimeType": ct})
			}
		}
		res := textResult(b.String(), map[string]any{"import": d.ImportSummary, "pages": shown})
		res["content"] = append(res["content"].([]any), content...)
		return res, nil

	case updateImportPageToolName:
		if a.Page < 1 {
			return toolError("page is required"), nil
		}
		if a.Text == nil && a.PrintedPage == nil && a.Skip == nil {
			return toolError("nothing to change: pass text, printed_page or skip"), nil
		}
		p, err := s.imports.UpdateImportPage(ctx, claimsJSON, a.ImportID, a.Page, ImportPageChange{Text: a.Text, Printed: a.PrintedPage, Skip: a.Skip})
		if err != nil {
			return fail(err)
		}
		return textResult(fmt.Sprintf("Page %d saved (printed page %d, skipped=%t).", p.Position, p.PrintedPage, p.Skip), map[string]any{"page": p}), nil

	case finishImportToolName:
		if a.Entities == nil || a.Relations == nil {
			return toolError("entities and relations are required — pass [] for either if the text genuinely has nothing to extract, but do not omit them"), nil
		}
		if msg := preflightError(ctx, a.Preflight); msg != "" {
			return toolError(msg), nil
		}
		docID, chunks, status, err := s.imports.StoreImport(ctx, claimsJSON, a.ImportID, ImportFinish{
			Title: a.Title, Departments: a.Departments, Chunks: a.Chunks, Entities: *a.Entities, Relations: *a.Relations,
		})
		if err != nil {
			return fail(err)
		}
		return textResult(fmt.Sprintf("Stored as document_id=%s (%d passages, %s). The original files are attached; the import's own copies are removed.", docID, chunks, status),
			map[string]any{"document_id": docID, "chunks": chunks, "status": status}), nil
	}
	return toolError("unknown tool " + name), nil
}

// safeError is an error whose text may be shown to the agent as it is.
type safeError interface {
	error
	Safe() bool
}

// SafeError wraps a caller-facing message for the import store.
type SafeError struct{ Msg string }

func (e SafeError) Error() string { return e.Msg }
func (e SafeError) Safe() bool    { return true }

func importLabel(im ImportSummary) string {
	switch {
	case im.Book != nil && im.Title != "":
		return fmt.Sprintf("%q (book %q, %s)", im.Title, im.Book.Title, im.Book.Edition)
	case im.Book != nil:
		return fmt.Sprintf("book %q, %s", im.Book.Title, im.Book.Edition)
	}
	return fmt.Sprintf("%q", im.Title)
}
