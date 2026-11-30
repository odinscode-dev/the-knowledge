-- 0014_document_attachments.sql — many-files-per-document attachments.
--
-- documents.storage_path (migration 0001/0002) is ONE original file per
-- document, tightly coupled to the ingest/update/delete lifecycle. That does
-- not cover the case an MCP agent hit while building the "Cannabis Anbau"
-- knowledge: a document may need several
-- supporting files attached after the fact — a paywalled paper's original
-- PDF kept alongside its text extract, a diagram, a scan — none of which is
-- "the" document's own file. This table is that: N attachments per document,
-- uploaded/listed/deleted independently of the document's own text/file.
--
-- Authorization follows the exact document_chunks pattern (migration 0001,
-- fixed in 0007/0013): can_access_document for read, can_write_document for
-- write — the same two SECURITY DEFINER functions, no new authorization
-- surface. Storage follows internal/storage's existing principle: service_role
-- BYPASSRLS, no storage.objects policies, visibility decided once at the
-- Postgres row level.

begin;

create table public.document_attachments (
  id              uuid primary key default gen_random_uuid(),
  document_id     uuid not null references public.documents(id) on delete cascade,
  filename        text,
  content_type    text,
  -- Object key in the "documents" bucket (internal/storage). Distinct from
  -- documents.storage_path (the parent document's own file, if any) and from
  -- docID + "-preview.pdf" (the rendered preview) — see internal/ingest's
  -- attachmentStoragePrefix, which namespaces these keys so they cannot collide.
  storage_path    text not null,
  size_bytes      bigint not null,
  created_by_name text,
  created_at      timestamptz not null default now()
);

create index document_attachments_document_idx on public.document_attachments (document_id);

alter table public.document_attachments enable row level security;

create policy document_attachments_read on public.document_attachments
  for select to authenticated using (knowledge.can_access_document(document_id));

create policy document_attachments_insert on public.document_attachments
  for insert to authenticated with check (knowledge.can_write_document(document_id));

create policy document_attachments_update on public.document_attachments
  for update to authenticated
  using (knowledge.can_write_document(document_id))
  with check (knowledge.can_write_document(document_id));

create policy document_attachments_delete on public.document_attachments
  for delete to authenticated using (knowledge.can_write_document(document_id));

grant select, insert, update, delete on public.document_attachments to authenticated;

commit;
