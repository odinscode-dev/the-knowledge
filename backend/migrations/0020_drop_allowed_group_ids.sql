-- 0020_drop_allowed_group_ids.sql — The Knowledge: closing cleanup of the
-- department model.
--
-- Migration 0019 introduced departments and switched RLS to them, but left
-- documents.allowed_group_ids in place (ignored by RLS) so the not-yet-migrated
-- write paths kept compiling until they were moved over. Those are
-- done and deployed, so this migration is the contract step of the
-- expand/contract:
--
--   1. Enforce the exclusivity rule 0019 described but deferred here: a document
--      is public XOR orphan XOR filed under one-or-more real departments. public
--      and orphan are each exclusive with everything; real departments coexist
--      with each other (OR-visibility). Kept as an AFTER INSERT reconciliation
--      trigger, NOT a rejecting constraint, so the incremental assign/unassign
--      API (add-before-remove) keeps working without a caller ever seeing a
--      transient public+real state rejected.
--   2. Enforce the "every document has >=1 department" rule as a deferred
--      constraint trigger — the document row and its first department row are
--      inserted separately in the same transaction (ingest.go), so the check
--      must run at COMMIT, not per statement.
--   3. Drop documents.allowed_group_ids and its index. No policy or function
--      still references the column; RLS reads
--      visibility through document_departments since 0019.
--
-- The normalization below makes the migration self-correcting on databases
-- where documents were restricted or orphaned before.

begin;

-- ---------------------------------------------------------------------------
-- 1. Exclusivity: public/orphan never coexist with anything else.
-- ---------------------------------------------------------------------------
create or replace function knowledge.document_departments_enforce_exclusive() returns trigger
  language plpgsql security definer set search_path = '' as $$
declare
  new_slug text;
begin
  select system_slug into new_slug from public.departments where id = new.department_id;
  if new_slug = 'public' then
    -- public is visible to everyone; it cannot share a document with any other
    -- department. Filing a document as public drops all its other departments.
    delete from public.document_departments
      where document_id = new.document_id and department_id <> new.department_id;
  elsif new_slug is null then
    -- a real department: it evicts the reserved public/orphan buckets, but
    -- coexists with other real departments (a document may be filed under many).
    delete from public.document_departments
      where document_id = new.document_id
        and department_id in (
          select id from public.departments where system_slug in ('public', 'orphan')
        );
  end if;
  -- new_slug = 'orphan' is only ever inserted by the orphan safety triggers, at
  -- a moment when the document has no other department; nothing to reconcile.
  return null;
end;
$$;
create trigger document_departments_enforce_exclusive
  after insert on public.document_departments
  for each row execute function knowledge.document_departments_enforce_exclusive();

-- One-time normalization of any pre-existing exclusivity violation (none on
-- prod). Delete public/orphan rows for documents that also have a real
-- department; then delete orphan rows for documents that also have public. This
-- never empties a document (a kept row always remains), so the orphan safety
-- trigger does not fire.
delete from public.document_departments dd
  using public.departments d
  where dd.department_id = d.id
    and d.system_slug in ('public', 'orphan')
    and exists (
      select 1
      from public.document_departments dd2
      join public.departments d2 on d2.id = dd2.department_id
      where dd2.document_id = dd.document_id and d2.system_slug is null
    );
delete from public.document_departments dd
  using public.departments d
  where dd.department_id = d.id
    and d.system_slug = 'orphan'
    and exists (
      select 1
      from public.document_departments dd2
      join public.departments d2 on d2.id = dd2.department_id
      where dd2.document_id = dd.document_id and d2.system_slug = 'public'
    );

-- ---------------------------------------------------------------------------
-- 2. Every document must belong to at least one department (checked at commit).
-- ---------------------------------------------------------------------------
create or replace function knowledge.documents_require_department() returns trigger
  language plpgsql security definer set search_path = '' as $$
begin
  if not exists (
    select 1 from public.document_departments where document_id = new.id
  ) then
    raise exception 'document % must belong to at least one department', new.id
      using errcode = '23514';
  end if;
  return null;
end;
$$;
create constraint trigger documents_require_department
  after insert on public.documents
  deferrable initially deferred
  for each row execute function knowledge.documents_require_department();

-- ---------------------------------------------------------------------------
-- 3. Drop the now-vestigial column (and its GIN index).
-- ---------------------------------------------------------------------------
drop index if exists public.documents_allowed_groups_idx;
alter table public.documents drop column allowed_group_ids;

commit;
