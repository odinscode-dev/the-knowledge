-- 0003_document_preview.sql — rendered PDF preview for DOCX/XLSX/PPTX.
--
-- A document's original file (migration 0002) stays byte-identical and is
-- what downloads always return. For DOCX/XLSX/PPTX, which the browser cannot
-- render on its own, ingest additionally converts it to PDF (internal/convert,
-- office2pdf) and stores that separately — this column points at it. PDF
-- originals need no preview (they are already inline-safe); the column stays
-- null for them, same as for any document with no stored file at all.

begin;

alter table public.documents
  add column storage_preview_path text;

commit;
