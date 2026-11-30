-- 0043_group_audit.sql — changes to groups and to who belongs to them go into the
-- audit trail.
--
-- A membership decides which departments a person can read, so adding someone to
-- a group is an access decision, and it left no trace: departments, accounts,
-- documents, tokens and settings were audited, groups and memberships were not.
--
-- Triggers, like the department ones (0021): they run in the transaction of the
-- change and cover every path (web interface, API, MCP) with no call site to
-- forget. target_type is 'group'; the actions are create, update, delete,
-- member_add and member_remove. Name and member are snapshotted into detail, so
-- the row still reads after the group or the account is gone.
--
-- What is not logged on purpose: a membership that disappears because its group
-- or its account was deleted (the deletion is its own event, and the account is
-- deleted by GoTrue, outside any signed-in caller). A removal counts only when
-- someone is signed in and both the group and the account still exist.

begin;

create or replace function audit.group_audit() returns trigger
  language plpgsql security definer set search_path = '' as $$
begin
  if tg_op = 'INSERT' then
    perform audit.log_event('group', new.id, 'create', jsonb_build_object('name', new.name));
    return new;
  elsif tg_op = 'UPDATE' then
    if new.name is distinct from old.name or new.description is distinct from old.description then
      perform audit.log_event('group', new.id, 'update',
        jsonb_build_object('name', new.name)
        || case when new.name is distinct from old.name
                then jsonb_build_object('previous_name', old.name)
                else '{}'::jsonb end);
    end if;
    return new;
  else
    perform audit.log_event('group', old.id, 'delete', jsonb_build_object('name', old.name));
    return old;
  end if;
end;
$$;

create trigger group_audit
  after insert or update or delete on public.groups
  for each row execute function audit.group_audit();

create or replace function audit.membership_audit() returns trigger
  language plpgsql security definer set search_path = '' as $$
declare
  grp  text;
  who  text;
  mail text;
begin
  if tg_op = 'INSERT' then
    select g.name into grp from public.groups g where g.id = new.group_id;
    select coalesce(nullif(p.display_name, ''), split_part(p.email, '@', 1)), split_part(p.email, '@', 1)
      into who, mail from public.profiles p where p.user_id = new.user_id;
    perform audit.log_event('group', new.group_id, 'member_add',
      jsonb_build_object('name', grp, 'member', coalesce(who, ''), 'login', coalesce(mail, ''), 'member_id', new.user_id));
    return new;
  end if;

  if auth.uid() is null then
    return old;
  end if;
  select g.name into grp from public.groups g where g.id = old.group_id;
  select coalesce(nullif(p.display_name, ''), split_part(p.email, '@', 1)), split_part(p.email, '@', 1)
    into who, mail from public.profiles p where p.user_id = old.user_id;
  if grp is not null and who is not null then
    perform audit.log_event('group', old.group_id, 'member_remove',
      jsonb_build_object('name', grp, 'member', who, 'login', mail, 'member_id', old.user_id));
  end if;
  return old;
end;
$$;

create trigger membership_audit
  after insert or delete on public.memberships
  for each row execute function audit.membership_audit();

commit;
