-- 0002_document_files.sql — raw file persistence for documents.
--
-- documents.storage_path already existed (migration 0001) but nothing wrote or
-- read it. This adds the two columns needed to serve a file back correctly
-- (content type for the response header, filename for Content-Disposition) and
-- the Supabase Storage bucket itself.
--
-- Apply AFTER storage-api has started at least once (it bootstraps its own
-- `storage` schema on first boot, the same way GoTrue bootstraps `auth`).
--
-- Authorization model: the backend is the ONLY caller of storage-api, using a
-- self-minted service_role token (internal/storage). service_role has
-- BYPASSRLS in the Supabase Postgres image, so no storage.objects policies are
-- defined here on purpose — visibility is decided once, by the existing
-- documents RLS (migration 0001), the same way search and ingest already work.
-- Two authorization surfaces for the same fact would drift from each other.

begin;

alter table public.documents
  add column storage_content_type text,
  add column storage_filename text;

insert into storage.buckets (id, name, public)
values ('documents', 'documents', false)
on conflict (id) do nothing;

commit;
