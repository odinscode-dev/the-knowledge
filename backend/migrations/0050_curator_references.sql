-- 0050_curator_references.sql — the curator checks the references between documents.
--
-- A document refers to another in two ways: a graph entity of type "document" whose name is
-- the other document's UUID (the way the Agent Guide asks for), and the UUID written in the
-- text. The graph lives in another database, so the backend reads its references and passes
-- them in as pairs (p_src, p_dst); the text is read here.
--
-- Kinds and what detail carries:
--   broken_reference     {"targets": [...], "count": n}  the target does not exist or is in the
--                                                        trash
--   reference_to_invalid {"targets": [...], "count": n}  the target was marked invalid or is past
--                                                        its valid_until
--   malformed_reference  {"names": [...], "count": n}    a document entity whose name is not a
--                                                        UUID (a title, mostly): it links nowhere
--   legacy_reference     {"count": n}                    okf://<base>/<type>/<slug> addresses from
--                                                        the knowledge base before TK, which TK
--                                                        cannot follow (a text that only talks about
--                                                        okf:// is not one)
--
-- A UUID in the text counts as a reference only when it names a document, here or in the
-- trash: the text carries other ids too (artifact links, asset ids in URLs), and an id that
-- names nothing cannot be told apart from those. Such a reference to a document removed for
-- good is therefore not found; the graph reference is, since it names a document by type.
-- External URLs and DOIs stay out: the server does not fetch addresses from document texts
-- (Censor checks them from outside).

begin;

create function knowledge.curator_references(p_src uuid[], p_dst text[])
returns table (document_id uuid, kind text, detail jsonb)
language sql stable security definer
set search_path = ''
set jit = off
as $$
  with docs as (
    select d.id, d.text
    from public.documents d
    where d.deleted_at is null
  ),
  graph_refs as (
    select r.src, r.dst
    from unnest(p_src, p_dst) as r(src, dst)
    join docs on docs.id = r.src
  ),
  text_refs as (
    select docs.id as src, lower(m[1]) as dst
    from docs,
         regexp_matches(docs.text, '([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})', 'g') as m
  ),
  refs as (
    select src, dst, bool_or(from_graph) as from_graph
    from (
      select src, dst, true as from_graph from graph_refs
      union all
      select src, dst, false from text_refs
    ) all_refs
    where lower(dst) <> src::text
    group by src, dst
  ),
  judged as (
    select refs.src, refs.dst,
           case
             when refs.dst !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' then 'malformed'
             when t.id is null and refs.from_graph then 'missing'
             when t.id is null then null
             when t.deleted_at is not null then 'missing'
             when not t.valid or t.valid_until < now() then 'invalid'
           end as state
    from refs
    left join public.documents t on t.id::text = lower(refs.dst)
  )
  select j.src, 'broken_reference',
         jsonb_build_object('targets', (array_agg(j.dst order by j.dst))[1:20], 'count', count(*))
  from judged j where j.state = 'missing' group by j.src

  union all
  select j.src, 'reference_to_invalid',
         jsonb_build_object('targets', (array_agg(j.dst order by j.dst))[1:20], 'count', count(*))
  from judged j where j.state = 'invalid' group by j.src

  union all
  select j.src, 'malformed_reference',
         jsonb_build_object('names', (array_agg(left(j.dst, 120) order by j.dst))[1:20], 'count', count(*))
  from judged j where j.state = 'malformed' group by j.src

  union all
  select docs.id, 'legacy_reference',
         jsonb_build_object('count', (select count(*) from regexp_matches(docs.text, 'okf://[a-z0-9-]+/[a-z0-9-]+/[a-z0-9]', 'g')))
  from docs
  where docs.text ~ 'okf://[a-z0-9-]+/[a-z0-9-]+/[a-z0-9]'
$$;

revoke all on function knowledge.curator_references(uuid[], text[]) from public;
grant execute on function knowledge.curator_references(uuid[], text[]) to ks_app;

commit;
