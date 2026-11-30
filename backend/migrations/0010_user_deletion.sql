-- 0010_user_deletion.sql — allow deleting a user without touching their
-- documents. The Knowledge holds no personal data: it is a compliance/
-- company-knowledge base, and every document belongs to the company, not to
-- whoever created it. Deleting a user must therefore DETACH their documents,
-- never cascade-delete them.
--
-- documents.owner_user_id (migration 0001) referenced auth.users(id) with no
-- ON DELETE clause, so it defaulted to NO ACTION — a user who owned any
-- document could not be deleted at all (FK violation). This changes it to
-- ON DELETE SET NULL: the document keeps its title, content, chunks and its
-- text snapshots (created_by_name/approved_by_name, already plain text, not
-- FKs) — only the live owner reference is cleared. A document with no owner
-- is editable/deletable by admin/supervisor only (documents_update/_delete,
-- migration 0007, both key off owner_user_id = auth.uid()) — appropriate:
-- once nobody owns it, it is the company's alone to steward.
--
-- profiles.user_id and memberships.user_id keep ON DELETE CASCADE (migration
-- 0001) unchanged: those rows are access control, not company knowledge, so
-- they disappear with the account as intended.

begin;

alter table public.documents drop constraint documents_owner_user_id_fkey;
alter table public.documents
  add constraint documents_owner_user_id_fkey
  foreign key (owner_user_id) references auth.users(id) on delete set null;

commit;
