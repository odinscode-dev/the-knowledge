-- Per-account search history: the last 8 search
-- terms a person ran, so the UI can offer them as one-click re-runs. Only the
-- term and a snapshot of its hit count are kept — never the result set
-- itself, since re-running is meant to hit live data, not a cache.
--
-- Same shape as auth_admin.mcp_tokens: an infra table, no RLS policy at all
-- (deny-all to `authenticated`), queried by the backend on the privileged
-- pool with the caller's own user id in every WHERE clause. A person's search
-- history is not something the graph/document RLS model has any opinion
-- about, so there is nothing for a policy to express.
--
-- Repeating an identical query moves it to the front instead of adding a
-- second row (unique (supabase_user_id, query)) — otherwise the 8 slots fill
-- with copies of one term instead of covering the person's actual range of
-- searches.
begin;

create table auth_admin.search_history (
  id                uuid primary key default gen_random_uuid(),
  supabase_user_id  uuid not null references auth.users(id) on delete cascade,
  query             text not null,
  hit_count         int not null,
  searched_at       timestamptz not null default now(),
  unique (supabase_user_id, query)
);
alter table auth_admin.search_history enable row level security;  -- no policy = deny all

-- Fast "give me this user's newest N" for both the list read and the FIFO
-- trim after each insert.
create index search_history_user_searched_at_idx
  on auth_admin.search_history (supabase_user_id, searched_at desc);

commit;
