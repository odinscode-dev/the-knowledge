-- 0058_projects.sql — projects as a notion of their own.
--
-- A project ties together what an agent needs at the start of a session: its key
-- (the same free text the working memory of 0056 is filed under, e.g. "TK"), a name
-- and description, the repository, the ticket project, and the departments its
-- documents are filed under. project_brief reads it and returns memory, recent
-- documents and the links in one call.
--
-- A project row holds names and links, no knowledge: every signed-in account may read
-- all of them. What a brief shows of the departments' documents is still decided by
-- the documents' own row-level security. Creating is open to every account (it is
-- their own working structure); changing and deleting is for the creator and for
-- admin/supervisor.

begin;

create table public.projects (
  id              uuid primary key default gen_random_uuid(),
  key             text not null check (char_length(key) between 1 and 100),
  name            text not null default '' check (char_length(name) <= 200),
  description     text not null default '' check (char_length(description) <= 2000),
  repository      text not null default '' check (char_length(repository) <= 500),
  ticket_project  text not null default '' check (char_length(ticket_project) <= 200),
  department_ids  uuid[] not null default '{}' check (cardinality(department_ids) <= 20),
  created_by      uuid not null default auth.uid() references auth.users(id) on delete cascade,
  created_at      timestamptz not null default now(),
  updated_at      timestamptz not null default now()
);

-- The key is matched ignoring case, like the memory's project key.
create unique index projects_key_idx on public.projects (lower(key));

alter table public.projects enable row level security;

create policy projects_read on public.projects
  for select to authenticated using (true);
create policy projects_insert on public.projects
  for insert to authenticated with check (created_by = auth.uid());
create policy projects_update on public.projects
  for update to authenticated
  using (created_by = auth.uid() or (select knowledge.can_see_all()));
create policy projects_delete on public.projects
  for delete to authenticated
  using (created_by = auth.uid() or (select knowledge.can_see_all()));

grant select, insert, delete on public.projects to authenticated;
-- The creator stays the creator.
grant update (key, name, description, repository, ticket_project, department_ids, updated_at)
  on public.projects to authenticated;

commit;
