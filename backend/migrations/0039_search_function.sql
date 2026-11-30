-- 0039_search_function.sql — set reads as SECURITY DEFINER functions that work
-- out the caller's visibility once per call.
--
-- Rule since this migration: a read of ONE row (a document, its chunks, by
-- primary key or document_id) stays under row-level security. A read of a SET
-- (the search here, the security shadow query in 0040) runs in a function owned by the
-- migrating role, which sees the tables without row security, and filters by
-- the caller's visible documents itself. The read policies of 0038 stay as the
-- second net for every other access path.
--
-- Why, measured on 50,005 documents / 508,338 chunks:
--   * `@@` (ts_match_vq) is not leakproof, so under RLS the GIN index on fts is
--     never an index condition: the full-text arm was a sequential scan over
--     every chunk (240-330 ms; 6 ms with the index).
--   * the join back from the fused ids to the chunks was a hash join over a
--     second sequential scan (110 ms) instead of 50 primary key lookups.
--   * every reference to a policy-guarded table built the visible set again:
--     seven times in one search (about 37 ms each for a user who sees 25 %).
--   * the vector arm had its distance cutoff inside the scan; with few chunks
--     in the radius the iterative HNSW scan ran to hnsw.max_scan_tuples (18,000
--     tuples) looking for `pool` rows that pass every filter.
--
-- What every set function here does, and the reasons:
--   * The visible set is computed ONCE per call into an array
--     (v_ids := array(select knowledge.visible_document_ids())), null for a
--     caller who sees everything (v_all). Rows are filtered with
--     `v_all or document_id = any (v_ids)`. A value, unlike a subplan, is built
--     once, and under force_custom_plan the planner sees it as a constant: it
--     folds `true or ...` away for an admin and knows the array's size for
--     everyone else.
--   * The caller's identity comes from auth.uid() (request.jwt.claims, set per
--     transaction by db.WithUser), never from an argument. Whether expired
--     documents count is decided here from can_see_all(), not by the caller.
--     The table policies do NOT apply inside these functions: the explicit
--     filter is the only gate, and internal/rlstest tests it against the
--     per-row rule (can_access_document).
--   * plpgsql with plan_cache_mode = force_custom_plan: PostgreSQL 17 plans a
--     SQL-language function body on every call WITHOUT parameter values, so the
--     limit and the cutoff would be guessed and the sequential scans come back.
--     A custom plan per call costs a few ms of planning.
--   * jit = off: a search is a few ms of execution; JIT compilation costs more
--     than it could ever save (seen as 100+ ms "JIT" lines on cold calls).
--   * search_path = '': every object is schema-qualified, the pgvector type and
--     operator included (public.vector, operator(public.<=>)).
--   * hnsw.iterative_scan is NOT set here: search.ApplyVectorScanSettings sets
--     it per transaction (SET LOCAL), which holds inside the function too.

begin;

-- ---------------------------------------------------------------------------
-- knowledge.search_chunks: the hybrid search (vector + full text, fused with
-- reciprocal rank fusion). Replaces the hybridSQL statement in
-- internal/search; the result columns are that statement's select list,
-- unchanged, in the same order (Go scans them by position).
--
-- p_include: department ids a hit must be in at least one of (null = no
-- include filter). p_exclude: department ids a hit must be in none of ('{}' =
-- none, never null). p_status/p_validity/p_attachments: the docfilter values
-- ('' = none). The docfilter condition below is a COPY of
-- internal/docfilter.SQL (ExpiringDays = 30) and must change with it.
--
-- The distance cutoff is applied AFTER the limit on purpose: inside the arm the
-- iterative HNSW scan keeps going until `p_pool` rows pass every filter, which
-- with few chunks inside the radius means scanning to hnsw.max_scan_tuples.
-- The ranks are unchanged: the rows inside the radius are the nearest ones, so
-- they are exactly the leading rows of the nearest `p_pool`.
create or replace function knowledge.search_chunks(
  p_vec         public.vector,
  p_query       text,
  p_limit       int,
  p_pool        int,
  p_rrf_k       int,
  p_cutoff      float8,
  p_include     uuid[],
  p_exclude     uuid[],
  p_status      text,
  p_validity    text,
  p_attachments text
) returns table (
  document_id          text,
  chunk_index          int,
  content              text,
  score                float8,
  vector_distance      float8,
  title                text,
  valid                boolean,
  approved             boolean,
  rejected             boolean,
  rejected_reason      text,
  created_by_name      text,
  approved_by_name     text,
  storage_path         text,
  storage_content_type text,
  storage_preview_path text,
  content_type         text,
  graph_status         text,
  graph_status_detail  text,
  fts_total_matches    bigint,
  valid_until          timestamptz,
  expired              boolean,
  chunk_count          int
)
language plpgsql stable security definer
set search_path = ''
set plan_cache_mode = 'force_custom_plan'
set jit = off
as $$
#variable_conflict use_column
declare
  v_all boolean := coalesce(knowledge.can_see_all(), false);
  v_ids uuid[];
begin
  if not v_all then
    v_ids := array(select knowledge.visible_document_ids());
  end if;

  return query
  with vec as (
    select nearest.id, nearest.dist,
           row_number() over (order by nearest.dist) as rnk
    from (
      select c.id, c.embedding operator(public.<=>) p_vec as dist
      from public.document_chunks c
      join public.documents d on d.id = c.document_id
      where c.embedding is not null
        and (v_all or c.document_id = any (v_ids))
        and d.valid
        and (d.valid_from is null or d.valid_from <= now())
        and (d.valid_until is null or d.valid_until >= now() or v_all)
        and (p_include is null or exists (
          select 1 from public.document_departments dd
          where dd.document_id = d.id and dd.department_id = any (p_include)))
        and not exists (
          select 1 from public.document_departments dd
          where dd.document_id = d.id and dd.department_id = any (p_exclude))
        -- docfilter.SQL, copied (see the header of this function)
        and (p_status = ''
             or (p_status = 'approved' and d.approved_at is not null)
             or (p_status = 'pending' and d.approved_at is null and d.rejected_at is null)
             or (p_status = 'rejected' and d.rejected_at is not null))
        and (p_validity = ''
             or (p_validity = 'current' and d.valid
                 and (d.valid_from is null or d.valid_from <= now())
                 and (d.valid_until is null or d.valid_until >= now()))
             or (p_validity = 'expiring' and d.valid
                 and d.valid_until is not null
                 and d.valid_until >= now()
                 and d.valid_until <= now() + make_interval(days => 30))
             or (p_validity = 'expired' and d.valid_until is not null and d.valid_until < now())
             or (p_validity = 'invalid' and not d.valid)
             or (p_validity = 'lapsed' and (not d.valid or (d.valid_until is not null and d.valid_until < now()))))
        and (p_attachments = ''
             or (p_attachments = 'with' and exists (
                 select 1 from public.document_attachments da where da.document_id = d.id))
             or (p_attachments = 'without' and not exists (
                 select 1 from public.document_attachments da where da.document_id = d.id)))
      order by c.embedding operator(public.<=>) p_vec
      limit p_pool
    ) nearest
    where nearest.dist <= p_cutoff
  ),
  fts_matches as (
    select c.id,
           ts_rank(c.fts, websearch_to_tsquery('simple', p_query)) as rank,
           count(*) over () as total_matches
    from public.document_chunks c
    join public.documents d on d.id = c.document_id
    where c.fts @@ websearch_to_tsquery('simple', p_query)
      and (v_all or c.document_id = any (v_ids))
      and d.valid
      and (d.valid_from is null or d.valid_from <= now())
      and (d.valid_until is null or d.valid_until >= now() or v_all)
      and (p_include is null or exists (
        select 1 from public.document_departments dd
        where dd.document_id = d.id and dd.department_id = any (p_include)))
      and not exists (
        select 1 from public.document_departments dd
        where dd.document_id = d.id and dd.department_id = any (p_exclude))
      -- docfilter.SQL, copied (see the header of this function)
      and (p_status = ''
           or (p_status = 'approved' and d.approved_at is not null)
           or (p_status = 'pending' and d.approved_at is null and d.rejected_at is null)
           or (p_status = 'rejected' and d.rejected_at is not null))
      and (p_validity = ''
           or (p_validity = 'current' and d.valid
               and (d.valid_from is null or d.valid_from <= now())
               and (d.valid_until is null or d.valid_until >= now()))
           or (p_validity = 'expiring' and d.valid
               and d.valid_until is not null
               and d.valid_until >= now()
               and d.valid_until <= now() + make_interval(days => 30))
           or (p_validity = 'expired' and d.valid_until is not null and d.valid_until < now())
           or (p_validity = 'invalid' and not d.valid)
           or (p_validity = 'lapsed' and (not d.valid or (d.valid_until is not null and d.valid_until < now()))))
      and (p_attachments = ''
           or (p_attachments = 'with' and exists (
               select 1 from public.document_attachments da where da.document_id = d.id))
           or (p_attachments = 'without' and not exists (
               select 1 from public.document_attachments da where da.document_id = d.id)))
  ),
  fts as (
    select m.id, row_number() over (order by m.rank desc) as rnk, m.total_matches
    from fts_matches m
    order by m.rank desc
    limit p_pool
  ),
  fused as (
    select coalesce(v.id, f.id) as id,
           v.dist as vector_distance,
           (coalesce(1.0 / (p_rrf_k + v.rnk), 0) + coalesce(1.0 / (p_rrf_k + f.rnk), 0))::float8 as score,
           f.total_matches as fts_total_matches
    from vec v
    full outer join fts f on v.id = f.id
  )
  -- No visibility filter here: fused only holds ids that passed one of the
  -- arms. The join is by primary key.
  select c.document_id::text, c.chunk_index, c.content, fused.score, fused.vector_distance,
         d.title, d.valid, (d.approved_at is not null), (d.rejected_at is not null), d.rejected_reason,
         d.created_by_name, d.approved_by_name, d.storage_path, d.storage_content_type,
         d.storage_preview_path, d.content_type, d.graph_status, d.graph_status_detail,
         fused.fts_total_matches, d.valid_until,
         (d.valid_until is not null and d.valid_until < now()),
         (select count(*) from public.document_chunks x where x.document_id = c.document_id)::int
  from fused
  join public.document_chunks c on c.id = fused.id
  join public.documents d on d.id = c.document_id
  order by fused.score desc, c.document_id, c.chunk_index
  limit p_limit;
end
$$;

revoke all on function knowledge.search_chunks(public.vector, text, int, int, int, float8, uuid[], uuid[], text, text, text) from public;
grant execute on function knowledge.search_chunks(public.vector, text, int, int, int, float8, uuid[], uuid[], text, text, text) to authenticated;

-- ---------------------------------------------------------------------------
-- Document list (internal/doclist): keyset pages ordered by creation time,
-- change time or title, each with the id as tie-breaker. Without an index in
-- that order every page read and sorted every document (27-135 ms at 50,000).
create index if not exists documents_created_at_id_idx
  on public.documents (created_at, id);
create index if not exists documents_changed_at_id_idx
  on public.documents ((coalesce(changed_at, created_at)), id);
create index if not exists documents_title_id_idx
  on public.documents ((title collate "und-x-icu"), id);

commit;
