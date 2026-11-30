-- 0071_curator_active_twins.sql — exclude trashed and lapsed documents from twin search.
begin;

-- Keep the shipped function correct for databases that already applied 0051.
create or replace function knowledge.curator_scan_twins(p_limit int, p_max_distance float8)
returns int language plpgsql volatile security definer
set search_path = '' set jit = off
as $$
declare scanned int;
begin
  set local hnsw.ef_search = 40;
  set local hnsw.iterative_scan = relaxed_order;
  with batch as (
    select c.id, c.document_id, c.embedding
    from public.document_chunks c
    join public.documents d on d.id = c.document_id
      and d.deleted_at is null and d.valid
      and (d.valid_until is null or d.valid_until >= now())
    where c.embedding is not null
      and not exists (select 1 from curator.chunk_scan s where s.chunk_id = c.id)
    order by c.id limit p_limit
  ), found as (
    select b.id chunk_id, n.id twin_chunk_id, n.distance
    from batch b cross join lateral (
      select x.id, b.embedding operator(public.<=>) x.embedding distance
      from public.document_chunks x
      join public.documents d on d.id = x.document_id
        and d.deleted_at is null and d.valid
        and (d.valid_until is null or d.valid_until >= now())
      where x.document_id <> b.document_id
        and (b.embedding operator(public.<=>) x.embedding) < p_max_distance
      order by b.embedding operator(public.<=>) x.embedding limit 20
    ) n
  ), twins as (
    insert into curator.chunk_twin(chunk_id,twin_chunk_id,distance)
    select chunk_id,twin_chunk_id,min(distance) from (
      select chunk_id,twin_chunk_id,distance from found
      union all select twin_chunk_id,chunk_id,distance from found
    ) both_ways group by chunk_id,twin_chunk_id
    on conflict(chunk_id,twin_chunk_id) do update set distance=excluded.distance
    returning 1
  ), marked as (
    insert into curator.chunk_scan(chunk_id) select id from batch
    on conflict(chunk_id) do nothing returning 1
  ) select count(*) into scanned from marked;
  return scanned;
end $$;

create or replace function knowledge.curator_duplicates(p_max_distance float8, p_template_docs int, p_min_twins int, p_min_share float8)
returns table(document_id uuid, kind text, detail jsonb) language sql stable security definer
set search_path = '' set jit = off
as $$
with in_force as (
  select id from public.documents where deleted_at is null and valid and (valid_until is null or valid_until >= now())
), tw as (
  select t.chunk_id, ca.document_id da, cb.document_id db
  from curator.chunk_twin t
  join public.document_chunks ca on ca.id=t.chunk_id join in_force a on a.id=ca.document_id
  join public.document_chunks cb on cb.id=t.twin_chunk_id join in_force b on b.id=cb.document_id
  where t.distance < p_max_distance
), spread as (select chunk_id,count(distinct db) docs from tw group by chunk_id), evidence as (
  select tw.da,tw.db,count(distinct tw.chunk_id)::int twins from tw join spread s using(chunk_id)
  where s.docs < p_template_docs group by tw.da,tw.db
), chunk_counts as (select c.document_id,count(*) n from public.document_chunks c join in_force f on f.id=c.document_id group by c.document_id), pairs as (
  select least(e.da,e.db) a,greatest(e.da,e.db) b,max(e.twins) twins,max(e.twins::float8/cc.n) share
  from evidence e join chunk_counts cc on cc.document_id=e.da group by least(e.da,e.db),greatest(e.da,e.db)
  having max(e.twins)>=p_min_twins or max(e.twins::float8/cc.n)>=p_min_share
), sides as (select a doc,b other,twins,share from pairs union all select b,a,twins,share from pairs)
select s.doc,'duplicate_candidate',jsonb_build_object('partners',jsonb_agg(jsonb_build_object('document_id',s.other,'twins',s.twins,'share',round(s.share::numeric,2)) order by s.share desc,s.other),'count',count(*)) from sides s group by s.doc
$$;

revoke all on function knowledge.curator_scan_twins(int,float8), knowledge.curator_duplicates(float8,int,int,float8) from public;
grant execute on function knowledge.curator_scan_twins(int,float8), knowledge.curator_duplicates(float8,int,int,float8) to ks_app;
commit;
