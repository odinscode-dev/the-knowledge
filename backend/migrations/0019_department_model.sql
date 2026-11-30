-- 0019_department_model.sql — The Knowledge: make departments the central
-- category + visibility axis.
--
-- Replaces the overloaded documents.allowed_group_ids (which answered BOTH
-- "where does this belong" and "who may see it") with an explicit model:
--
--   document ⇄ departments   (n:m, document_departments)
--   department ⇄ groups      (n:m, department_groups — which groups may access)
--   user ⇄ groups            (memberships, unchanged)
--
-- Visibility flows document → department → group → membership. A document is
-- visible to a non-admin when it shares a department with one the caller's
-- groups grant access to, OR it sits in the reserved `public` department.
--
-- Two reserved departments, identified by a STABLE system_slug (never by their
-- display name, which stays freely renameable):
--   public — visible to everyone with TK access (Rundschreiben).
--   orphan — visible only to admin/supervisor; holds documents that lost their
--            last real department, until they are reassigned. This is the
--            elegant fix for the old scrub_deleted_group() bug, where deleting
--            the sole restricting group silently made a document PUBLIC.
--
-- The three states are mutually exclusive: public XOR orphan XOR (>=1 real
-- department). That invariant, plus the NOT-NULL "every document has >=1
-- department" rule and the drop of allowed_group_ids, are DEFERRED to 0020
-- (the closing cleanup) — this migration is expand/contract: it adds the new
-- model and switches RLS to it, but leaves allowed_group_ids in place (now
-- ignored by RLS) so the not-yet-migrated write paths keep compiling until
-- they are moved over.
--
-- Existing kind='department' groups move to the new table; a membership to
-- such a group cascades away with the moved group row (intentional).

begin;

-- ---------------------------------------------------------------------------
-- departments: a category + visibility unit with its own lifecycle. Kept
-- separate from `groups` (which are now purely membership buckets that get
-- attached to departments) because the two concepts have genuinely diverged.
-- ---------------------------------------------------------------------------
create table public.departments (
  id             uuid primary key default gen_random_uuid(),
  name           text not null unique,
  description    text,
  -- Stable identifier for the reserved departments; null for normal ones.
  -- Logic keys off this, never off `name`, so display names stay renameable.
  system_slug    text unique check (system_slug in ('public', 'orphan')),
  -- A user1-created department starts pending (visible only to its creator)
  -- until an admin/supervisor approves it and attaches access groups.
  status         text not null default 'approved' check (status in ('pending', 'approved')),
  owner_user_id  uuid references auth.users(id) on delete set null,
  created_at     timestamptz not null default now(),
  updated_at     timestamptz not null default now(),
  -- Reserved departments are always approved and have no owner.
  constraint departments_reserved_approved
    check (system_slug is null or (status = 'approved' and owner_user_id is null))
);
alter table public.departments enable row level security;
grant select, insert, update, delete on public.departments to authenticated;

-- Which groups may access a department (grants visibility to its documents).
create table public.department_groups (
  department_id  uuid not null references public.departments(id) on delete cascade,
  group_id       uuid not null references public.groups(id) on delete cascade,
  primary key (department_id, group_id)
);
alter table public.department_groups enable row level security;
grant select, insert, delete on public.department_groups to authenticated;

-- Which departments a document belongs to.
create table public.document_departments (
  document_id    uuid not null references public.documents(id) on delete cascade,
  department_id  uuid not null references public.departments(id) on delete cascade,
  primary key (document_id, department_id)
);
alter table public.document_departments enable row level security;
grant select, insert, delete on public.document_departments to authenticated;

-- Fast "which documents are in department X" and "which departments is doc Y in".
create index document_departments_department_idx on public.document_departments (department_id);

-- ---------------------------------------------------------------------------
-- Seed the reserved departments (migration runs as superuser, bypasses RLS).
-- ---------------------------------------------------------------------------
insert into public.departments (name, description, system_slug, status) values
  ('Public', 'Für alle mit Zugang zur Wissensdatenbank sichtbar.', 'public', 'approved'),
  ('Unassigned', 'Verwaiste Dokumente ohne Department — nur für Admin/Supervisor, bis neu zugewiesen.', 'orphan', 'approved');

-- ---------------------------------------------------------------------------
-- Visibility helper: is this document visible to the current caller by virtue
-- of its department membership? SECURITY DEFINER, so it reads the join tables
-- regardless of their own RLS (no recursion — it never touches `documents`).
-- ---------------------------------------------------------------------------
create or replace function knowledge.document_visible_via_department(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1
    from public.document_departments dd
    join public.departments dept on dept.id = dd.department_id
    where dd.document_id = doc_id
      and (
        dept.system_slug = 'public'
        -- Creator of a still-pending department sees its documents.
        or (dept.status = 'pending' and dept.owner_user_id = auth.uid())
        -- A group the caller belongs to grants access to this department.
        or exists (
          select 1 from public.department_groups dg
          where dg.department_id = dept.id
            and dg.group_id = any (knowledge.user_group_ids())
        )
      )
  )
$$;

-- Rewrite can_access_document: same draft gate (approved OR owner) as before
-- (migration 0009), but the group allow-list is
-- replaced by department-based visibility. The `orphan` department matches
-- none of the branches above, so an orphaned document is invisible to
-- non-admins — exactly the intended holding state.
create or replace function knowledge.can_access_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and (
        knowledge.can_see_all()
        or (
          (d.approved_at is not null or d.owner_user_id = auth.uid())
          and knowledge.document_visible_via_department(d.id)
        )
      )
  )
$$;

-- Create a department. Mirrors knowledge.create_group: admin/supervisor/user1
-- may create; a user1's department starts pending and owned by them, an
-- admin/supervisor's is immediately approved and ownerless.
create or replace function knowledge.create_department(p_name text, p_description text default null)
  returns public.departments
  language plpgsql security definer set search_path = '' as $$
declare
  d public.departments;
begin
  if knowledge.user_role() not in ('admin', 'supervisor', 'user1') then
    raise exception 'not allowed to create departments' using errcode = '42501';
  end if;
  insert into public.departments (name, description, owner_user_id, status)
    values (
      p_name,
      p_description,
      case when knowledge.can_see_all() then null else auth.uid() end,
      case when knowledge.can_see_all() then 'approved' else 'pending' end
    )
    returning * into d;
  return d;
end;
$$;

-- ---------------------------------------------------------------------------
-- RLS policies for the new tables.
-- ---------------------------------------------------------------------------

-- departments: a caller sees the reserved `public` department, any approved
-- department a group of theirs is attached to, and their own pending ones.
-- `orphan` and other-people's pending departments stay admin/supervisor-only.
create policy departments_read on public.departments
  for select to authenticated using (
    knowledge.can_see_all()
    or system_slug = 'public'
    or owner_user_id = auth.uid()
    or (
      status = 'approved' and system_slug is null and exists (
        select 1 from public.department_groups dg
        where dg.department_id = id and dg.group_id = any (knowledge.user_group_ids())
      )
    )
  );

create policy departments_insert on public.departments
  for insert to authenticated with check (
    knowledge.can_see_all()
    or (knowledge.user_role() = 'user1' and owner_user_id = auth.uid() and status = 'pending' and system_slug is null)
  );

-- Creator manages their own pending department; admin/supervisor manage all.
-- Reserved departments are never touched here (system_slug guard).
create policy departments_update on public.departments
  for update to authenticated
  using (
    knowledge.can_see_all()
    or (owner_user_id = auth.uid() and status = 'pending' and system_slug is null)
  )
  with check (
    knowledge.can_see_all()
    or (owner_user_id = auth.uid() and status = 'pending' and system_slug is null)
  );

create policy departments_delete on public.departments
  for delete to authenticated using (
    system_slug is null and (
      knowledge.can_see_all()
      or (owner_user_id = auth.uid() and status = 'pending')
    )
  );

-- department_groups: readable for your own groups' attachments; only
-- admin/supervisor wire groups to departments (refined for user1 later).
create policy department_groups_read on public.department_groups
  for select to authenticated using (
    knowledge.can_see_all() or group_id = any (knowledge.user_group_ids())
  );
create policy department_groups_insert on public.department_groups
  for insert to authenticated with check (knowledge.can_see_all());
create policy department_groups_delete on public.department_groups
  for delete to authenticated using (knowledge.can_see_all());

-- document_departments: readable when you may read the document; writable when
-- you may write the document AND may use the target department (it is public,
-- yours-pending, or a group of yours is attached). admin/supervisor bypass.
create policy document_departments_read on public.document_departments
  for select to authenticated using (
    knowledge.can_see_all() or knowledge.can_access_document(document_id)
  );
create policy document_departments_insert on public.document_departments
  for insert to authenticated with check (
    knowledge.can_see_all()
    or (
      knowledge.can_write_document(document_id)
      and exists (
        select 1 from public.departments dept
        where dept.id = department_id
          and (
            dept.system_slug = 'public'
            or (dept.status = 'pending' and dept.owner_user_id = auth.uid())
            or exists (
              select 1 from public.department_groups dg
              where dg.department_id = dept.id and dg.group_id = any (knowledge.user_group_ids())
            )
          )
      )
    )
  );
create policy document_departments_delete on public.document_departments
  for delete to authenticated using (
    knowledge.can_see_all() or knowledge.can_write_document(document_id)
  );

-- ---------------------------------------------------------------------------
-- Rewrite the documents policies to drop the allowed_group_ids allow-list.
-- Read now uses department visibility; insert/update keep the owner gate but
-- no longer check the (now-vestigial) allowed_group_ids column.
-- ---------------------------------------------------------------------------
drop policy documents_read on public.documents;
create policy documents_read on public.documents
  for select to authenticated using (
    knowledge.can_see_all()
    or (
      (approved_at is not null or owner_user_id = auth.uid())
      and knowledge.document_visible_via_department(id)
    )
  );

drop policy documents_insert on public.documents;
create policy documents_insert on public.documents
  for insert to authenticated with check (
    owner_user_id = auth.uid()
  );

drop policy documents_update on public.documents;
create policy documents_update on public.documents
  for update to authenticated
  using (knowledge.can_see_all() or owner_user_id = auth.uid())
  with check (knowledge.can_see_all() or owner_user_id = auth.uid());

-- ---------------------------------------------------------------------------
-- Orphan handling — replaces the old scrub_deleted_group() auto-publish bug.
-- ---------------------------------------------------------------------------

-- When a real department is deleted: any document whose ONLY department was
-- this one moves to `orphan` (never becomes public). Reserved departments
-- cannot be deleted at all. Runs BEFORE the FK cascade removes the join rows.
create or replace function knowledge.department_before_delete() returns trigger
  language plpgsql security definer set search_path = '' as $$
begin
  if old.system_slug is not null then
    raise exception 'cannot delete reserved department %', old.system_slug using errcode = '42501';
  end if;
  insert into public.document_departments (document_id, department_id)
    select dd.document_id, (select id from public.departments where system_slug = 'orphan')
    from public.document_departments dd
    where dd.department_id = old.id
      and not exists (
        select 1 from public.document_departments dd2
        where dd2.document_id = dd.document_id and dd2.department_id <> old.id
      )
    on conflict do nothing;
  return old;
end;
$$;
create trigger departments_before_delete before delete on public.departments
  for each row execute function knowledge.department_before_delete();

-- Safety net for manual unassignment: if removing a department link leaves a
-- (still-existing) document with zero departments, put it in `orphan` — a
-- document must never fall out of every department into invisibility. NOTE for
-- the reassignment API: add the new department BEFORE removing the old
-- one, so this never bounces a document through `orphan` mid-reassign.
create or replace function knowledge.document_departments_after_delete() returns trigger
  language plpgsql security definer set search_path = '' as $$
begin
  if exists (select 1 from public.documents where id = old.document_id)
     and not exists (select 1 from public.document_departments where document_id = old.document_id) then
    insert into public.document_departments (document_id, department_id)
      values (old.document_id, (select id from public.departments where system_slug = 'orphan'))
      on conflict do nothing;
  end if;
  return old;
end;
$$;
create trigger document_departments_after_delete after delete on public.document_departments
  for each row execute function knowledge.document_departments_after_delete();

-- The old group-deletion scrub is obsolete: allowed_group_ids no longer gates
-- visibility, and group→department detachment is handled by the
-- department_groups FK cascade. Drop the trigger and its function.
drop trigger if exists groups_scrub_allowlist on public.groups;
drop function if exists knowledge.scrub_deleted_group();

-- ---------------------------------------------------------------------------
-- Data migration.
-- ---------------------------------------------------------------------------

-- Move the 4 existing kind='department' groups into the new table (same ids,
-- approved, ownerless). Then delete those group rows — their memberships
-- (the single Alganize membership) cascade away, which is intended: direct
-- department membership no longer exists; access flows through groups.
insert into public.departments (id, name, description, status, created_at)
  select id, name, description, 'approved', created_at
  from public.groups where kind = 'department';
delete from public.groups where kind = 'department';

-- Every existing document is currently public → put them all in `public`.
insert into public.document_departments (document_id, department_id)
  select d.id, (select id from public.departments where system_slug = 'public')
  from public.documents d
  on conflict do nothing;

commit;
