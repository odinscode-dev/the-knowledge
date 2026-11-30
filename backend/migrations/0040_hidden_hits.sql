-- 0040_hidden_hits.sql — the security shadow query as a function that uses
-- the indexes (after 0039).
--
-- After every search of a caller who may not see everything, the backend asks
-- whether the query hit documents the caller may not see, and records a
-- security event if so. Until now that was one statement on ks_app's own
-- connection: `fts @@ q or embedding <=> v <= 0.6` over every chunk. pgvector
-- serves only `order by <=> limit n`, and the OR kept the GIN index out too,
-- so it was a sequential scan computing the distance for every chunk: 2.6 s
-- warm, 14 s cold at 508,338 chunks, and the answer waited for it.
--
-- Now: the nearest chunks by HNSW and the best full-text matches by GIN, each
-- limited to the candidate pool, then the visibility test. The backend runs it
-- in the background (internal/search startHiddenHitDetection); the answer no
-- longer waits. Same function conventions as 0039 (definer, search_path '',
-- force_custom_plan, jit off, the visible set once per call).

begin;

-- knowledge.hidden_hits: the security shadow query (internal/search
-- detectHiddenHits). Counts the documents among the best candidates of the
-- query that the caller may NOT see: the `p_pool` nearest chunks by vector
-- distance (of those, only the ones within p_max_distance) and the `p_pool`
-- best full-text matches by rank, both over every currently valid document.
--
-- MEANING: the result is "at least this
-- many hidden documents among the best candidates", not the exact number of
-- hidden matching documents in the whole corpus. The exact number needs a
-- distance computation for every chunk (a sequential scan, 2.6 s warm and 14 s
-- cold at 500,000 chunks, after every search of an ordinary user); a hidden
-- match far down the ranking is no signal for the alarm anyway. The alarm
-- (securityAlertData) counts events, not this number; the number is stored in
-- audit.security_event.hidden_count.
--
-- Hidden means "not in knowledge.visible_document_ids()", the same rule the
-- read policies use.
--
-- Callable by ks_app only: the backend runs it on its own connection after
-- setting the caller's claims, in the background. An end user must never be
-- able to ask how many documents they cannot see match a query.
create or replace function knowledge.hidden_hits(
  p_vec          public.vector,
  p_query        text,
  p_pool         int,
  p_max_distance float8
) returns int
language plpgsql stable security definer
set search_path = ''
set plan_cache_mode = 'force_custom_plan'
set jit = off
as $$
declare
  v_ids uuid[];
  v_hidden int;
begin
  if auth.uid() is null or coalesce(knowledge.can_see_all(), false) then
    return 0;
  end if;
  v_ids := array(select knowledge.visible_document_ids());

  with vec as (
    select nearest.document_id
    from (
      select c.document_id, c.embedding operator(public.<=>) p_vec as dist
      from public.document_chunks c
      join public.documents d on d.id = c.document_id
      where c.embedding is not null
        and d.valid
        and (d.valid_from is null or d.valid_from <= now())
        and (d.valid_until is null or d.valid_until >= now())
      order by c.embedding operator(public.<=>) p_vec
      limit p_pool
    ) nearest
    where nearest.dist <= p_max_distance
  ),
  fts as (
    select c.document_id
    from public.document_chunks c
    join public.documents d on d.id = c.document_id
    where c.fts @@ websearch_to_tsquery('simple', p_query)
      and d.valid
      and (d.valid_from is null or d.valid_from <= now())
      and (d.valid_until is null or d.valid_until >= now())
    order by ts_rank(c.fts, websearch_to_tsquery('simple', p_query)) desc
    limit p_pool
  )
  select count(distinct cand.document_id)::int into v_hidden
  from (select vec.document_id from vec union all select fts.document_id from fts) cand
  where not (cand.document_id = any (v_ids));

  return v_hidden;
end
$$;

revoke all on function knowledge.hidden_hits(public.vector, text, int, float8) from public;
grant execute on function knowledge.hidden_hits(public.vector, text, int, float8) to ks_app;

-- The shadow query no longer reads the tables on ks_app's own connection; the
-- function does. The grants 0034 gave ks_app for it go. What stays on
-- documents (id, title) is what the seeds read.
revoke select (document_id, fts, embedding) on public.document_chunks from ks_app;
revoke select (valid, valid_from, valid_until) on public.documents from ks_app;
revoke select on public.document_departments, public.departments, public.department_groups from ks_app;


commit;
