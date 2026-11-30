-- 0011_group_metadata_and_membership_fix.sql — admin/supervisor can never be
-- an explicit group member, plus group metadata (description, updated_at)
-- for the Groups/Departments and member DataGrid views.
--
-- Bug: memberships_insert (migration 0007) only restricted the TARGET's role
-- to user1/user2 in the user1 branch of the check; when the CALLER was
-- admin/supervisor (knowledge.can_see_all()), there was no such restriction
-- at all, so an admin could add another admin/supervisor as an explicit
-- member. Redundant and confusing: can_see_all() already grants them every
-- group regardless of membership (knowledge.create_group, migration 0008,
-- deliberately skips the self-membership insert for exactly that reason).
-- The frontend picker (MembersPanel.tsx) had the same bug independently
-- (its admin/supervisor branch did not filter by role at all) — fixed there
-- too, but the RLS fix here is what actually closes it for every caller.

begin;

delete from public.memberships m
using public.profiles p
where m.user_id = p.user_id and p.role in ('admin', 'supervisor');

drop policy memberships_insert on public.memberships;
create policy memberships_insert on public.memberships
  for insert to authenticated with check (
    knowledge.role_of(user_id) in ('user1', 'user2')
    and (
      knowledge.can_see_all()
      or (knowledge.user_role() = 'user1' and group_id = any (knowledge.user_group_ids()))
    )
  );

alter table public.groups
  add column description text,
  add column updated_at timestamptz not null default now();

-- knowledge.create_group gains an optional description. CREATE OR REPLACE
-- keeps the function's identity (same name/arg-type prefix), so the existing
-- two-argument call sites keep working unchanged.
create or replace function knowledge.create_group(
  p_name text, p_kind text default 'group', p_description text default null
) returns public.groups
  language plpgsql security definer set search_path = '' as $$
declare
  g public.groups;
begin
  if knowledge.user_role() not in ('admin', 'supervisor', 'user1') then
    raise exception 'not allowed to create groups' using errcode = '42501';
  end if;
  if p_kind not in ('group', 'department') then
    raise exception 'invalid group kind: %', p_kind using errcode = '22023';
  end if;
  insert into public.groups (name, kind, description) values (p_name, p_kind, p_description) returning * into g;
  -- Admin/supervisor already see and may act on every group, so an explicit
  -- membership row would be redundant. A user1 needs one to own their group.
  if not knowledge.can_see_all() then
    insert into public.memberships (user_id, group_id) values (auth.uid(), g.id);
  end if;
  return g;
end;
$$;

commit;
