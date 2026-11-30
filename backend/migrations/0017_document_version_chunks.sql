-- 0017_document_version_chunks.sql — lets RestoreVersion reactivate a past
-- state without deciding new chunk boundaries at all
-- (alongside document_versions).
--
-- Before this migration, document_versions archived a version's TEXT but not
-- its CHUNKS — only a count (chunk_count). Restoring meant handing that text
-- back to Service.Update, which had to decide chunk boundaries all over
-- again: either the legacy algorithm (chunk.Split — wrong now that chunking
-- is the calling agent's decision) or, worse, no
-- agent is even present during a restore to make that decision at all.
--
-- Fix: archiveVersion now ALSO copies the document's current document_chunks
-- rows, verbatim (content only — embeddings are cheap to recompute, and
-- storing them here would double pgvector storage for history nobody
-- searches, see document_versions' own migration for why old versions are
-- deliberately not searchable), into this table, keyed to the version being
-- superseded. RestoreVersion then replays those exact chunk texts directly —
-- no chunk.Split, no chunk.ValidateChunks (this is trusted internal replay
-- of a snapshot that was itself already valid when it was live, not new
-- external input) — only re-embedding, which is a cheap, deterministic,
-- content-preserving operation, never a chunking DECISION.
--
-- A version archived before this migration existed has no rows here —
-- restoring it falls back to the pre-existing behavior (re-chunk its text
-- via the legacy algorithm) rather than failing outright.

begin;

create table public.document_version_chunks (
  version_id  uuid not null references public.document_versions(id) on delete cascade,
  chunk_index int not null,
  content     text not null,
  primary key (version_id, chunk_index)
);

alter table public.document_version_chunks enable row level security;

-- No direct document_id column here — join through document_versions for the
-- same can_access_document/can_write_document predicates document_chunks
-- itself uses (migration 0001). No update policy: like document_versions,
-- this is append-only, written once by archiveVersion and never touched
-- again. No delete policy either — cleanup happens only via the
-- document_versions row's own cascade.
create policy document_version_chunks_read on public.document_version_chunks
  for select to authenticated using (
    exists (
      select 1 from public.document_versions dv
      where dv.id = document_version_chunks.version_id
        and knowledge.can_access_document(dv.document_id)
    )
  );

create policy document_version_chunks_insert on public.document_version_chunks
  for insert to authenticated with check (
    exists (
      select 1 from public.document_versions dv
      where dv.id = document_version_chunks.version_id
        and knowledge.can_write_document(dv.document_id)
    )
  );

grant select, insert on public.document_version_chunks to authenticated;

commit;
