-- 0049_curator_chunk_checks.sql — the curator judges a chunk by what it holds, not by its
-- length (calibration after the first run in production).
--
-- tiny_chunks reported every chunk under 80 characters. The sample of its 49 findings showed
-- two different things under that one length: headings torn off their content (a defect) and
-- short, complete statements such as "Datenblatt Version 1.4." (a chunk exactly as small as it
-- should be). Length cannot tell them apart, so the check goes, and two replace it:
--
--   heading_only {"chunks": n, "heading_only": m}  chunks that hold nothing but headings and
--                                                   rules: the content went into the next one
--   torn_intro   {"chunks": n, "torn": m}          chunks that end on a colon: the sentence
--                                                   announcing a list, a table or code is cut
--                                                   off from it
--
-- The open tiny_chunks findings are resolved here, not left to the next run: until then the
-- report would show a kind the backend no longer knows.

begin;

drop function knowledge.curator_structure(uuid[], boolean, int, int, float8, int, int, int, int);

create function knowledge.curator_structure(
  p_with_edges     uuid[],
  p_check_edges    boolean,
  p_max_text_chars int,
  p_near_chars     int,
  p_near_share     float8,
  p_min_chunks     int,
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
  chunks as (
    -- body: the chunk without its markdown headings, rules and white space.
    select c.document_id, c.content,
           btrim(regexp_replace(
             regexp_replace(c.content, '(^|\n)[ \t]*(#{1,6}[ \t][^\n]*|-{3,}|\*{3,})[ \t]*(?=\n|$)', '\1', 'g'),
             '\s+', ' ', 'g')) as body
    from public.document_chunks c
    join docs on docs.id = c.document_id
  ),
  chunk_stats as (
    select ch.document_id,
           count(*)::int as chunks,
           (count(*) filter (where char_length(ch.content) >= p_near_chars))::int as at_limit,
           (count(*) filter (where ch.body = ''))::int as heading_only,
           (count(*) filter (where ch.body ~ ':$'))::int as torn
    from chunks ch
    group by ch.document_id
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
  select cs.document_id, 'heading_only', jsonb_build_object('chunks', cs.chunks, 'heading_only', cs.heading_only)
  from chunk_stats cs
  where cs.heading_only > 0

  union all
  select cs.document_id, 'torn_intro', jsonb_build_object('chunks', cs.chunks, 'torn', cs.torn)
  from chunk_stats cs
  where cs.torn > 0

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

revoke all on function knowledge.curator_structure(uuid[], boolean, int, int, float8, int, int, int) from public;
grant execute on function knowledge.curator_structure(uuid[], boolean, int, int, float8, int, int, int) to ks_app;

update curator.finding set resolved_at = now() where kind = 'tiny_chunks' and resolved_at is null;

commit;
