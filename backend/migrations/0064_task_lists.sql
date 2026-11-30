-- 0064_task_lists.sql — task lists agents work through on their own.
--
-- A task list holds many small tasks (say 30 tickets), one instruction for all of them
-- and the rules what an agent may do without asking. Agents take the next open task
-- (reserved for a while, so two agents never work on the same one), report the outcome
-- — done, waiting for the user, failed — and write what they did into the list's own
-- log. A task that needs the user is parked and the work goes on with the next; the
-- user answers in the web interface and the task is open again. When the list is
-- closed, its log and states become the final report, kept with the list.
--
-- A list belongs to the account that created it (directly or through its agent);
-- admins and supervisors may read every list, as with documents.

begin;

create table public.task_lists (
  id            uuid primary key default gen_random_uuid(),
  owner_user_id uuid not null default auth.uid() references auth.users(id) on delete cascade,
  title         text not null check (char_length(title) between 1 and 200),
  instructions  text not null default '' check (char_length(instructions) <= 20000),
  rules         text not null default '' check (char_length(rules) <= 5000),
  status        text not null default 'open' check (status in ('open', 'closed')),
  report        text,
  created_at    timestamptz not null default now(),
  closed_at     timestamptz
);
create index task_lists_owner_idx on public.task_lists (owner_user_id, created_at desc);

create table public.task_items (
  id           uuid primary key default gen_random_uuid(),
  list_id      uuid not null references public.task_lists(id) on delete cascade,
  position     int not null,
  ref          text not null default '' check (char_length(ref) <= 100),
  title        text not null check (char_length(title) between 1 and 500),
  body         text not null default '' check (char_length(body) <= 20000),
  depends_on   int[] not null default '{}',
  criteria     text[] not null default '{}',
  checks       text[] not null default '{}',
  status       text not null default 'open'
               check (status in ('open', 'in_progress', 'done', 'needs_input', 'failed')),
  note         text not null default '' check (char_length(note) <= 20000),
  answer       text not null default '' check (char_length(answer) <= 20000),
  claimed_by   text not null default '' check (char_length(claimed_by) <= 100),
  lease_until  timestamptz,
  updated_at   timestamptz not null default now(),
  unique (list_id, position)
);
create index task_items_next_idx on public.task_items (list_id, status, position);

create table public.task_log (
  id         bigint generated always as identity primary key,
  list_id    uuid not null references public.task_lists(id) on delete cascade,
  item_id    uuid references public.task_items(id) on delete cascade,
  at         timestamptz not null default now(),
  kind       text not null default 'note' check (kind in ('note', 'started', 'done', 'needs_input', 'failed', 'answered', 'reopened', 'closed')),
  entry      text not null check (char_length(entry) between 1 and 20000)
);
create index task_log_list_idx on public.task_log (list_id, at);

alter table public.task_lists enable row level security;
alter table public.task_items enable row level security;
alter table public.task_log   enable row level security;

create policy task_lists_read on public.task_lists for select to authenticated
  using (owner_user_id = auth.uid() or (select knowledge.can_see_all()));
create policy task_lists_write on public.task_lists for insert to authenticated
  with check (owner_user_id = auth.uid());
create policy task_lists_update on public.task_lists for update to authenticated
  using (owner_user_id = auth.uid()) with check (owner_user_id = auth.uid());
create policy task_lists_delete on public.task_lists for delete to authenticated
  using (owner_user_id = auth.uid());

-- Items and log follow their list.
create policy task_items_read on public.task_items for select to authenticated
  using (list_id in (select id from public.task_lists));
create policy task_items_write on public.task_items for all to authenticated
  using (list_id in (select id from public.task_lists where owner_user_id = auth.uid()))
  with check (list_id in (select id from public.task_lists where owner_user_id = auth.uid()));
create policy task_log_read on public.task_log for select to authenticated
  using (list_id in (select id from public.task_lists));
create policy task_log_write on public.task_log for insert to authenticated
  with check (list_id in (select id from public.task_lists where owner_user_id = auth.uid()));

grant select, insert, delete on public.task_lists to authenticated;
grant update (title, instructions, rules, status, report, closed_at) on public.task_lists to authenticated;
grant select, insert, update, delete on public.task_items to authenticated;
grant select, insert on public.task_log to authenticated;

commit;
