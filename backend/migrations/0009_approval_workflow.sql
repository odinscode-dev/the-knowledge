-- 0009_approval_workflow.sql — optional approval gate before a document becomes
-- visible: role-based approval that can be switched off, on the new role model.
--
--   Freigabe-Pflicht is a single global switch (app_settings.approval_required,
--   default off). Off = every document is visible immediately (auto-approved),
--   exactly like before. On = a new document stays a DRAFT — visible only to its
--   creator and to admin/supervisor — until an admin/supervisor approves it.
--   "Approved" is simply approved_at IS NOT NULL (columns already exist).
--
-- The draft gate lives in BOTH the documents read policy and
-- knowledge.can_access_document (which the document_chunks policies use), so a
-- draft's passages are hidden from search for the same audience as its row.

begin;

-- ---------------------------------------------------------------------------
-- Global settings: a single-row table (id is a boolean pinned to true).
-- ---------------------------------------------------------------------------
create table public.app_settings (
  id                boolean primary key default true check (id),
  approval_required boolean not null default false,
  updated_at        timestamptz not null default now()
);
insert into public.app_settings (id) values (true);

alter table public.app_settings enable row level security;
create policy app_settings_read on public.app_settings
  for select to authenticated using (true);
create policy app_settings_update on public.app_settings
  for update to authenticated using (knowledge.is_admin()) with check (knowledge.is_admin());

grant select, update on public.app_settings to authenticated;
grant all on public.app_settings to service_role;

create function knowledge.approval_required() returns boolean
  language sql stable security definer set search_path = '' as $$
  select coalesce((select approval_required from public.app_settings where id), false)
$$;

-- ---------------------------------------------------------------------------
-- Read gate: an unapproved document is a draft, visible only to its creator and
-- to admin/supervisor. The group allow-list applies on top as before.
-- ---------------------------------------------------------------------------
drop policy documents_read on public.documents;
create policy documents_read on public.documents
  for select to authenticated using (
    knowledge.can_see_all()
    or (
      (approved_at is not null or owner_user_id = auth.uid())
      and (cardinality(allowed_group_ids) = 0 or allowed_group_ids && knowledge.user_group_ids())
    )
  );

-- Same gate for chunk visibility (document_chunks policies call this).
create or replace function knowledge.can_access_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and (
        knowledge.can_see_all()
        or (
          (d.approved_at is not null or d.owner_user_id = auth.uid())
          and (cardinality(d.allowed_group_ids) = 0 or d.allowed_group_ids && knowledge.user_group_ids())
        )
      )
  )
$$;

commit;
