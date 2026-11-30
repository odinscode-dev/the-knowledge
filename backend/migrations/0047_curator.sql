-- 0047_curator.sql — the curator's own state and its read path.
--
-- The curator reports on the state of the corpus: documents without relations, without a
-- department, too large, with suspicious chunks, about to expire, drafts nobody decides
-- on. It runs in the background, without a user, and must see every document, drafts and
-- all.
--
-- IDENTITY. The run reads the corpus through knowledge.curator_structure(), a security
-- definer function callable by ks_app only, the same way the security shadow query reads
-- through knowledge.hidden_hits() (0040). The function returns document ids, the kind of
-- finding and a few numbers; never a title, never text. ks_app gets no new grant on the
-- document tables, so the restriction of 0034 ("never the text") holds. An end user,
-- under db.WithUser in the `authenticated` role, cannot call it.
--
-- STATE. Findings and mutes live in their own schema, written and read by the backend on
-- ks_app's own connection (db.Pool()), like the infra tables in auth_admin: RLS on, no
-- policy (deny-all to `authenticated`), the read gated to admins and supervisors in the
-- handler. A finding is identified by (kind, document_id); that pair is the stable id
-- reports and mutes refer to. The curator never changes a document.

begin;

create schema if not exists curator;

-- One row per run: when, how many findings were open afterwards, and why it failed if it
-- did. The newest finished row is the "last run" the dashboard shows.
create table curator.run (
  id          uuid primary key default gen_random_uuid(),
  started_at  timestamptz not null default now(),
  finished_at timestamptz,
  open_count  int check (open_count is null or open_count >= 0),
  error       text
);

-- One row per finding ever seen. A run that no longer finds it sets resolved_at; a
-- finding that comes back is new again (first_seen_at moves), so "new since the last
-- run" stays true to its name.
create table curator.finding (
  kind          text not null check (kind ~ '^[a-z_]{1,40}$'),
  document_id   uuid not null references public.documents(id) on delete cascade,
  severity      text not null check (severity in ('high', 'medium', 'low')),
  detail        jsonb not null default '{}'::jsonb,
  first_seen_at timestamptz not null,
  last_seen_at  timestamptz not null,
  resolved_at   timestamptz,
  primary key (kind, document_id)
);
create index finding_open_idx on curator.finding (severity, kind) where resolved_at is null;

-- A finding an admin accepted on purpose: hidden until `until`, with the reason and who
-- decided. The finding itself keeps being computed; the mute only hides it.
create table curator.mute (
  kind          text not null check (kind ~ '^[a-z_]{1,40}$'),
  document_id   uuid not null references public.documents(id) on delete cascade,
  reason        text not null check (length(btrim(reason)) between 1 and 500),
  until         timestamptz not null,
  muted_by      uuid references auth.users(id) on delete set null,
  muted_by_name text,
  created_at    timestamptz not null default now(),
  primary key (kind, document_id)
);

alter table curator.run enable row level security;      -- no policy = deny all
alter table curator.finding enable row level security;  -- no policy = deny all
alter table curator.mute enable row level security;     -- no policy = deny all

grant usage on schema curator to ks_app;
grant select, insert, update on curator.run to ks_app;
grant select, insert, update on curator.finding to ks_app;
grant select, insert, update, delete on curator.mute to ks_app;

-- knowledge.curator_structure: the structural checks over every document not in the
-- trash. p_with_edges are the documents that state at least one relation in the graph
-- (the graph lives in another database, so the backend asks it and passes the answer
-- in); p_check_edges false skips that check, for an installation without the graph.
--
-- Kinds and what detail carries:
--   no_relations    the document states no relation in the graph
--   no_department   filed under no department but `unassigned` (orphan)
--   no_chunks       no search passages at all: invisible to search
--   too_large       {"chars": n}                      text longer than p_max_text_chars
--   chunks_at_limit {"chunks": n, "at_limit": m}      at least p_min_chunks chunks and at
--                                                      least p_near_share of them at
--                                                      p_near_chars or longer
--   tiny_chunks     {"chunks": n, "tiny": m}          chunks shorter than p_tiny_chars
--   expired         {"valid_until": t}                valid, but past valid_until
--   expiring        {"valid_until": t}                valid_until within p_expiry_days
--   stale_pending   {"since": t}                      a draft undecided for p_stale_days
--   stale_rejected  {"since": t}                      rejected and not revised for p_stale_days
--
-- A document invalidated by hand is a decision, not a finding: the validity checks skip it.
create or replace function knowledge.curator_structure(
  p_with_edges     uuid[],
  p_check_edges    boolean,
  p_max_text_chars int,
  p_near_chars     int,
  p_near_share     float8,
  p_min_chunks     int,
  p_tiny_chars     int,
  p_expiry_days    int,
  p_stale_days     int
) returns table (document_id uuid, kind text, detail jsonb)
language sql stable security definer
set search_path = ''
set jit = off
as $$
  with docs as (
    select d.id, d.text, d.valid, d.valid_until, d.created_at, d.approved_at, d.rejected_at
    from public.documents d
    where d.deleted_at is null
  ),
  chunk_stats as (
    select c.document_id,
           count(*)::int as chunks,
           (count(*) filter (where char_length(c.content) >= p_near_chars))::int as at_limit,
           (count(*) filter (where char_length(c.content) < p_tiny_chars))::int as tiny
    from public.document_chunks c
    join docs on docs.id = c.document_id
    group by c.document_id
  )
  select docs.id, 'no_relations', '{}'::jsonb
  from docs
  where p_check_edges and not (docs.id = any (coalesce(p_with_edges, '{}')))

  union all
  select docs.id, 'no_department', '{}'::jsonb
  from docs
  where not exists (
    select 1
    from public.document_departments dd
    join public.departments dep on dep.id = dd.department_id
    where dd.document_id = docs.id
      and dep.system_slug is distinct from 'orphan'
  )

  union all
  select docs.id, 'no_chunks', '{}'::jsonb
  from docs
  left join chunk_stats cs on cs.document_id = docs.id
  where coalesce(cs.chunks, 0) = 0

  union all
  select docs.id, 'too_large', jsonb_build_object('chars', char_length(docs.text))
  from docs
  where char_length(docs.text) > p_max_text_chars

  union all
  select cs.document_id, 'chunks_at_limit', jsonb_build_object('chunks', cs.chunks, 'at_limit', cs.at_limit)
  from chunk_stats cs
  where cs.chunks >= p_min_chunks
    and cs.at_limit::float8 / cs.chunks >= p_near_share

  union all
  select cs.document_id, 'tiny_chunks', jsonb_build_object('chunks', cs.chunks, 'tiny', cs.tiny)
  from chunk_stats cs
  where cs.tiny > 0

  union all
  select docs.id, 'expired', jsonb_build_object('valid_until', docs.valid_until)
  from docs
  where docs.valid and docs.valid_until < now()

  union all
  select docs.id, 'expiring', jsonb_build_object('valid_until', docs.valid_until)
  from docs
  where docs.valid
    and docs.valid_until >= now()
    and docs.valid_until < now() + make_interval(days => p_expiry_days)

  union all
  select docs.id, 'stale_pending', jsonb_build_object('since', docs.created_at)
  from docs
  where docs.approved_at is null
    and docs.rejected_at is null
    and docs.created_at < now() - make_interval(days => p_stale_days)

  union all
  select docs.id, 'stale_rejected', jsonb_build_object('since', docs.rejected_at)
  from docs
  where docs.approved_at is null
    and docs.rejected_at < now() - make_interval(days => p_stale_days)
$$;

revoke all on function knowledge.curator_structure(uuid[], boolean, int, int, float8, int, int, int, int) from public;
grant execute on function knowledge.curator_structure(uuid[], boolean, int, int, float8, int, int, int, int) to ks_app;

commit;
