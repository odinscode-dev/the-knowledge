package rlstest

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/seed"
	"github.com/odinscode-dev/the-knowledge/onboarding"
)

func sha(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])
}

type seedState struct {
	text, state, shipped, stored string
	versions                     int
}

func agentGuideState(t *testing.T) seedState {
	t.Helper()
	var s seedState
	if err := adminDB.Pool().QueryRow(ctx(), `
		select coalesce(d.text, ''), coalesce(sd.state, ''), coalesce(sd.shipped_sha, ''), coalesce(sd.stored_sha, ''),
		       (select count(*)::int from public.document_versions v where v.document_id = d.id)
		from public.documents d
		left join public.seeded_documents sd on sd.slot = 'agent_guide'
		where d.title = 'Agent Guide' and d.deleted_at is null
	`).Scan(&s.text, &s.state, &s.shipped, &s.stored, &s.versions); err != nil {
		t.Fatalf("read the agent guide: %v", err)
	}
	return s
}

// The Agent Guide follows the shipped version unless someone edited it by hand; then
// the curator reports it until someone updates the document, and that text is kept.
func TestSeed_AgentGuideFollowsTheShippedVersion(t *testing.T) {
	requireDB(t)
	fixture(t, `delete from public.seeded_documents`)
	fixture(t, `delete from public.documents where title = 'Agent Guide'`)
	newUser(t, "admin")
	ingestSvc := ingest.New(testDB, stubEmbeddingServer(t), nil, nil, nil, slog.Default(), 1000, 0, 800)
	signer := auth.NewSigner(strings.Repeat("s", 32), "test", time.Hour)
	run := func() {
		t.Helper()
		if err := seed.AgentGuide(ctx(), testDB, ingestSvc, signer, slog.Default()); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	shipped := sha(onboarding.AgentGuideMD)

	// A fresh instance: seeded, cut by its headings, recorded.
	run()
	s := agentGuideState(t)
	if sha(s.text) != shipped || s.state != "current" || s.shipped != shipped || s.stored != shipped {
		t.Fatalf("after the first seed: %+v", s)
	}
	var headingOnly int
	if err := adminDB.Pool().QueryRow(ctx(), `
		select count(*)::int from public.document_chunks c join public.documents d on d.id = c.document_id
		where d.title = 'Agent Guide' and c.content ~ '^\s*#{1,6} [^\n]*\s*$'`).Scan(&headingOnly); err != nil || headingOnly != 0 {
		t.Errorf("passages that hold only a heading: %d %v", headingOnly, err)
	}

	// An older version the server wrote, untouched since: the new one replaces it.
	fixture(t, `update public.documents set text = 'old guide' where title = 'Agent Guide'`)
	fixture(t, `update public.seeded_documents set shipped_sha = $1, stored_sha = $1 where slot = 'agent_guide'`, sha("old guide"))
	before := agentGuideState(t).versions
	run()
	s = agentGuideState(t)
	if sha(s.text) != shipped || s.state != "current" || s.versions != before+1 {
		t.Fatalf("an untouched old version must be replaced and archived: %+v (versions before %d)", s, before)
	}

	// Edited by hand while a newer version ships: left alone, reported.
	fixture(t, `update public.documents set text = 'my own rules' where title = 'Agent Guide'`)
	fixture(t, `update public.seeded_documents set shipped_sha = $1, stored_sha = $1 where slot = 'agent_guide'`, sha("old guide"))
	run()
	run()
	s = agentGuideState(t)
	if s.text != "my own rules" || s.state != "diverged" {
		t.Fatalf("a hand-edited guide must be kept and marked: %+v", s)
	}
	if _, err := curator.New(testDB, nil, curator.DefaultThresholds()).Run(ctx()); err != nil {
		t.Fatalf("curator run: %v", err)
	}
	var reported int
	if err := adminDB.Pool().QueryRow(ctx(), `
		select count(*)::int from curator.finding f join public.documents d on d.id = f.document_id
		where d.title = 'Agent Guide' and f.kind = 'seed_outdated' and f.resolved_at is null`).Scan(&reported); err != nil || reported != 1 {
		t.Fatalf("the curator must report seed_outdated once: %d %v", reported, err)
	}

	// Someone updates the document after the notice: their text stays, also when a later
	// version ships.
	fixture(t, `update public.documents set text = 'merged rules', changed_at = now() + interval '1 second' where title = 'Agent Guide'`)
	run()
	s = agentGuideState(t)
	if s.text != "merged rules" || s.state != "current" || s.stored != sha("merged rules") || s.shipped != shipped {
		t.Fatalf("an update after the notice is the decision: %+v", s)
	}
	run()
	fixture(t, `update public.seeded_documents set shipped_sha = 'an older release' where slot = 'agent_guide'`)
	run()
	if s = agentGuideState(t); s.text != "merged rules" || s.state != "diverged" {
		t.Fatalf("a kept text of one's own must not be written over by a later version: %+v", s)
	}

	// No record yet (an installation from before): a text no release shipped counts as
	// edited; the shipped text itself is just recorded.
	fixture(t, `delete from public.seeded_documents`)
	run()
	if s = agentGuideState(t); s.text != "merged rules" || s.state != "diverged" {
		t.Fatalf("without a record, an unknown text is kept: %+v", s)
	}
	fixture(t, `delete from public.seeded_documents`)
	fixture(t, `update public.documents set text = $1 where title = 'Agent Guide'`, onboarding.AgentGuideMD)
	run()
	if s = agentGuideState(t); s.state != "current" || s.stored != shipped {
		t.Fatalf("without a record, the shipped text is recorded: %+v", s)
	}
}
