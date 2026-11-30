-- 0012_forced_password_change.sql — an admin-triggered password reset forces
-- the person to set their own new one on next login, before anything else.
--
-- Nothing here changes how a login identifies a person (still auth.users.email,
-- unchanged) — the "login name" the admin now types is handled entirely in
-- Go (internal/httpapi/login.go maps it to a fixed-domain synthetic email),
-- so existing accounts and existing emails keep working unchanged.
--
-- must_change_password follows the same self-service pattern as
-- update_own_display_name (migration 0006): RLS can restrict which ROWS an
-- update touches, not which COLUMNS, so a general self-update policy on
-- profiles would just as well let a caller clear their own role. A SECURITY
-- DEFINER function whose body only ever sets this one column, for auth.uid()
-- only, sidesteps that.

begin;

alter table public.profiles
  add column must_change_password boolean not null default false;

create function knowledge.clear_must_change_password() returns void
  language sql security definer set search_path = '' as $$
  update public.profiles set must_change_password = false where user_id = auth.uid()
$$;

grant execute on function knowledge.clear_must_change_password() to authenticated;

commit;
