-- 0007_default_open_access.sql — The Knowledge: replace the two-dimension RBAC
-- model (classification clearance AND group) with a simpler one.
--
--   Visibility: a document is visible to every authenticated user by default.
--   A non-empty allowed_group_ids restricts it to members of those groups.
--   Admins/supervisors always see everything. Empty list = public.
--
--   Publishing: anyone may create a document. If they restrict it, the chosen
--   groups must be groups they belong to (admin/supervisor: any). An empty
--   list (open) is allowed for everyone — the empty set is a subset of anything.
--
-- Account roles (global, profiles.role) replace the is_admin boolean and the
-- per-group reader/author/approver role:
--   admin      — everything, incl. user management
--   supervisor — everything admin can except user management; counts as a
--                member of ALL groups (permission bypass, not stored rows)
--   user1      — may create groups and add user1/user2 members to groups they
--                belong to; publishes only into groups they belong to
--   user2      — no group creation, no member management; publishes only into
--                groups they belong to
--
-- Documents are default-open now, not default-restrictive.

begin;

-- ---------------------------------------------------------------------------
-- Drop the RLS policies that reference columns/functions about to change or go
-- away. document_chunks policies stay: their helper functions are replaced
-- (same signatures) further down.
-- ---------------------------------------------------------------------------
drop policy if exists documents_read on public.documents;
drop policy if exists documents_insert on public.documents;
drop policy if exists documents_update on public.documents;
drop policy if exists documents_delete on public.documents;

drop policy if exists groups_insert on public.groups;
drop policy if exists groups_update on public.groups;
drop policy if exists groups_delete on public.groups;

drop policy if exists memberships_insert_admin on public.memberships;
drop policy if exists memberships_update_admin on public.memberships;
drop policy if exists memberships_delete_admin on public.memberships;

drop policy if exists classification_levels_read on public.classification_levels;

-- ---------------------------------------------------------------------------
-- profiles: account role + names; drop clearance and the is_admin boolean.
-- ---------------------------------------------------------------------------
alter table public.profiles add column role text;
update public.profiles set role = case when is_admin then 'admin' else 'user2' end;
alter table public.profiles
  alter column role set default 'user2',
  alter column role set not null,
  add constraint profiles_role_check check (role in ('admin', 'supervisor', 'user1', 'user2'));
alter table public.profiles add column first_name text;
alter table public.profiles add column last_name text;
alter table public.profiles drop column is_admin;
alter table public.profiles drop column max_clearance_rank;

-- ---------------------------------------------------------------------------
-- groups: kind distinguishes an ordinary group from a department.
-- ---------------------------------------------------------------------------
alter table public.groups
  add column kind text not null default 'group' check (kind in ('group', 'department'));

-- ---------------------------------------------------------------------------
-- memberships: no more per-group role — membership itself is the grant.
-- ---------------------------------------------------------------------------
alter table public.memberships drop column role;

-- ---------------------------------------------------------------------------
-- documents: single allow-list of groups; drop classification + the old group
-- columns. owner_user_id stays as the creator (write ownership).
-- ---------------------------------------------------------------------------
alter table public.documents add column allowed_group_ids uuid[] not null default '{}';

-- Carry the old visibility forward: company-wide -> public (empty list);
-- otherwise the union of owner group + shared groups (nulls removed).
update public.documents
set allowed_group_ids = case
  when company_wide then '{}'::uuid[]
  else array_remove(array_append(shared_with_group_ids, owner_group_id), null)
end;

drop index if exists public.documents_classification_idx;
drop index if exists public.documents_owner_group_idx;
drop index if exists public.documents_shared_with_idx;

alter table public.documents
  drop column classification_rank,
  drop column owner_group_id,
  drop column shared_with_group_ids,
  drop column company_wide;

create index documents_allowed_groups_idx on public.documents using gin (allowed_group_ids);

-- ---------------------------------------------------------------------------
-- audit.security_event: no classification tier any more — a hidden hit is now
-- simply a restricted document the caller was not allowed to see.
-- ---------------------------------------------------------------------------
alter table audit.security_event drop column highest_hidden_classification;

-- ---------------------------------------------------------------------------
-- Classification levels are gone entirely.
-- ---------------------------------------------------------------------------
drop table public.classification_levels;

-- ---------------------------------------------------------------------------
-- Helper functions. Drop the clearance/writable-group helpers; replace
-- is_admin + the can_* helpers on the new model; add the role helpers.
-- ---------------------------------------------------------------------------
drop function if exists knowledge.max_classification_rank();
drop function if exists knowledge.current_max_clearance();
drop function if exists knowledge.user_writable_group_ids();

-- role_of reads any user's role bypassing RLS. Needed because a policy that
-- inlines "select role from profiles where user_id = ..." would run that
-- subquery under the CALLER's RLS, and a non-admin can only read their OWN
-- profile row — so the lookup of a *target* user's role would come back empty
-- and the check would wrongly fail. A SECURITY DEFINER function sidesteps that.
create or replace function knowledge.role_of(target uuid) returns text
  language sql stable security definer set search_path = '' as $$
  select coalesce((select p.role from public.profiles p where p.user_id = target), 'user2')
$$;

create or replace function knowledge.user_role() returns text
  language sql stable security definer set search_path = '' as $$
  select knowledge.role_of(auth.uid())
$$;

create or replace function knowledge.is_admin() returns boolean
  language sql stable security definer set search_path = '' as $$
  select knowledge.user_role() = 'admin'
$$;

create or replace function knowledge.is_supervisor() returns boolean
  language sql stable security definer set search_path = '' as $$
  select knowledge.user_role() = 'supervisor'
$$;

create or replace function knowledge.can_see_all() returns boolean
  language sql stable security definer set search_path = '' as $$
  select knowledge.user_role() in ('admin', 'supervisor')
$$;

-- can_access_document / can_write_document keep their signatures so the
-- document_chunks policies (migration 0001) need no change.
create or replace function knowledge.can_access_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and (
        knowledge.can_see_all()
        or cardinality(d.allowed_group_ids) = 0
        or d.allowed_group_ids && knowledge.user_group_ids()
      )
  )
$$;

create or replace function knowledge.can_write_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and (knowledge.can_see_all() or d.owner_user_id = auth.uid())
  )
$$;

-- ---------------------------------------------------------------------------
-- RLS: documents — default-open read, subset-restricted publish.
-- ---------------------------------------------------------------------------
create policy documents_read on public.documents
  for select to authenticated using (
    knowledge.can_see_all()
    or cardinality(allowed_group_ids) = 0
    or allowed_group_ids && knowledge.user_group_ids()
  );

create policy documents_insert on public.documents
  for insert to authenticated with check (
    owner_user_id = auth.uid()
    and (knowledge.can_see_all() or allowed_group_ids <@ knowledge.user_group_ids())
  );

create policy documents_update on public.documents
  for update to authenticated
  using (knowledge.can_see_all() or owner_user_id = auth.uid())
  with check (
    knowledge.can_see_all()
    or (owner_user_id = auth.uid() and allowed_group_ids <@ knowledge.user_group_ids())
  );

create policy documents_delete on public.documents
  for delete to authenticated using (knowledge.can_see_all() or owner_user_id = auth.uid());

-- ---------------------------------------------------------------------------
-- RLS: groups — admin/supervisor unrestricted; user1 may create, and may
-- rename/delete groups they belong to.
-- ---------------------------------------------------------------------------
create policy groups_insert on public.groups
  for insert to authenticated with check (
    knowledge.can_see_all() or knowledge.user_role() = 'user1'
  );

create policy groups_update on public.groups
  for update to authenticated
  using (knowledge.can_see_all() or (knowledge.user_role() = 'user1' and id = any (knowledge.user_group_ids())))
  with check (knowledge.can_see_all() or (knowledge.user_role() = 'user1' and id = any (knowledge.user_group_ids())));

create policy groups_delete on public.groups
  for delete to authenticated using (
    knowledge.can_see_all() or (knowledge.user_role() = 'user1' and id = any (knowledge.user_group_ids()))
  );

-- ---------------------------------------------------------------------------
-- RLS: memberships — admin/supervisor manage anyone; user1 manages members of
-- groups they belong to, and may only add user1/user2 (never a higher role).
-- No update policy: membership carries no role to change any more.
-- ---------------------------------------------------------------------------
create policy memberships_insert on public.memberships
  for insert to authenticated with check (
    knowledge.can_see_all()
    or (
      knowledge.user_role() = 'user1'
      and group_id = any (knowledge.user_group_ids())
      and knowledge.role_of(user_id) in ('user1', 'user2')
    )
  );

create policy memberships_delete on public.memberships
  for delete to authenticated using (
    knowledge.can_see_all()
    or (knowledge.user_role() = 'user1' and group_id = any (knowledge.user_group_ids()))
  );

commit;
