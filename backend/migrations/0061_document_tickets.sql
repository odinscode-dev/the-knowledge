-- 0061_document_tickets.sql — documents linked to tickets.
--
-- A document can name the tickets it belongs to (YouTrack ids such as TK-15): the
-- decision written down for a ticket, the failure analysed in one. Who sees a document
-- sees its links; who may change it may change them.
--
-- The backend checks the linked tickets in YouTrack (KS_YOUTRACK_URL/_TOKEN) and keeps
-- their state in knowledge.ticket_state. A ticket resolved after the last change of
-- every document linked to it is a hint: "this ticket is done — record the decision?".
-- The hint disappears as soon as one of the linked documents is updated.

begin;

create table public.document_tickets (
  document_id  uuid not null references public.documents(id) on delete cascade,
  ticket       text not null check (ticket ~ '^[A-Z][A-Z0-9_]{0,19}-[0-9]{1,9}$'),
  created_at   timestamptz not null default now(),
  created_by   uuid default auth.uid(),
  primary key (document_id, ticket)
);
create index document_tickets_ticket_idx on public.document_tickets (ticket);

alter table public.document_tickets enable row level security;

create policy document_tickets_read on public.document_tickets
  for select to authenticated using (
    ((select knowledge.can_see_all()) and document_id not in (select knowledge.trashed_document_ids()))
    or document_id in (select knowledge.visible_document_ids())
  );
create policy document_tickets_insert on public.document_tickets
  for insert to authenticated with check (knowledge.can_write_document(document_id));
create policy document_tickets_delete on public.document_tickets
  for delete to authenticated using (knowledge.can_write_document(document_id));

grant select, insert, delete on public.document_tickets to authenticated;
-- The checker reads which tickets exist, nothing else.
grant select (ticket) on public.document_tickets to ks_app;
create policy document_tickets_checker on public.document_tickets
  for select to ks_app using (true);

-- What YouTrack said about a ticket the last time it was checked. Written by the
-- backend's checker only; read through ticket_hints.
create table knowledge.ticket_state (
  ticket       text primary key,
  summary      text not null default '',
  resolved_at  timestamptz,
  checked_at   timestamptz not null default now(),
  error        text
);
alter table knowledge.ticket_state enable row level security;
create policy ticket_state_checker on knowledge.ticket_state
  for all to ks_app using (true) with check (true);
grant select, insert, update, delete on knowledge.ticket_state to ks_app;

-- The hints the caller may see: resolved tickets whose visible linked documents were
-- all last changed before the resolution. Restricted to tickets starting with p_prefix
-- when given (a project's ticket project, e.g. 'TK').
create or replace function knowledge.ticket_hints(p_prefix text default null)
  returns table (ticket text, summary text, resolved_at timestamptz, documents jsonb)
  language sql stable security definer set search_path = '' as $$
  with visible as (
    select dt.ticket, d.id, d.title, coalesce(d.changed_at, d.created_at) as last_change
    from public.document_tickets dt
    join public.documents d on d.id = dt.document_id
    where d.deleted_at is null
      and (knowledge.can_see_all() or d.id in (select knowledge.visible_document_ids()))
      and (p_prefix is null or dt.ticket like upper(p_prefix) || '-%')
  )
  select s.ticket, s.summary, s.resolved_at,
         jsonb_agg(jsonb_build_object('document_id', v.id, 'title', v.title) order by v.title)
  from knowledge.ticket_state s
  join visible v on v.ticket = s.ticket
  where s.resolved_at is not null
  group by s.ticket, s.summary, s.resolved_at
  having max(v.last_change) < s.resolved_at
  order by s.resolved_at desc
$$;
revoke all on function knowledge.ticket_hints(text) from public;
grant execute on function knowledge.ticket_hints(text) to authenticated;

commit;
