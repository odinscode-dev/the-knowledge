-- 0015_document_versions.sql — stop Service.Update from destroying a
-- document's previous content unrecoverably.
--
-- Before this migration, public.documents never stored the raw text it was
-- chunked from at all — only the derived, overlapping document_chunks rows
-- existed, and Update() replaced ALL of them (delete+insert, same
-- transaction) with no trace of what was there before. A correction (even an
-- accidental one) was unrecoverable except via a full database backup.
--
-- Fix, in two parts:
--
-- 1. documents.text: the exact text last used to (re)chunk the document. Set
--    at Ingest and every Update from here on — this is also what
--    document_versions.text below is populated FROM going forward, and
--    incidentally closes a gap
--    (documentsReindexAllHandler could not cover JSON/MCP-ingested documents
--    because their original text was never stored anywhere) for every
--    document written after this migration.
--
--    NULL for a document ingested before this column existed and never
--    updated since — its content_type/text is only known to the extent its
--    current chunks still represent it. Service.Update falls back to
--    reconstructing an approximate version from those chunks the first time
--    such a document is edited (document_versions.text_is_approximate below)
--    rather than silently pretending it is exact.
--
-- 2. document_versions: an APPEND-ONLY history table (the ticket's own
--    suggested alternative to delete+insert) — one row per state a document
--    had BEFORE it was overwritten. Service.Update inserts one row here,
--    with the state it is about to replace, in the same transaction as the
--    replace itself, so the two can never drift apart (either both happen or
--    neither does). Ingest() creates nothing here: there is nothing to
--    supersede yet on creation.
--
-- Deliberately out of scope here:
--   * Old versions are NOT re-embedded/re-indexed — document_chunks only ever
--     holds the CURRENT version. Making history searchable would mean
--     re-embedding every past version forever and cluttering search results
--     with superseded content, for a "recover/audit" need that reading a
--     specific version directly already satisfies.
--   * GraphRAG entities/relations are not versioned — they are a derived
--     extraction FROM the text, not a second source of truth; the archived
--     text is enough to re-derive them if ever needed. Versioning the graph
--     itself would need its own parallel snapshot mechanism and belongs in a
--     separate ticket if ever wanted.
--   * valid_from/valid_until (the document's own validity window) is
--     untouched by any of this — it still governs only the current version,
--     same as before.

begin;

alter table public.documents add column text text;

comment on column public.documents.text is
  'Full raw text this document was last chunked from. NULL for a document '
  'ingested before this column existed (migration 0015) and never updated '
  'since — document_chunks remains the source of truth for search either way.';

create table public.document_versions (
  id                   uuid primary key default gen_random_uuid(),
  document_id          uuid not null references public.documents(id) on delete cascade,
  -- Sequential per document, starting at 1; allocated by Service.Update as
  -- max(version_number)+1 within the same transaction as the insert, so no
  -- separate sequence object is needed.
  version_number       int not null,
  title                text not null,
  content_type         text,
  text                 text,
  -- True when text was reconstructed by joining this version's chunks
  -- (documents.text was NULL at archive time — a pre-migration document's
  -- first edit) rather than copied from an authoritative documents.text
  -- value. A joined reconstruction may contain duplicated overlap text and
  -- lost paragraph boundaries — good enough for audit/recovery context, not
  -- guaranteed byte-exact.
  text_is_approximate  boolean not null default false,
  chunk_count          int not null default 0,
  -- Whoever authored THIS version's content — copied from the document's own
  -- changed_by_name (or created_by_name, if this was the first edit) at the
  -- moment it got superseded, since that is the only record of who wrote it.
  changed_by_name      text,
  superseded_at        timestamptz not null default now(),
  unique (document_id, version_number)
);

create index document_versions_document_idx on public.document_versions (document_id, version_number desc);

alter table public.document_versions enable row level security;

-- Same two SECURITY DEFINER functions as document_chunks/document_attachments
-- (migrations 0001/0007/0014) — no new authorization surface. No update/delete
-- policy on purpose: history is append-only, matching the table's own name.
create policy document_versions_read on public.document_versions
  for select to authenticated using (knowledge.can_access_document(document_id));

create policy document_versions_insert on public.document_versions
  for insert to authenticated with check (knowledge.can_write_document(document_id));

grant select, insert on public.document_versions to authenticated;

commit;
