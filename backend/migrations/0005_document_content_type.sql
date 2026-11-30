-- 0005_document_content_type.sql — logical content type, independent of file
-- storage.
--
-- storage_content_type (migration 0002) is the MIME type of a STORED FILE —
-- nil whenever a document has no original file, which is always true for the
-- JSON-body ingest path (agents/MCP: text only, no upload). That path already
-- accepts a caller-declared content_type in its request body, but until now
-- nothing persisted it, so a document ingested as Markdown via MCP could never
-- be told apart from plain extracted prose by the frontend's Markdown-gating
-- check.
--
-- content_type is the caller's declared logical type regardless of ingest
-- path; storage_content_type remains the separate, file-specific fact.

begin;

alter table public.documents
  add column content_type text;

commit;
