-- 0022_drop_group_kind.sql — remove the vestigial groups.kind column.
--
-- Since 0019 departments are their own table (public.departments), and the
-- former kind='department' groups were migrated into it and deleted (0019). The
-- kind column on public.groups is now dead and misleading: a kind='department'
-- group has nothing to do with the departments table. Groups are simply people
-- groups that attach to departments (department_groups). This drops the column
-- and reshapes knowledge.create_group to no longer take a kind.

begin;

-- Both overloads carry the kind concept: (text, text) from 0008 = (name, kind),
-- and (text, text, text) from 0011 = (name, kind, description). Drop both, then
-- recreate a single (name, description) function with the same body minus kind.
drop function if exists knowledge.create_group(text, text, text);
drop function if exists knowledge.create_group(text, text);

create function knowledge.create_group(
  p_name text, p_description text default null
) returns public.groups
  language plpgsql security definer set search_path = '' as $$
declare
  g public.groups;
begin
  if knowledge.user_role() not in ('admin', 'supervisor', 'user1') then
    raise exception 'not allowed to create groups' using errcode = '42501';
  end if;
  insert into public.groups (name, description) values (p_name, p_description) returning * into g;
  -- Admin/supervisor already see and may act on every group, so an explicit
  -- membership row would be redundant. A user1 needs one to own their group.
  if not knowledge.can_see_all() then
    insert into public.memberships (user_id, group_id) values (auth.uid(), g.id);
  end if;
  return g;
end;
$$;
grant execute on function knowledge.create_group(text, text) to authenticated;

-- Drops the column together with its default and check constraint.
alter table public.groups drop column kind;

commit;
