// Package seed applies idempotent bootstrap content on startup: the Agent
// Guide (onboarding.AgentGuideMD), which every connecting MCP agent is
// instructed to look for by title, and the User Guide (onboarding.UserGuide), a
// plain-language orientation document for human users of the web UI, in the
// instance's own language. A newer shipped version replaces a seeded document
// that nobody edited by hand (sync.go).
//
// Documents require a real owner (documents_insert RLS: owner_user_id =
// auth.uid()), so seeding needs an existing admin to act as the creator. A
// fresh deployment has no users yet — seeding is a no-op until the first
// admin exists, and is retried on every subsequent process start (it is cheap:
// two lookups per document) until it succeeds exactly once.
package seed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/chunk"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/onboarding"
)

const agentGuideTitle = "Agent Guide"

// AgentGuide creates the Agent Guide document if it does not exist yet and an
// admin is available to own it, or brings it to the shipped version (sync.go).
// It never fails startup: callers should log a returned error and continue, the
// same way an unreachable GraphRAG sidecar degrades rather than blocking the
// server.
func AgentGuide(ctx context.Context, database *db.DB, ingestSvc *ingest.Service, signer *auth.Signer, logger *slog.Logger) error {
	return document(ctx, database, ingestSvc, signer, logger, slotAgentGuide, []string{agentGuideTitle},
		func(string) (string, string) { return agentGuideTitle, onboarding.AgentGuideMD }, agentGuideTitle, onboarding.AgentGuideMD)
}

// InitialLanguage sets the instance's default language from the operator's
// choice (KS_DEFAULT_LANGUAGE) on a fresh deployment only: while no document
// exists yet, so nothing has been seeded and nobody has set a language of their
// own. It runs before the User Guide is seeded, which then comes out in that
// language. An empty or unsupported value changes nothing.
func InitialLanguage(ctx context.Context, database *db.DB, language string, logger *slog.Logger) error {
	if language == "" {
		return nil
	}
	if !onboarding.IsLanguage(language) {
		logger.Warn("KS_DEFAULT_LANGUAGE ignored: not a supported language", "value", language, "supported", onboarding.Languages)
		return nil
	}
	tag, err := database.Pool().Exec(ctx, `
		update public.app_settings set default_language = $1, updated_at = now()
		where id and not exists (select 1 from public.documents)
	`, language)
	if err != nil {
		return fmt.Errorf("set the initial default language: %w", err)
	}
	if tag.RowsAffected() > 0 {
		logger.Info("default language set from KS_DEFAULT_LANGUAGE", "language", language)
	}
	return nil
}

// UserGuide creates the plain-language User Guide document if it does not
// exist yet and an admin is available to own it. Same never-fails-startup
// contract as AgentGuide.
func UserGuide(ctx context.Context, database *db.DB, ingestSvc *ingest.Service, signer *auth.Signer, logger *slog.Logger) error {
	var language string
	if err := database.Pool().QueryRow(ctx,
		`select default_language from public.app_settings where id`,
	).Scan(&language); err != nil {
		return fmt.Errorf("read the default language: %w", err)
	}
	title, markdown := onboarding.UserGuide(language)
	// Any language's title counts as "already there": a later change of the
	// instance language must not sow a second copy. An existing guide is kept
	// up to date in its own language.
	shippedFor := func(storedTitle string) (string, string) {
		if l, ok := onboarding.UserGuideLanguage(storedTitle); ok {
			return onboarding.UserGuide(l)
		}
		return title, markdown
	}
	return document(ctx, database, ingestSvc, signer, logger, slotUserGuide, onboarding.UserGuideTitles(), shippedFor, title, markdown)
}

// document creates the given title/markdown as a document, owned by the
// oldest existing admin, unless a document with one of existingTitles already
// exists; then it syncs that one with shippedFor(its title).
func document(ctx context.Context, database *db.DB, ingestSvc *ingest.Service, signer *auth.Signer, logger *slog.Logger,
	slot string, existingTitles []string, shippedFor func(storedTitle string) (string, string), title, markdown string) error {
	var adminID string
	err := database.Pool().QueryRow(ctx, `
		select p.user_id
		from public.profiles p
		where p.role = 'admin'
		order by p.created_at asc
		limit 1
	`).Scan(&adminID)
	if errors.Is(err, pgx.ErrNoRows) {
		logger.Info("seed skipped: no admin exists yet, will retry on next start", "title", title)
		return nil
	}
	if err != nil {
		return fmt.Errorf("find admin to own %q: %w", title, err)
	}

	_, claimsJSON, err := signer.MintWithClaims(adminID, map[string]any{auth.ClaimChannel: "system"})
	if err != nil {
		return fmt.Errorf("mint seed claims: %w", err)
	}

	stored, found, err := findSeeded(ctx, database, claimsJSON, existingTitles)
	if err != nil {
		return fmt.Errorf("check for existing %q: %w", title, err)
	}
	if found {
		shippedTitle, shippedMarkdown := shippedFor(stored.title)
		return syncSeeded(ctx, database, ingestSvc, claimsJSON, logger, slot, stored, shippedTitle, shippedMarkdown)
	}

	contentType := "text/markdown"
	// Server-side bootstrap seeding, no agent in the loop: cut by the
	// Markdown structure, no file.
	result, err := ingestSvc.Ingest(ctx, claimsJSON, ingest.Meta{
		Title:       title,
		ContentType: &contentType,
		Seed:        true,
	}, markdown, chunk.Markdown(markdown, seedChunkChars), nil)
	if err != nil {
		return fmt.Errorf("ingest %q: %w", title, err)
	}
	if err := recordSeeded(ctx, database, slot, result.DocumentID, markdown, markdown); err != nil {
		return err
	}

	logger.Info("seeded document", "title", title, "document_id", result.DocumentID, "chunks", result.Chunks, "owner", adminID)
	return nil
}
