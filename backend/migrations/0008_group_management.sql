-- 0008_group_management.sql — role-aware group creation and allow-list cleanup.
--
-- Two things plain RLS cannot express on its own:
--
--   1. When a user1 creates a group, they must immediately become a member of
--      it (otherwise they could not manage it or publish into it — "eigens
--      angelegte Gruppen"). But memberships_insert (migration 0007) only lets a
--      user1 add members to groups they ALREADY belong to, so the very first
--      self-membership would be rejected. knowledge.create_group() does both in
--      one SECURITY DEFINER step: it checks the caller may create groups, inserts
--      the group, and — for a non-admin/supervisor — adds the caller as member.
--
--   2. documents.allowed_group_ids holds group ids in an array, which is not a
--      foreign key, so deleting a group would leave dangling ids behind. An
--      AFTER DELETE trigger scrubs the deleted id out of every document's
--      allow-list. It is SECURITY DEFINER because the deleting user (e.g. a
--      user1) has no update rights on documents they do not own.

begin;

create function knowledge.create_group(p_name text, p_kind text default 'group')
  returns public.groups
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
  insert into public.groups (name, kind) values (p_name, p_kind) returning * into g;
  -- Admin/supervisor already see and may act on every group, so an explicit
  -- membership row would be redundant. A user1 needs one to own their group.
  if not knowledge.can_see_all() then
    insert into public.memberships (user_id, group_id) values (auth.uid(), g.id);
  end if;
  return g;
end;
$$;

grant execute on function knowledge.create_group(text, text) to authenticated;

create function knowledge.scrub_deleted_group() returns trigger
  language plpgsql security definer set search_path = '' as $$
begin
  update public.documents
    set allowed_group_ids = array_remove(allowed_group_ids, old.id)
    where old.id = any (allowed_group_ids);
  return old;
end;
$$;

create trigger groups_scrub_allowlist
  after delete on public.groups
  for each row execute function knowledge.scrub_deleted_group();

-- Broaden membership reads: the original policy (migration 0001) only ever let
-- a caller see their OWN membership rows (or everything, for an admin). But a
-- user1/supervisor managing a group must be able to LIST its members — and,
-- more subtly, adding a member with INSERT ... RETURNING re-checks the SELECT
-- policy against the NEW row, whose user_id is someone else, so the insert
-- would fail for a user1 under the old policy. Now a caller also sees the
-- memberships of any group they themselves belong to.
drop policy memberships_read_self_or_admin on public.memberships;
create policy memberships_read on public.memberships
  for select to authenticated using (
    user_id = auth.uid()
    or knowledge.can_see_all()
    or group_id = any (knowledge.user_group_ids())
  );

commit;
