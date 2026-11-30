-- 0067_agent_tool_views.sql — which tools an account's agents were last told about.
--
-- project_brief names the tools that are new since the account's last brief, so an
-- agent learns after an update that something was added (and that its client may need
-- to reconnect to offer it). One row per account: the tool names of the last brief.
-- Only the account itself reads and writes its row.

begin;

create table public.agent_tool_views (
  user_id  uuid primary key default auth.uid() references auth.users(id) on delete cascade,
  tools    text[] not null default '{}',
  version  text not null default '',
  seen_at  timestamptz not null default now()
);

alter table public.agent_tool_views enable row level security;

create policy agent_tool_views_own on public.agent_tool_views for all to authenticated
  using (user_id = auth.uid()) with check (user_id = auth.uid());

grant select, insert, update on public.agent_tool_views to authenticated;

commit;
