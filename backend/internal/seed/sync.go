package seed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/chunk"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/onboarding"
)

// Seeded documents follow the shipped version. The server records what it wrote
// (public.seeded_documents, migration 0068): the SHA-256 of the shipped text and of the
// stored text right after. On every start:
//
//   - stored text equals the shipped one: nothing to do;
//   - stored text is what the server itself last wrote (or, before there was a record,
//     equal to a version that shipped earlier, onboarding.ShippedBefore): the new
//     version replaces it, the old one stays in the document's history;
//   - stored text edited by hand: left alone, the record is marked diverged and the
//     curator reports seed_outdated, until someone updates the document; that update
//     counts as the decision, and the record takes the document as it then is — as a
//     text of its own, so a later shipped version is reported again, not written over it.

const (
	slotAgentGuide = "agent_guide"
	slotUserGuide  = "user_guide"
	// seedChunkChars is the passage limit the agent tools enforce.
	seedChunkChars = 800
)

// storedDoc is a seeded document as it is now.
type storedDoc struct {
	id        string
	title     string
	text      string
	updatedAt time.Time
}

// seededRecord is the server's note of what it last wrote into a slot.
type seededRecord struct {
	documentID    *string
	shippedSHA    string
	storedSHA     string
	state         string
	divergedSince *time.Time
}

func textSHA(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])
}

// findSeeded reads the oldest live document with one of titles, as the admin.
func findSeeded(ctx context.Context, database *db.DB, claimsJSON string, titles []string) (storedDoc, bool, error) {
	var d storedDoc
	err := database.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select id::text, title, coalesce(text, ''), coalesce(changed_at, created_at)
			from public.documents
			where title = any($1) and deleted_at is null
			order by created_at asc
			limit 1
		`, titles).Scan(&d.id, &d.title, &d.text, &d.updatedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return storedDoc{}, false, nil
	}
	return d, err == nil, err
}

func readRecord(ctx context.Context, database *db.DB, slot string) (seededRecord, bool, error) {
	var r seededRecord
	err := database.Pool().QueryRow(ctx, `
		select document_id::text, shipped_sha, stored_sha, state, diverged_since
		from public.seeded_documents where slot = $1
	`, slot).Scan(&r.documentID, &r.shippedSHA, &r.storedSHA, &r.state, &r.divergedSince)
	if errors.Is(err, pgx.ErrNoRows) {
		return seededRecord{}, false, nil
	}
	return r, err == nil, err
}

// recordSeeded notes that the document now holds stored, written for shipped.
func recordSeeded(ctx context.Context, database *db.DB, slot, documentID, shipped, stored string) error {
	_, err := database.Pool().Exec(ctx, `
		insert into public.seeded_documents (slot, document_id, shipped_sha, stored_sha, state, newer_sha, diverged_since, updated_at)
		values ($1, $2::uuid, $3, $4, 'current', null, null, now())
		on conflict (slot) do update set
		  document_id = excluded.document_id, shipped_sha = excluded.shipped_sha, stored_sha = excluded.stored_sha,
		  state = 'current', newer_sha = null, diverged_since = null, updated_at = now()
	`, slot, documentID, textSHA(shipped), textSHA(stored))
	if err != nil {
		return fmt.Errorf("record seeded %s: %w", slot, err)
	}
	return nil
}

// markDiverged notes that the document was edited by hand while a newer version shipped.
func markDiverged(ctx context.Context, database *db.DB, slot, documentID string, rec seededRecord, haveRecord bool, newer string) error {
	shipped, stored := rec.shippedSHA, rec.storedSHA
	if !haveRecord {
		// Nothing known from before: whatever is stored counts as the hand-edited text.
		shipped, stored = "", ""
	}
	_, err := database.Pool().Exec(ctx, `
		insert into public.seeded_documents (slot, document_id, shipped_sha, stored_sha, state, newer_sha, diverged_since, updated_at)
		values ($1, $2::uuid, $3, $4, 'diverged', $5, now(), now())
		on conflict (slot) do update set
		  document_id = excluded.document_id, state = 'diverged', newer_sha = excluded.newer_sha,
		  diverged_since = coalesce(public.seeded_documents.diverged_since, now()), updated_at = now()
	`, slot, documentID, shipped, stored, textSHA(newer))
	if err != nil {
		return fmt.Errorf("mark %s diverged: %w", slot, err)
	}
	return nil
}

// syncSeeded brings an existing seeded document to the shipped version where that is
// safe; see the comment at the top of this file.
func syncSeeded(ctx context.Context, database *db.DB, ingestSvc *ingest.Service, claimsJSON string, logger *slog.Logger,
	slot string, stored storedDoc, title, markdown string) error {
	rec, haveRecord, err := readRecord(ctx, database, slot)
	if err != nil {
		return fmt.Errorf("read seeded %s: %w", slot, err)
	}
	current, shipped := textSHA(stored.text), textSHA(markdown)

	if current == shipped {
		if !haveRecord || rec.shippedSHA != shipped || rec.storedSHA != current || rec.state != "current" {
			return recordSeeded(ctx, database, slot, stored.id, markdown, stored.text)
		}
		return nil
	}
	if haveRecord && rec.state == "diverged" && rec.divergedSince != nil && stored.updatedAt.After(*rec.divergedSince) {
		// Someone updated the document after it was reported: their text is the decision.
		logger.Info("seeded document was updated by hand after the notice; keeping it", "slot", slot, "document_id", stored.id)
		return recordSeeded(ctx, database, slot, stored.id, markdown, stored.text)
	}
	if haveRecord && rec.state == "current" && rec.shippedSHA == shipped {
		// This version was already dealt with (written, or a hand edit accepted).
		return nil
	}

	// Untouched: the stored text is what the server itself last wrote (a text someone
	// edited and that was then accepted is theirs, not the server's).
	untouched := current == rec.storedSHA && rec.storedSHA == rec.shippedSHA
	if !haveRecord {
		untouched = slices.Contains(onboarding.ShippedBefore[slot], current)
	}
	if !untouched {
		if !haveRecord || rec.state != "diverged" {
			logger.Warn("seeded document was edited by hand; the newer shipped version is not applied (curator: seed_outdated)",
				"slot", slot, "document_id", stored.id)
		}
		return markDiverged(ctx, database, slot, stored.id, rec, haveRecord, markdown)
	}

	contentType := "text/markdown"
	result, err := ingestSvc.Update(ctx, claimsJSON, stored.id, ingest.Meta{
		Title:       title,
		ContentType: &contentType,
	}, markdown, chunk.Markdown(markdown, seedChunkChars))
	if err != nil {
		return fmt.Errorf("update %q to the shipped version: %w", title, err)
	}
	if err := recordSeeded(ctx, database, slot, stored.id, markdown, markdown); err != nil {
		return err
	}
	logger.Info("seeded document updated to the shipped version", "slot", slot, "document_id", stored.id, "chunks", result.Chunks)
	return nil
}
