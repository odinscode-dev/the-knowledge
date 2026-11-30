-- 0023_groups_admin_only.sql — groups become admin/supervisor-only.
--
-- "User (can create groups)" (user1)
-- was never meant to hand out group management — the intent was always that
-- a user1 may create departments (as a pending one, awaiting approval, see
-- 0019_department_model.sql), not groups. The two rights happened to share
-- one role check since 0008. This splits them: user1 keeps department
-- creation, loses every group/membership right. create_group, groups_update/
-- delete and memberships_insert/delete all drop their user1 branch; what is
-- left is exactly the admin/supervisor (knowledge.can_see_all()) path each
-- policy already had.

begin;

create or replace function knowledge.create_group(
  p_name text, p_description text default null
) returns public.groups
  language plpgsql security definer set search_path = '' as $$
declare
  g public.groups;
begin
  if not knowledge.can_see_all() then
    raise exception 'not allowed to create groups' using errcode = '42501';
  end if;
  insert into public.groups (name, description) values (p_name, p_description) returning * into g;
  -- Admin/supervisor already see and may act on every group via
  -- can_see_all(), so no self-membership row is needed here any more (the
  -- only caller who could reach this point now is admin/supervisor).
  return g;
end;
$$;

drop policy groups_insert on public.groups;
create policy groups_insert on public.groups
  for insert to authenticated with check (knowledge.can_see_all());

drop policy groups_update on public.groups;
create policy groups_update on public.groups
  for update to authenticated
  using (knowledge.can_see_all())
  with check (knowledge.can_see_all());

drop policy groups_delete on public.groups;
create policy groups_delete on public.groups
  for delete to authenticated using (knowledge.can_see_all());

drop policy memberships_insert on public.memberships;
create policy memberships_insert on public.memberships
  for insert to authenticated with check (
    knowledge.role_of(user_id) in ('user1', 'user2') and knowledge.can_see_all()
  );

drop policy memberships_delete on public.memberships;
create policy memberships_delete on public.memberships
  for delete to authenticated using (knowledge.can_see_all());

commit;
