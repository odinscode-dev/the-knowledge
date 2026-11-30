-- 0037_user_directory.sql — who exists, for the roles that manage groups.
--
-- profiles is readable by its owner and by admin only (0001). But supervisor and
-- user1 may put people into groups (memberships_insert), and they cannot do that
-- without finding the person: resolving a login came back "unknown user" for
-- them, and an agent could not list who exists at all. This function hands
-- admin, supervisor and user1 the directory — login, display name and role, no
-- more than the person's colleagues already see in the web UI — and everyone
-- else nothing. SECURITY DEFINER so it reads profiles past the row policy;
-- the role check is the only gate, done inside.

begin;

create or replace function knowledge.user_directory()
  returns table (user_id uuid, email text, display_name text, role text)
  language sql stable security definer set search_path = '' as $$
  select p.user_id, coalesce(p.email, ''), coalesce(p.display_name, ''), p.role
  from public.profiles p
  where knowledge.user_role() in ('admin', 'supervisor', 'user1')
$$;

revoke all on function knowledge.user_directory() from public;
grant execute on function knowledge.user_directory() to authenticated;

commit;
