-- 0041_notifications.sql — notifications to a webhook.
--
-- Three infra tables in auth_admin, the same shape as backup_target (0029): row
-- level security on and no policy at all (deny-all to `authenticated`); the
-- backend reads and writes them on its own connection behind an admin check.
--
--   notification_channel  where messages go. One row per kind (today: 'webhook').
--                         What is not secret (events, thresholds) is jsonb; the URL
--                         (Slack/Mattermost URLs are secrets) and the signing secret
--                         are one AES-GCM sealed blob, opened with KS_SECRETS_KEY.
--   notification_state    what the channel has been told, per event: the engine
--                         announces a problem once, repeats it after a day and says
--                         when it is gone; a restart must not announce it all again.
--   notification_log      the last sends with their result, for the dashboard.
--
-- The counts the engine needs (documents waiting for approval, documents about to
-- expire, accounts with a pattern of hidden hits) come from one SECURITY DEFINER
-- function, like knowledge.storage_usage: ks_app has no column grants on documents
-- beyond the few it needs, and a count is all the engine may learn.

begin;

create table auth_admin.notification_channel (
  kind       text primary key check (kind in ('webhook')),
  enabled    boolean not null default true,
  settings   jsonb not null,
  secrets    bytea not null,
  updated_at timestamptz not null default now()
);
alter table auth_admin.notification_channel enable row level security;  -- no policy = deny all

create table auth_admin.notification_state (
  event_key       text primary key,
  -- Since when the condition has held without a break; null while it does not.
  firing_since    timestamptz,
  -- The channel knows the problem is there (an announcement went through).
  told_firing     boolean not null default false,
  last_sent_at    timestamptz,
  -- Set when the last attempt failed, cleared by a success: retries wait on it.
  last_error_at   timestamptz
);
alter table auth_admin.notification_state enable row level security;

create table auth_admin.notification_log (
  id          bigint generated always as identity primary key,
  at          timestamptz not null default now(),
  event       text not null,
  state       text not null,
  ok          boolean not null,
  http_status int,
  detail      text not null default ''
);
alter table auth_admin.notification_log enable row level security;

grant select, insert, update, delete on
  auth_admin.notification_channel,
  auth_admin.notification_state,
  auth_admin.notification_log
to ks_app;

-- Counts for the engine. Waiting = a draft nobody has approved or rejected;
-- expiring = an approved, valid document whose validity ends within p_expiring_days;
-- security = accounts with at least p_security_threshold hidden-hit events inside
-- p_security_hours (the same pattern the security_alerts tool reports).
create or replace function knowledge.notification_counts(
  p_waiting_hours      int,
  p_expiring_days      int,
  p_security_hours     int,
  p_security_threshold int,
  out waiting  int,
  out expiring int,
  out security int
) language sql stable security definer set search_path = '' as $$
  select
    (select count(*)::int from public.documents d
      where d.approved_at is null and d.rejected_at is null
        and d.created_at < now() - make_interval(hours => p_waiting_hours)),
    (select count(*)::int from public.documents d
      where d.approved_at is not null and d.valid
        and d.valid_until is not null
        and d.valid_until >= now()
        and d.valid_until <= now() + make_interval(days => p_expiring_days)),
    (select count(*)::int from (
        select e.supabase_user_id
        from audit.security_event e
        where e.occurred_at >= now() - make_interval(hours => p_security_hours)
        group by e.supabase_user_id
        having count(*) >= p_security_threshold
      ) pattern)
$$;
revoke all on function knowledge.notification_counts(int, int, int, int) from public;
grant execute on function knowledge.notification_counts(int, int, int, int) to ks_app;

commit;
