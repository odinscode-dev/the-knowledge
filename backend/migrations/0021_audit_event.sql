-- 0021_audit_event.sql — The Knowledge: a queryable write-audit trail over
-- documents and departments.
--
-- Before this, the only audit schema (audit.security_event, 0001) covered only
-- shadow-query detection, and a deleted document left no trace at all. This adds
-- a general audit.event that records who did what to which document/department,
-- when — human-readable, and surviving the deletion of both the actor's account
-- and the target itself.
--
-- Design (see the ticket for the full rationale):
--   * target_id has NO cascading FK — the whole point is that a delete's own
--     audit row must outlive the deleted row.
--   * actor_name and the target's name/title are SNAPSHOT into the row at write
--     time, so the log stays readable after the account or target is gone.
--   * Writes go through the SECURITY DEFINER function audit.log_event, callable
--     by `authenticated`, so the insert is atomic inside the caller's own
--     RLS-scoped operation transaction without granting the caller any direct
--     access to the deny-all audit table. A failed audit write rolls the whole
--     operation back (strict — a compliance log may not have gaps).
--   * Reads are admin-only, via the privileged pool (bypassing the deny-all
--     RLS), gated by an explicit is_admin check in the MCP tool handler — same
--     pattern as securityAlertsHandler.

begin;

create table audit.event (
  id               uuid primary key default gen_random_uuid(),
  occurred_at      timestamptz not null default now(),
  supabase_user_id uuid,
  -- Snapshot of the actor's display name at event time (falls back to email,
  -- then the raw uid) — kept so the log reads as "Birgitt" even after her
  -- account is deleted.
  actor_name       text not null default '',
  -- 'document' | 'department'. Free text, validated by the writing code, so a
  -- future target type needs no migration.
  target_type      text not null,
  -- Deliberately NOT a foreign key: a delete event must survive the row it
  -- records the deletion of.
  target_id        uuid,
  action           text not null,
  -- Operation-specific snapshot (title, filename, department/group name, …) so
  -- the row is self-describing without joining to rows that may be gone.
  detail           jsonb not null default '{}'::jsonb
);

-- No policy = deny all (identical to audit.security_event). Only service_role
-- (which bypasses RLS) and audit.log_event (SECURITY DEFINER) touch this table.
alter table audit.event enable row level security;

create index audit_event_occurred_idx on audit.event (occurred_at desc);
create index audit_event_target_idx on audit.event (target_id);
create index audit_event_actor_idx on audit.event (supabase_user_id, occurred_at desc);

-- audit.log_event records one write. SECURITY DEFINER (owner-privileged, so it
-- bypasses the deny-all RLS above) but callable by authenticated: the acting
-- user is taken from auth.uid(), never from an argument, and their display name
-- is snapshotted here. search_path='' so every reference is schema-qualified.
create or replace function audit.log_event(
  p_target_type text,
  p_target_id   uuid,
  p_action      text,
  p_detail      jsonb
) returns void
  language plpgsql security definer set search_path = '' as $$
declare
  uid uuid := auth.uid();
begin
  insert into audit.event (supabase_user_id, actor_name, target_type, target_id, action, detail)
  values (
    uid,
    coalesce(
      nullif((select p.display_name from public.profiles p where p.user_id = uid), ''),
      (select p.email from public.profiles p where p.user_id = uid),
      uid::text,
      ''
    ),
    p_target_type,
    p_target_id,
    p_action,
    coalesce(p_detail, '{}'::jsonb)
  );
end;
$$;

-- authenticated needs USAGE on the schema to resolve the function name, and
-- EXECUTE on it — but still no table privileges, so the table stays unreadable
-- and unwritable to them except through this function.
grant usage on schema audit to authenticated;
grant execute on function audit.log_event(text, uuid, text, jsonb) to authenticated;

-- ---------------------------------------------------------------------------
-- Department + department-group audit via triggers, not per-handler calls: a
-- trigger runs in the same transaction as the operation by construction and
-- covers EVERY write path (REST and MCP) uniformly, with no callsite to forget.
-- Document writes (create/update/delete/attachment/restore) stay in ingest.go
-- instead, where the title/author snapshot needs application context.
-- ---------------------------------------------------------------------------
create or replace function audit.department_audit() returns trigger
  language plpgsql security definer set search_path = '' as $$
begin
  if tg_op = 'INSERT' then
    perform audit.log_event('department', new.id, 'create', jsonb_build_object('name', new.name));
    return new;
  elsif tg_op = 'UPDATE' then
    perform audit.log_event('department', new.id, 'update', jsonb_build_object('name', new.name));
    return new;
  else
    perform audit.log_event('department', old.id, 'delete', jsonb_build_object('name', old.name));
    return old;
  end if;
end;
$$;
create trigger department_audit
  after insert or update or delete on public.departments
  for each row execute function audit.department_audit();

-- On DELETE only a DELIBERATE detach is recorded (both the department and the
-- group still exist). A detach that is merely the FK cascade of deleting the
-- group or the department itself is skipped — that parent delete is already its
-- own audit event, and re-logging its fallout would only add noise.
create or replace function audit.department_group_audit() returns trigger
  language plpgsql security definer set search_path = '' as $$
declare
  dept_name text;
  grp_name  text;
begin
  if tg_op = 'INSERT' then
    select name into dept_name from public.departments where id = new.department_id;
    select name into grp_name from public.groups where id = new.group_id;
    perform audit.log_event('department', new.department_id, 'group_attach',
      jsonb_build_object('department_name', dept_name, 'group_name', grp_name));
    return new;
  else
    select name into dept_name from public.departments where id = old.department_id;
    select name into grp_name from public.groups where id = old.group_id;
    if dept_name is not null and grp_name is not null then
      perform audit.log_event('department', old.department_id, 'group_detach',
        jsonb_build_object('department_name', dept_name, 'group_name', grp_name));
    end if;
    return old;
  end if;
end;
$$;
create trigger department_group_audit
  after insert or delete on public.department_groups
  for each row execute function audit.department_group_audit();

commit;
