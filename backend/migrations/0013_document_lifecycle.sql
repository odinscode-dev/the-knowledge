-- 0013_document_lifecycle.sql — fix document_chunks_delete, which was still
-- is_admin()-only from migration 0001 and never updated when documents_delete
-- moved to creator-or-can_see_all() in migration 0007. deleting a document
-- (documents_delete) relies on "on delete cascade" from document_chunks to
-- documents — but a cascade delete still runs under the deleting role's RLS,
-- so a non-admin creator deleting their OWN document (allowed by
-- documents_delete) would have the cascade into document_chunks rejected by
-- the stricter is_admin()-only chunk policy. Found while building a document
-- delete/update path for MCP agents, not observed in
-- production — document deletion had no caller before now.
--
-- document_chunks_insert/_update already use can_write_document (creator or
-- can_see_all) for the exact same table; _delete just never got the same
-- treatment. Bring it in line.

drop policy if exists document_chunks_delete on public.document_chunks;

create policy document_chunks_delete on public.document_chunks
  for delete to authenticated using (knowledge.can_write_document(document_id));
