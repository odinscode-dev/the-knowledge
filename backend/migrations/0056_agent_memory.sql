-- 0056_agent_memory.sql — private working memory for agents.
--
-- An agent should be able to note what matters for a project ("we decided X", "open
-- thread: Y", "assumption: Z") without asking the user, and find it again in the next
-- session. Documents are the wrong place: every write needs chunks, entities, a
-- preflight with the user's consent and a department, and is shared. Memory is a store
-- of its own, apart from documents:
--
--   * a row belongs to the account that wrote it (owner_user_id = auth.uid()) and is
--     visible and writable to that account ONLY. Administrators and supervisors
--     included: these are scratch notes of someone's agent, not company knowledge; an
--     admin has no task that needs them, and a note may quote a document the owner
--     can see and the admin should learn about through the document, not the note.
--     The same rule as the trash (0045): what is private is private for everyone.
--   * no embedding, no chunks, no graph, no audit: the write is one insert. Recall is
--     Postgres full text (fts below) plus recency.
--   * an entry expires (expires_at, set by the backend from KS_MEMORY_TTL_DAYS);
--     reading it through recall moves the expiry forward. Expired rows are invisible
--     at once and removed by the backend's hourly job (memory.purge_expired, ks_app
--     only), like the trash retention.
--   * at most 2000 live entries per account (trigger below; mirrored as
--     memory.MaxEntries in the backend for the error text).
--
-- Nothing else reads this schema: not search_chunks, not the curator, not the search
-- statistics or the gaps analysis, not the graph.

begin;

create schema if not exists memory;
revoke all on schema memory from public;
grant usage on schema memory to authenticated, ks_app;

-- The search text of an entry: the note and its tags. A function because
-- array_to_string is only STABLE (its element output in general depends on settings),
-- which a generated column refuses; for text[] it is immutable.
create or replace function memory.entry_fts(p_text text, p_tags text[]) returns tsvector
  language sql immutable set search_path = '' as $$
  select to_tsvector('simple'::regconfig, p_text || ' ' || array_to_string(p_tags, ' '))
$$;

create table memory.entry (
  id               uuid primary key default gen_random_uuid(),
  owner_user_id    uuid not null default auth.uid() references auth.users(id) on delete cascade,
  project          text not null check (char_length(project) between 1 and 100),
  text             text not null check (char_length(text) between 1 and 4000),
  tags             text[] not null default '{}' check (cardinality(tags) <= 10),
  created_at       timestamptz not null default now(),
  last_recalled_at timestamptz,
  expires_at       timestamptz not null,
  -- 'simple' like the document chunks: the language of a note is not known. The
  -- project key is not in it (it is a filter, not a search term); the tags are.
  fts              tsvector generated always as (memory.entry_fts(text, tags)) stored
);

-- The two reads: "this account's entries of a project, newest first" (recall without
-- a query, list_memory) and the full-text match within them.
create index entry_owner_project_idx on memory.entry (owner_user_id, lower(project), created_at desc);
create index entry_fts_idx on memory.entry using gin (fts);
-- The retention job.
create index entry_expires_idx on memory.entry (expires_at);

alter table memory.entry enable row level security;

-- One rule for every command: the owner, and only while the entry has not expired.
-- No can_see_all() arm, on purpose (see the header).
create policy entry_owner_read on memory.entry
  for select to authenticated using (owner_user_id = auth.uid() and expires_at > now());
create policy entry_owner_insert on memory.entry
  for insert to authenticated with check (owner_user_id = auth.uid());
create policy entry_owner_update on memory.entry
  for update to authenticated
  using (owner_user_id = auth.uid() and expires_at > now())
  with check (owner_user_id = auth.uid());
create policy entry_owner_delete on memory.entry
  for delete to authenticated using (owner_user_id = auth.uid());

grant select, insert, delete on memory.entry to authenticated;
-- An update may move the expiry and the recall time, nothing else: the owner, the
-- project and the text of a note are fixed once written (forget and write anew).
grant update (expires_at, last_recalled_at) on memory.entry to authenticated;

-- The cap. Counted under the caller's own RLS (only their live entries are visible,
-- which is exactly what is counted); the advisory lock serialises two inserts of the
-- same account so they cannot both pass at 1999.
create or replace function memory.enforce_cap() returns trigger
  language plpgsql set search_path = '' as $$
declare
  v_count int;
begin
  perform pg_advisory_xact_lock(hashtextextended('memory.entry:' || new.owner_user_id::text, 0));
  select count(*) into v_count
  from memory.entry e
  where e.owner_user_id = new.owner_user_id and e.expires_at > now();
  if v_count >= 2000 then
    raise exception 'memory full: at most 2000 entries per account' using errcode = '54000';
  end if;
  return new;
end
$$;

create trigger entry_cap before insert on memory.entry
  for each row execute function memory.enforce_cap();

-- The recall query: any word of the text, each also as a prefix ("deploy" finds
-- "deployment"), without the stop words of the document search (knowledge.stopwords)
-- and single letters, which as prefixes would match nearly everything. OR, not AND:
-- a note rarely holds every word an agent asks with; ts_rank puts the entries that
-- match more words first. NULL when nothing is left.
create or replace function memory.recall_tsquery(p_query text) returns tsquery
  language sql stable security definer set search_path = '' as $$
  select to_tsquery('simple', string_agg(quote_literal(w) || ':*', ' | '))
  from unnest(tsvector_to_array(to_tsvector('simple', coalesce(p_query, '')))) as w
  where char_length(w) > 1
    and not exists (select 1 from knowledge.stopwords s where s.word = w)
$$;
revoke all on function memory.recall_tsquery(text) from public;
grant execute on function memory.recall_tsquery(text) to authenticated;

-- The retention job (the backend, on its own connection): removes expired entries,
-- at most p_limit per call, and returns how many.
create or replace function memory.purge_expired(p_limit int default 1000) returns int
  language plpgsql security definer set search_path = '' as $$
declare
  v_n int;
begin
  with gone as (
    delete from memory.entry
    where id in (
      select x.id from memory.entry x
      where x.expires_at <= now()
      order by x.expires_at
      limit p_limit
      for update skip locked
    )
    returning 1
  )
  select count(*)::int into v_n from gone;
  return v_n;
end
$$;
revoke all on function memory.purge_expired(int) from public;
grant execute on function memory.purge_expired(int) to ks_app;

commit;
