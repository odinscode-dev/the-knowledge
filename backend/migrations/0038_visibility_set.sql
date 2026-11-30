-- 0038_visibility_set.sql — who may see a document, worked out once per query.
--
-- Every read policy asked "may this caller see this document?" through
-- knowledge.can_access_document(document_id), one function call per row. That is
-- a SECURITY DEFINER SQL function, which Postgres cannot inline, so a search
-- called it once per chunk for every reference to document_chunks in the plan:
-- about 1.1 s at 4,200 chunks for an admin and several seconds for an ordinary
-- user, growing linearly with the corpus. The same plan also kept Postgres from
-- using the vector index.
--
-- knowledge.visible_document_ids() returns the set of visible document ids once
-- per statement, from the same rules as before: admin and supervisor see
-- everything; everyone else sees a document that is approved or their own and
-- lies in a department that is `public`, is their own pending draft, or is
-- attached to a group they belong to. The policies test membership in that set
-- (`id in (select f())` becomes a hashed subplan, one lookup per row) and keep
-- the role check as an initplan (`(select can_see_all())`, once per statement).
-- Both shapes matter: without the parentheses the call runs per row again, and
-- `exists (select 1 from f() ...)` is correlated and does too.
--
-- SECURITY DEFINER so it reads the join tables and documents past their own row
-- policies (no recursion); the caller's identity comes from auth.uid(), never
-- from an argument. STABLE is required, a volatile function is never hashed.
-- can_access_document and document_visible_via_department stay: the write
-- policies and can_write_document still use them.

begin;

-- Own drafts are found by owner; there was no index for it.
create index if not exists documents_owner_user_idx on public.documents (owner_user_id);

create or replace function knowledge.visible_document_ids() returns setof uuid
  language sql stable security definer set search_path = '' as $$
  with me as (
    select auth.uid() as uid,
           knowledge.can_see_all() as all_docs,
           knowledge.user_group_ids() as gids
  ),
  vis_dept as (
    select dept.id
    from public.departments dept, me
    where dept.system_slug = 'public'
       -- Creator of a still-pending department sees its documents.
       or (dept.status = 'pending' and dept.owner_user_id = me.uid)
       -- A group the caller belongs to grants access to this department.
       or exists (
         select 1 from public.department_groups dg
         where dg.department_id = dept.id and dg.group_id = any (me.gids)
       )
  )
  -- admin/supervisor: everything
  select d.id from public.documents d, me where me.all_docs
  union
  -- everyone else: a document in a visible department, approved or their own
  select d.id
  from me
  join public.document_departments dd on dd.department_id in (select id from vis_dept)
  join public.documents d on d.id = dd.document_id
  where not me.all_docs
    and (d.approved_at is not null or d.owner_user_id = me.uid)
$$;

revoke all on function knowledge.visible_document_ids() from public;
grant execute on function knowledge.visible_document_ids() to authenticated, ks_app;

drop policy documents_read on public.documents;
create policy documents_read on public.documents
  for select to authenticated using (
    (select knowledge.can_see_all())
    or id in (select knowledge.visible_document_ids())
  );

drop policy document_chunks_read on public.document_chunks;
create policy document_chunks_read on public.document_chunks
  for select to authenticated using (
    (select knowledge.can_see_all())
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_departments_read on public.document_departments;
create policy document_departments_read on public.document_departments
  for select to authenticated using (
    (select knowledge.can_see_all())
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_attachments_read on public.document_attachments;
create policy document_attachments_read on public.document_attachments
  for select to authenticated using (
    (select knowledge.can_see_all())
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_versions_read on public.document_versions;
create policy document_versions_read on public.document_versions
  for select to authenticated using (
    (select knowledge.can_see_all())
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_version_chunks_read on public.document_version_chunks;
create policy document_version_chunks_read on public.document_version_chunks
  for select to authenticated using (
    (select knowledge.can_see_all())
    or exists (
      select 1 from public.document_versions dv
      where dv.id = version_id
        and dv.document_id in (select knowledge.visible_document_ids())
    )
  );

commit;
