package scanimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/extract"
)

const (
	pollEvery = 3 * time.Second
	// lease is how long one run may hold an import before another may take it up.
	lease = 45 * time.Minute
)

// Run reads queued imports, one after the other, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		for ctx.Err() == nil && s.ProcessNext(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ProcessNext reads one queued import and reports whether there was one.
func (s *Service) ProcessNext(ctx context.Context) bool {
	if _, err := s.db.Pool().Exec(ctx, `select knowledge.fail_stuck_imports()`); err != nil {
		s.logger.Error("scan import: failing stuck imports", "err", err)
	}
	var id, owner string
	err := s.db.Pool().QueryRow(ctx, `select import_id::text, owner_user_id::text from knowledge.claim_import($1::interval)`,
		fmt.Sprintf("%d seconds", int(lease.Seconds()))).Scan(&id, &owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		s.logger.Error("scan import: claiming", "err", err)
		return false
	}
	claims := fmt.Sprintf(`{"sub":%q,"role":"authenticated"}`, owner)
	start := time.Now()
	if err := s.process(ctx, claims, id); err != nil {
		s.logger.Error("scan import failed", "import_id", id, "err", err)
		msg := err.Error()
		if len(msg) > 1000 {
			msg = msg[:1000]
		}
		_ = s.db.WithUser(context.WithoutCancel(ctx), claims, func(tx pgx.Tx) error {
			_, e := tx.Exec(ctx, `update public.imports set status = 'failed', error = $2, progress = '', lease_until = null, updated_at = now() where id = $1::uuid`, id, msg)
			return e
		})
		return true
	}
	s.logger.Info("scan import read", "import_id", id, "took", time.Since(start).Round(time.Millisecond))
	return true
}

type importFile struct {
	id, name, ct, path string
}

type rawPage struct {
	fileID    string
	filePage  int
	text      string
	fromPDF   bool
	conf      *float64
	imagePath *string
}

func (s *Service) progress(ctx context.Context, claims, id, text string) {
	_ = s.db.WithUser(ctx, claims, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `update public.imports set progress = $2, updated_at = now() where id = $1::uuid`, id, text)
		return err
	})
}

func (s *Service) process(ctx context.Context, claims, id string) error {
	var files []importFile
	var oldImages []string
	err := s.db.WithUser(ctx, claims, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id::text, filename, content_type, storage_path from public.import_files where import_id = $1::uuid order by position`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var f importFile
			if err := rows.Scan(&f.id, &f.name, &f.ct, &f.path); err != nil {
				rows.Close()
				return err
			}
			files = append(files, f)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		// A run cut off before: start again from nothing.
		rows, err = tx.Query(ctx, `delete from public.import_pages where import_id = $1::uuid returning image_path`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p *string
			if rows.Scan(&p) == nil && p != nil {
				oldImages = append(oldImages, *p)
			}
		}
		rows.Close()
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, p := range oldImages {
		_ = s.files.Delete(ctx, p)
	}

	var pages []rawPage
	for fi, f := range files {
		rc, err := s.files.Get(ctx, f.path)
		if err != nil {
			return fmt.Errorf("%s: reading the stored file: %w", f.name, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, MaxFileBytes+1))
		rc.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		s.progress(ctx, claims, id, fmt.Sprintf("%d/%d %s", fi+1, len(files), f.name))
		scanned, err := s.ex.ScanPages(ctx, f.ct, data, func(done, total int) {
			s.progress(ctx, claims, id, fmt.Sprintf("%d/%d %s: %d/%d", fi+1, len(files), f.name, done, total))
		})
		if err != nil {
			if errors.Is(err, extract.ErrOCRDisabled) {
				return err
			}
			return fmt.Errorf("%s: %w", f.name, err)
		}
		if len(pages)+len(scanned) > MaxPages {
			return fmt.Errorf("more than %d pages in one import: split it", MaxPages)
		}
		for pi, sp := range scanned {
			rp := rawPage{fileID: f.id, filePage: pi + 1, text: sp.Text, fromPDF: sp.FromPDF}
			if !sp.FromPDF {
				c := sp.Confidence
				rp.conf = &c
			}
			if len(sp.Image) > 0 {
				ext := ".jpg"
				ct := "image/jpeg"
				if f.ct == "image/png" {
					ext, ct = ".png", "image/png"
				}
				p := fmt.Sprintf("imports/%s/page-%03d%s", id, len(pages)+1, ext)
				if err := s.files.Put(ctx, p, ct, sp.Image); err != nil {
					return fmt.Errorf("storing the picture of page %d: %w", len(pages)+1, err)
				}
				rp.imagePath = &p
			}
			pages = append(pages, rp)
		}
	}

	texts := make([]string, len(pages))
	for i, p := range pages {
		texts[i] = p.text
	}
	texts = DropRunningHeads(texts)
	return s.db.WithUser(ctx, claims, func(tx pgx.Tx) error {
		for i, p := range pages {
			var conf any
			if p.conf != nil {
				conf = *p.conf
			}
			text := CleanPage(texts[i])
			if !p.fromPDF {
				// A PDF's text layer has the real characters; only recognized text
				// has the typical formula errors.
				text = FixFormulas(text)
			}
			if _, err := tx.Exec(ctx, `insert into public.import_pages (import_id, position, file_id, file_page, text, from_pdf, confidence, image_path)
				values ($1::uuid, $2, $3::uuid, $4, $5, $6, $7, $8)`,
				id, i+1, p.fileID, p.filePage, text, p.fromPDF, conf, p.imagePath); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `update public.imports set status = 'ready', progress = '', error = '', lease_until = null, updated_at = now() where id = $1::uuid`, id)
		return err
	})
}
