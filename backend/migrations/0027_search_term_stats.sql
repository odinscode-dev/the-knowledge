-- 0027_search_term_stats.sql — which search terms are used most.
--
-- auth_admin.search_history cannot answer this: it keeps only each person's
-- last 8 distinct terms and has no frequency counter (a repeated query just
-- moves to the front), so any "top terms" taken from it would be skewed by
-- whatever happened to be recent. This is a separate, anonymous aggregate:
-- one row per (day, normalized term) with a counter — no user id, so it says
-- what the company searches for, never who searched. Per-day buckets (rather
-- than one all-time counter) let the dashboard ask "top terms in the last 7 /
-- 30 / 90 days" and later chart searches over time.
--
-- Same shape as the other infra tables in auth_admin: no RLS policy at all
-- (deny-all to `authenticated`), written and read by the backend on the
-- privileged pool, the read gated to admins in the handler.

begin;

create table auth_admin.search_term_daily (
  day      date not null,
  term     text not null check (term <> '' and char_length(term) <= 120),
  searches integer not null default 0 check (searches >= 0),
  primary key (day, term)
);
alter table auth_admin.search_term_daily enable row level security;  -- no policy = deny all

commit;
