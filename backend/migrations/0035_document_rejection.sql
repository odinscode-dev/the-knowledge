-- 0035_document_rejection.sql — rejecting a document that awaits approval.
--
-- A document without approved_at is a draft. It is now one of two kinds:
--   waiting   approved_at is null and rejected_at is null
--   rejected  approved_at is null and rejected_at is not null
--
-- An admin/supervisor rejects a waiting document and must say why. Rejecting
-- addresses nobody: the document is simply marked, its creator or an
-- admin/supervisor (knowledge.can_write_document, unchanged) revises it, and the
-- revision (a new version through the normal update) clears the mark, which puts
-- the document back to waiting. The reason lives on the document while it is
-- rejected; the audit log keeps every rejection with its reason for good.
--
-- Read rules are untouched: like any draft, a rejected document is visible to its
-- creator and to admin/supervisor only (documents_read).

begin;

alter table public.documents
  add column rejected_at      timestamptz,
  add column rejected_by_name text,
  add column rejected_reason  text,
  add constraint documents_rejection_consistent check (
    (rejected_at is null and rejected_by_name is null and rejected_reason is null)
    or (rejected_at is not null and approved_at is null
        and rejected_reason is not null and btrim(rejected_reason) <> '')
  );

commit;
