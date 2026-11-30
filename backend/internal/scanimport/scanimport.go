// Package scanimport turns scanned PDFs and photos of pages into one text an agent can
// work with. The person uploads the files of one work (a book chapter in three
// PDFs, a stack of worksheet photos) with its source; a background job reads them page
// by page (the PDF's own text layer where there is one, recognition otherwise), drops
// running heads, joins split words and wrapped lines, and stores every page with its
// picture and how sure the recognition was. The owner or their agent corrects what
// needs it, then the import becomes a document: page markers in the text, the book as
// its source (internal/source), the files as attachments.
//
// Imports are private to the account that uploaded them (migration 0066).
package scanimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/extract"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/source"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
)

// Limits of one import.
const (
	MaxFiles     = 20
	MaxFileBytes = 64 << 20
	MaxPages     = 300
	// LowConfidence: recognized pages below this mean word confidence are marked
	// for a look.
	LowConfidence = 70
	chunkChars    = 800
)

// Statuses.
const (
	StatusQueued     = "queued"
	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
	StatusDone       = "done"
)

// Errors for the caller.
var (
	ErrNotFound = errors.New("no such import, or you cannot see it")
	ErrInvalid  = errors.New("invalid")
	ErrNotReady = errors.New("the import is not ready (still reading, failed, or already stored)")
)

// File is one uploaded file.
type File struct {
	Name        string
	ContentType string
	Data        []byte
}

// NewImport is what the person uploads.
type NewImport struct {
	Title       string
	Book        *source.Book
	FirstPage   int // printed number of the first scanned page (books); 0 = no page numbers
	Departments []string
	Files       []File
}

// Summary is one import without its pages.
type Summary struct {
	ID            string       `json:"id"`
	Title         string       `json:"title"`
	Book          *source.Book `json:"book,omitempty"`
	FirstPage     int          `json:"first_page"`
	Departments   []string     `json:"departments"`
	Status        string       `json:"status"`
	Progress      string       `json:"progress,omitempty"`
	Error         string       `json:"error,omitempty"`
	Files         int          `json:"files"`
	Pages         int          `json:"pages"`
	LowConfidence int          `json:"low_confidence"`
	DocumentID    string       `json:"document_id,omitempty"`
	CreatedAt     time.Time    `json:"created_at"`
}

// Page is one scanned page.
type Page struct {
	Position     int      `json:"position"`
	Filename     string   `json:"filename"`
	FilePage     int      `json:"file_page"`
	PrintedPage  int      `json:"printed_page"`
	PageOverride *int     `json:"page_override,omitempty"`
	Skip         bool     `json:"skip"`
	Text         string   `json:"text"`
	FromPDF      bool     `json:"from_pdf"`
	Confidence   *float64 `json:"confidence,omitempty"`
	Low          bool     `json:"low_confidence"`
	// Formulas marks a recognized page with chemical formulas: small counts,
	// charges and arrows are worth comparing with the picture.
	Formulas  bool `json:"check_formulas"`
	Corrected bool `json:"corrected"`
	HasImage  bool `json:"has_image"`
}

// Detail is an import with its pages.
type Detail struct {
	Summary
	Pages []Page `json:"pages"`
}

// Service runs imports.
type Service struct {
	db     *db.DB
	files  *storage.Client
	ex     *extract.Extractor
	ingest *ingest.Service
	logger *slog.Logger
	// storing holds the ids of imports Store is turning into a document right now.
	storing sync.Map
}

// New returns a Service.
func New(database *db.DB, files *storage.Client, ex *extract.Extractor, ingestSvc *ingest.Service, logger *slog.Logger) *Service {
	return &Service{db: database, files: files, ex: ex, ingest: ingestSvc, logger: logger}
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

var acceptedTypes = map[string]string{
	"application/pdf": ".pdf",
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/tiff":      ".tiff",
	"image/webp":      ".webp",
	"image/bmp":       ".bmp",
}

// AcceptedTypes lists the content types an import takes.
func AcceptedTypes() []string {
	out := make([]string, 0, len(acceptedTypes))
	for t := range acceptedTypes {
		out = append(out, t)
	}
	return out
}

func mediaType(ct string) string {
	return strings.ToLower(strings.TrimSpace(strings.SplitN(ct, ";", 2)[0]))
}

// Create stores the files and queues the import.
func (s *Service) Create(ctx context.Context, claimsJSON string, ni NewImport) (Summary, error) {
	book, err := source.Normalize(ni.Book)
	if err != nil {
		return Summary{}, invalid("%v", err)
	}
	title := strings.TrimSpace(ni.Title)
	if utf8.RuneCountInString(title) > 500 {
		return Summary{}, invalid("title is longer than 500 characters")
	}
	if book == nil && title == "" {
		return Summary{}, invalid("name the source: a book (title and edition) or a title that says where the material comes from")
	}
	if book == nil && ni.FirstPage == 0 {
		ni.FirstPage = 1
	}
	if ni.FirstPage < 0 || ni.FirstPage > 100000 {
		return Summary{}, invalid("first page must be between 0 and 100000")
	}
	if len(ni.Files) == 0 || len(ni.Files) > MaxFiles {
		return Summary{}, invalid("an import takes 1 to %d files", MaxFiles)
	}
	for _, f := range ni.Files {
		if _, ok := acceptedTypes[mediaType(f.ContentType)]; !ok {
			return Summary{}, invalid("%s: only PDF and images (JPEG, PNG, TIFF, WebP, BMP)", f.Name)
		}
		if len(f.Data) == 0 || len(f.Data) > MaxFileBytes {
			return Summary{}, invalid("%s: a file must have 1 byte to %d MiB", f.Name, MaxFileBytes>>20)
		}
	}
	if s.files == nil {
		return Summary{}, errors.New("file storage is not configured")
	}

	var id string
	var bookTitle, bookEdition any
	if book != nil {
		bookTitle, bookEdition = book.Title, book.Edition
	}
	depts := ni.Departments
	if depts == nil {
		depts = []string{}
	}
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		// Created as 'failed' until every file is stored, so the job never starts on
		// half an upload.
		if err := tx.QueryRow(ctx, `insert into public.imports (title, book_title, book_edition, first_page, departments, status, error)
			values ($1, $2, $3, $4, $5, 'failed', 'upload incomplete') returning id::text`,
			title, bookTitle, bookEdition, ni.FirstPage, depts).Scan(&id); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Summary{}, err
	}
	var stored []string
	cleanup := func() {
		for _, p := range stored {
			_ = s.files.Delete(context.WithoutCancel(ctx), p)
		}
	}
	err = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		for i, f := range ni.Files {
			ct := mediaType(f.ContentType)
			p := fmt.Sprintf("imports/%s/file-%02d%s", id, i+1, acceptedTypes[ct])
			if err := s.files.Put(ctx, p, ct, f.Data); err != nil {
				return fmt.Errorf("store %s: %w", f.Name, err)
			}
			stored = append(stored, p)
			name := strings.TrimSpace(path.Base(strings.ReplaceAll(f.Name, "\\", "/")))
			if name == "" || name == "." || name == "/" {
				name = fmt.Sprintf("file-%d%s", i+1, acceptedTypes[ct])
			}
			if utf8.RuneCountInString(name) > 255 {
				name = string([]rune(name)[:255])
			}
			if _, err := tx.Exec(ctx, `insert into public.import_files (import_id, position, filename, content_type, size_bytes, storage_path)
				values ($1::uuid, $2, $3, $4, $5, $6)`, id, i+1, name, ct, len(f.Data), p); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `update public.imports set status = 'queued', error = '', updated_at = now() where id = $1::uuid`, id)
		return err
	})
	if err != nil {
		cleanup()
		_ = s.db.WithUser(context.WithoutCancel(ctx), claimsJSON, func(tx pgx.Tx) error {
			_, e := tx.Exec(ctx, `delete from public.imports where id = $1::uuid`, id)
			return e
		})
		return Summary{}, err
	}
	return s.summary(ctx, claimsJSON, id)
}

const summaryColumns = `i.id::text, i.title, i.book_title, i.book_edition, i.first_page, i.departments, i.status,
	i.progress, i.error, coalesce(i.document_id::text, ''), i.created_at,
	(select count(*) from public.import_files f where f.import_id = i.id)::int,
	(select count(*) from public.import_pages p where p.import_id = i.id)::int,
	(select count(*) from public.import_pages p where p.import_id = i.id and not p.skip and not p.corrected
	   and p.confidence is not null and p.confidence < 70)::int`

func scanSummary(row pgx.Row) (Summary, error) {
	var sm Summary
	var bt, be *string
	err := row.Scan(&sm.ID, &sm.Title, &bt, &be, &sm.FirstPage, &sm.Departments, &sm.Status,
		&sm.Progress, &sm.Error, &sm.DocumentID, &sm.CreatedAt, &sm.Files, &sm.Pages, &sm.LowConfidence)
	if bt != nil && be != nil {
		sm.Book = &source.Book{Title: *bt, Edition: *be}
	}
	return sm, err
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows), strings.Contains(err.Error(), "invalid input syntax for type uuid"):
		return ErrNotFound
	}
	return err
}

func (s *Service) summary(ctx context.Context, claimsJSON, id string) (Summary, error) {
	var sm Summary
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var err error
		sm, err = scanSummary(tx.QueryRow(ctx, `select `+summaryColumns+` from public.imports i where i.id = $1::uuid`, id))
		return err
	})
	return sm, mapErr(err)
}

// List returns the caller's imports, newest first.
func (s *Service) List(ctx context.Context, claimsJSON string) ([]Summary, error) {
	out := []Summary{}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select `+summaryColumns+` from public.imports i order by i.created_at desc limit 200`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			sm, err := scanSummary(rows)
			if err != nil {
				return err
			}
			out = append(out, sm)
		}
		return rows.Err()
	})
	return out, err
}

// Get returns an import with all its pages.
func (s *Service) Get(ctx context.Context, claimsJSON, id string) (Detail, error) {
	var d Detail
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var err error
		if d.Summary, err = scanSummary(tx.QueryRow(ctx, `select `+summaryColumns+` from public.imports i where i.id = $1::uuid`, id)); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			select p.position, f.filename, p.file_page, p.printed_page, p.skip, p.text, p.from_pdf,
			       p.confidence, p.corrected, p.image_path is not null
			from public.import_pages p join public.import_files f on f.id = p.file_id
			where p.import_id = $1::uuid order by p.position`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Page
			var conf *float32
			if err := rows.Scan(&p.Position, &p.Filename, &p.FilePage, &p.PageOverride, &p.Skip, &p.Text, &p.FromPDF, &conf, &p.Corrected, &p.HasImage); err != nil {
				return err
			}
			if conf != nil {
				c := float64(*conf)
				p.Confidence = &c
				p.Low = c < LowConfidence && !p.Corrected && !p.Skip
			}
			p.PrintedPage = printed(d.FirstPage, p.Position, p.PageOverride)
			p.Formulas = !p.FromPDF && !p.Corrected && !p.Skip && HasFormulas(p.Text)
			d.Pages = append(d.Pages, p)
		}
		return rows.Err()
	})
	if d.Pages == nil {
		d.Pages = []Page{}
	}
	return d, mapErr(err)
}

// printed is a page's printed number: its own, else counted from the first page
// (0 = none).
func printed(first, position int, override *int) int {
	if override != nil {
		return *override
	}
	if first == 0 {
		return 0
	}
	return first + position - 1
}

// Image returns a page's picture.
func (s *Service) Image(ctx context.Context, claimsJSON, id string, position int) (io.ReadCloser, string, error) {
	var p *string
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select image_path from public.import_pages where import_id = $1::uuid and position = $2`, id, position).Scan(&p)
	})
	if err != nil {
		return nil, "", mapErr(err)
	}
	if p == nil || s.files == nil {
		return nil, "", ErrNotFound
	}
	rc, err := s.files.Get(ctx, *p)
	if err != nil {
		return nil, "", err
	}
	ct := "image/jpeg"
	if strings.HasSuffix(*p, ".png") {
		ct = "image/png"
	}
	return rc, ct, nil
}

// PageChange changes one page; nil fields stay.
type PageChange struct {
	Text *string `json:"text"`
	// Printed sets the page's own printed number; ClearPrinted goes back to counting.
	Printed      *int  `json:"printed_page"`
	ClearPrinted bool  `json:"clear_printed_page"`
	Skip         *bool `json:"skip"`
}

// UpdatePage corrects one page of a ready import.
func (s *Service) UpdatePage(ctx context.Context, claimsJSON, id string, position int, c PageChange) (Page, error) {
	if c.Text != nil && utf8.RuneCountInString(*c.Text) > 100000 {
		return Page{}, invalid("a page's text is limited to 100000 characters")
	}
	if c.Printed != nil && (*c.Printed < 0 || *c.Printed > 100000) {
		return Page{}, invalid("printed page must be between 0 and 100000")
	}
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `select status from public.imports where id = $1::uuid`, id).Scan(&status); err != nil {
			return err
		}
		if status != StatusReady {
			return ErrNotReady
		}
		var text any
		if c.Text != nil {
			text = strings.TrimSpace(strings.ReplaceAll(*c.Text, "\x00", ""))
		}
		tag, err := tx.Exec(ctx, `
			update public.import_pages set
			  text = coalesce($3, text),
			  corrected = corrected or $3 is not null,
			  printed_page = case when $5 then null else coalesce($4, printed_page) end,
			  skip = coalesce($6, skip)
			where import_id = $1::uuid and position = $2`, id, position, text, c.Printed, c.ClearPrinted, c.Skip)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		_, err = tx.Exec(ctx, `update public.imports set updated_at = now() where id = $1::uuid`, id)
		return err
	})
	if err != nil {
		return Page{}, mapErr(err)
	}
	d, err := s.Get(ctx, claimsJSON, id)
	if err != nil {
		return Page{}, err
	}
	for _, p := range d.Pages {
		if p.Position == position {
			return p, nil
		}
	}
	return Page{}, ErrNotFound
}

// Settings changes an import's source, first page and departments before it is
// stored; nil fields stay.
type Settings struct {
	Title       *string      `json:"title"`
	Book        *source.Book `json:"book"`
	FirstPage   *int         `json:"first_page"`
	Departments *[]string    `json:"departments"`
}

// Configure changes an import's settings.
func (s *Service) Configure(ctx context.Context, claimsJSON, id string, c Settings) (Summary, error) {
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var status, title string
		var bt, be *string
		if err := tx.QueryRow(ctx, `select status, title, book_title, book_edition from public.imports where id = $1::uuid`, id).Scan(&status, &title, &bt, &be); err != nil {
			return err
		}
		if status == StatusDone {
			return ErrNotReady
		}
		if c.Title != nil {
			title = strings.TrimSpace(*c.Title)
			if utf8.RuneCountInString(title) > 500 {
				return invalid("title is longer than 500 characters")
			}
		}
		var bookTitle, bookEdition any
		if bt != nil {
			bookTitle, bookEdition = *bt, *be
		}
		if c.Book != nil {
			b, err := source.Normalize(c.Book)
			if err != nil {
				return invalid("%v", err)
			}
			bookTitle, bookEdition = nil, nil
			if b != nil {
				bookTitle, bookEdition = b.Title, b.Edition
			}
		}
		if bookTitle == nil && title == "" {
			return invalid("name the source: a book (title and edition) or a title that says where the material comes from")
		}
		if c.FirstPage != nil && (*c.FirstPage < 0 || *c.FirstPage > 100000) {
			return invalid("first page must be between 0 and 100000")
		}
		_, err := tx.Exec(ctx, `update public.imports set title = $2, book_title = $3, book_edition = $4,
			first_page = coalesce($5, first_page), departments = coalesce($6, departments), updated_at = now()
			where id = $1::uuid`, id, title, bookTitle, bookEdition, c.FirstPage, c.Departments)
		return err
	})
	if err != nil {
		return Summary{}, mapErr(err)
	}
	return s.summary(ctx, claimsJSON, id)
}

// Text returns the import as the document's text would be: page markers and the
// pages not skipped.
func (s *Service) Text(ctx context.Context, claimsJSON, id string) (string, Detail, error) {
	d, err := s.Get(ctx, claimsJSON, id)
	if err != nil {
		return "", d, err
	}
	var pages []Page
	for _, p := range d.Pages {
		if !p.Skip {
			pages = append(pages, p)
		}
	}
	return assemblePages(pages), d, nil
}

func assemblePages(pages []Page) string {
	in := make([]TextPage, len(pages))
	for i, p := range pages {
		in[i] = TextPage{Printed: p.PrintedPage, Text: p.Text}
	}
	return Assemble(in)
}

// Finish says how the import becomes a document.
type Finish struct {
	Title       string
	Departments []string
	// Chunks, when given, is the caller's own split of the text (from Text); without
	// it the text is cut at paragraphs and pages.
	Chunks         []string
	GraphEntities  []graph.RawEntity
	GraphRelations []graph.RawRelation
	GraphProvided  bool
	ApproveNow     *bool
	CreatedByName  string
}

// Store turns a ready import into a document: the text with page markers, the book,
// the files as attachments. The import's own files and pictures are then removed.
//
// One import is stored once: a second call while the first still runs (a double
// click, an agent retrying after a timeout during a large upload) is refused, and
// one after it finds the import done. The guard lives in this process, which is
// the only one storing imports.
func (s *Service) Store(ctx context.Context, claimsJSON, id string, f Finish) (ingest.Result, error) {
	if _, busy := s.storing.LoadOrStore(id, struct{}{}); busy {
		return ingest.Result{}, ErrNotReady
	}
	defer s.storing.Delete(id)
	text, d, err := s.Text(ctx, claimsJSON, id)
	if err != nil {
		return ingest.Result{}, err
	}
	if d.Status != StatusReady {
		return ingest.Result{}, ErrNotReady
	}
	if strings.TrimSpace(text) == "" {
		return ingest.Result{}, invalid("the import has no text (every page skipped or empty)")
	}
	title := strings.TrimSpace(f.Title)
	if title == "" {
		title = d.Title
	}
	if title == "" && d.Book != nil {
		title = d.Book.Title
	}
	depts := f.Departments
	if len(depts) == 0 {
		depts = d.Departments
	}
	chunks := f.Chunks
	if len(chunks) == 0 {
		chunks = Split(text, chunkChars)
	}
	md := "text/markdown"
	res, err := s.ingest.Ingest(ctx, claimsJSON, ingest.Meta{
		Title: title, ContentType: &md, Departments: depts, Book: d.Book,
		GraphEntities: f.GraphEntities, GraphRelations: f.GraphRelations, GraphExtractionProvided: f.GraphProvided,
		ApproveNow: f.ApproveNow, CreatedByName: f.CreatedByName,
	}, text, chunks, nil)
	if err != nil {
		return ingest.Result{}, err
	}

	// The originals go along as attachments; a failure here leaves the document
	// stored and is reported in the log, the import keeps its files.
	type file struct{ name, ct, path string }
	var files []file
	_ = s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select filename, content_type, storage_path from public.import_files where import_id = $1::uuid order by position`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var fl file
			if err := rows.Scan(&fl.name, &fl.ct, &fl.path); err != nil {
				return err
			}
			files = append(files, fl)
		}
		return rows.Err()
	})
	attached := true
	for _, fl := range files {
		rc, err := s.files.Get(ctx, fl.path)
		if err == nil {
			var data []byte
			data, err = io.ReadAll(io.LimitReader(rc, MaxFileBytes+1))
			rc.Close()
			if err == nil {
				_, err = s.ingest.UploadAttachment(ctx, claimsJSON, res.DocumentID, f.CreatedByName, ingest.File{ContentType: fl.ct, Filename: fl.name, Data: data})
			}
		}
		if err != nil {
			attached = false
			s.logger.Error("scan import: attaching an original failed", "import_id", id, "file", fl.name, "err", err)
		}
	}

	var images []string
	doneErr := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select image_path from public.import_pages where import_id = $1::uuid and image_path is not null`, id)
		if err == nil {
			for rows.Next() {
				var p string
				if rows.Scan(&p) == nil {
					images = append(images, p)
				}
			}
			rows.Close()
		}
		_, err = tx.Exec(ctx, `update public.imports set status = 'done', document_id = $2::uuid, updated_at = now() where id = $1::uuid`, id, res.DocumentID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update public.import_pages set image_path = null where import_id = $1::uuid`, id)
		return err
	})
	if doneErr != nil {
		// The document exists, but the import still reads as ready: storing it
		// again would make a second document. Keep its pictures and say so.
		s.logger.Error("scan import: marking the import done failed", "import_id", id, "document_id", res.DocumentID, "err", doneErr)
		return res, nil
	}
	for _, p := range images {
		_ = s.files.Delete(ctx, p)
	}
	if attached {
		for _, fl := range files {
			_ = s.files.Delete(ctx, fl.path)
		}
	}
	return res, nil
}

// Delete removes an import and its stored files (not a document made from it).
func (s *Service) Delete(ctx context.Context, claimsJSON, id string) error {
	var paths []string
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			select storage_path from public.import_files where import_id = $1::uuid
			union all select image_path from public.import_pages where import_id = $1::uuid and image_path is not null`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return err
			}
			paths = append(paths, p)
		}
		rows.Close()
		tag, err := tx.Exec(ctx, `delete from public.imports where id = $1::uuid`, id)
		if err == nil && tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return err
	})
	if err != nil {
		return mapErr(err)
	}
	if s.files != nil {
		for _, p := range paths {
			_ = s.files.Delete(ctx, p)
		}
	}
	return nil
}
