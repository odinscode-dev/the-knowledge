-- 0034_app_role.sql — the backend's own database role.
--
-- Until now the backend connected as Supabase's `postgres`: owner of every
-- object, BYPASSRLS, CREATEROLE, member of service_role, pg_read_all_data and
-- supabase_privileged_role. A bug that lets user-controlled SQL run on the
-- backend's connection then reaches every schema (the password hashes in
-- auth.users included), can change policies and tables, and can create roles.
--
-- ks_app is what the running server uses instead. It owns nothing, cannot run
-- DDL, cannot create roles, and holds exactly the grants below:
--
--   * `authenticated` — SET ROLE only, no inherited privileges. This is how
--     db.WithUser puts a request under RLS (set_config('role', ...)).
--   * BYPASSRLS — for the few statements that deliberately run outside a
--     user's context (tokens, audit, the security shadow query, seeding).
--     Table grants, not RLS, are what bound those; the list is deliberately
--     short and per column where the table holds content.
--
-- The login is created here WITHOUT a password. The password lives in the
-- environment (KS_APP_DB_PASSWORD), never in a migration file: `knowledge-server
-- migrate` sets it after the migrations ran (internal/migrate/approle.go).
--
-- MAINTENANCE: a new statement on db.Pool() (the connection's own role, not
-- WithUser) needs its grant here or in a later migration. The RLS suite runs as
-- ks_app, so a missing grant fails a test instead of production.

begin;

do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'ks_app') then
    create role ks_app login nosuperuser nocreatedb nocreaterole noinherit bypassrls;
  end if;
end
$$;

-- Same lookup path the Supabase `postgres` role has (pgvector lives in public,
-- extensions in `extensions`); the search shadow query uses the <=> operator.
alter role ks_app set search_path = public, extensions;

-- Switch into `authenticated` per request, and only that: inherit false keeps
-- its table privileges out of the login's own (Pool()) statements.
grant authenticated to ks_app with inherit false, set true;

grant usage on schema public, knowledge, auth_admin, audit to ks_app;

-- Accounts. Reads for the password-change gate, the profile check in
-- internal/auth and the security alerts; the insert is the bootstrap admin.
grant select, insert on public.profiles to ks_app;
grant select, update on public.app_settings to ks_app;
grant select on public.schema_migrations to ks_app;

-- The search shadow query (internal/search) counts matches the caller may not
-- see, and the seeds ask whether a guide document exists: identifiers, the
-- title and the search columns — never the text.
grant select (id, title, valid, valid_from, valid_until) on public.documents to ks_app;
grant select (document_id, fts, embedding) on public.document_chunks to ks_app;
grant select on public.document_departments, public.departments, public.department_groups to ks_app;

-- Tokens, search history and statistics, the off-site backup target.
grant select, insert, update, delete on
  auth_admin.mcp_tokens,
  auth_admin.search_history,
  auth_admin.search_term_daily,
  auth_admin.backup_target
to ks_app;

-- Audit: the log is written through audit.log_event (SECURITY DEFINER) and only
-- read directly; security events are appended by the shadow query.
grant select on audit.event to ks_app;
grant select, insert on audit.security_event to ks_app;
grant execute on function audit.log_event(text, uuid, text, jsonb) to ks_app;

-- Size of the stored files for the admin overview. storage.objects belongs to
-- Supabase Storage's own role, so it is read by a definer function that returns
-- two numbers instead of granting the table.
create or replace function knowledge.storage_usage(out file_count bigint, out size_bytes bigint)
  language sql stable security definer set search_path = '' as $$
  select count(*)::bigint, coalesce(sum((metadata->>'size')::bigint), 0)::bigint
  from storage.objects
$$;
revoke all on function knowledge.storage_usage() from public;
grant execute on function knowledge.storage_usage() to ks_app;

commit;
