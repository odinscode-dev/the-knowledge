-- 0051_curator_twins.sql — duplicate candidates from the chunk vectors.
--
-- Two documents are a duplicate candidate when several of their passages are near twins: the
-- same statement, written twice. A full nearest-neighbour search over every chunk takes minutes
-- (measured on production, 6212 chunks: 2 min 47 s), too long for every run. So the search is
-- incremental: each chunk is searched once, when it is new (an update of a document replaces
-- its chunks, so a changed document is searched again), and its twins are kept, in both
-- directions, so an older chunk learns about a new twin too. A run searches at most a batch of
-- chunks; a fresh installation catches up over a few runs.
--
-- A passage that has twins in several other documents is a template (a disclaimer, a shared
-- introduction, the common specification of sibling devices), not evidence of a duplicate:
-- it is left out. The thresholds are calibrated on samples (see the ticket) and passed in.

begin;

-- Every chunk searched for twins, and when.
create table curator.chunk_scan (
  chunk_id   uuid primary key references public.document_chunks(id) on delete cascade,
  scanned_at timestamptz not null default now()
);

-- A pair of chunks of different documents closer than the search threshold, in both
-- directions.
create table curator.chunk_twin (
  chunk_id      uuid not null references public.document_chunks(id) on delete cascade,
  twin_chunk_id uuid not null references public.document_chunks(id) on delete cascade,
  distance      float8 not null check (distance >= 0),
  primary key (chunk_id, twin_chunk_id)
);
create index chunk_twin_twin_idx on curator.chunk_twin (twin_chunk_id);

alter table curator.chunk_scan enable row level security;  -- no policy = deny all
alter table curator.chunk_twin enable row level security;  -- no policy = deny all
-- ks_app reads and writes them only through the functions below.

-- knowledge.curator_scan_twins searches up to p_limit chunks not searched yet (of documents not
-- in the trash) for twins closer than p_max_distance in other documents, keeps them in both
-- directions and marks the chunks searched. Returns how many it searched.
create function knowledge.curator_scan_twins(p_limit int, p_max_distance float8)
returns int
language plpgsql volatile security definer
set search_path = ''
set jit = off
as $$
declare
  scanned int;
begin
  -- The same index settings the search uses: iterate the index until the filter is met.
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
    order by c.id
    limit p_limit
  ),
  found as (
    select b.id as chunk_id, n.id as twin_chunk_id, n.distance
    from batch b
    cross join lateral (
      select x.id, b.embedding operator(public.<=>) x.embedding as distance
      from public.document_chunks x
      join public.documents xd on xd.id = x.document_id
        and xd.deleted_at is null and xd.valid
        and (xd.valid_until is null or xd.valid_until >= now())
      where x.document_id <> b.document_id
        and (b.embedding operator(public.<=>) x.embedding) < p_max_distance
      order by b.embedding operator(public.<=>) x.embedding
      limit 20
    ) n
  ),
  twins as (
    insert into curator.chunk_twin (chunk_id, twin_chunk_id, distance)
    select chunk_id, twin_chunk_id, min(distance)
    from (
      select chunk_id, twin_chunk_id, distance from found
      union all
      select twin_chunk_id, chunk_id, distance from found
    ) both_ways
    group by chunk_id, twin_chunk_id
    on conflict (chunk_id, twin_chunk_id) do update set distance = excluded.distance
    returning 1
  ),
  marked as (
    insert into curator.chunk_scan (chunk_id)
    select id from batch
    on conflict (chunk_id) do nothing
    returning 1
  )
  select count(*) into scanned from marked;
  return scanned;
end;
$$;

revoke all on function knowledge.curator_scan_twins(int, float8) from public;
grant execute on function knowledge.curator_scan_twins(int, float8) to ks_app;

-- knowledge.curator_duplicates names the duplicate candidates among documents in force (an
-- invalidated or expired document is a decision already made). Evidence is a passage with a
-- twin closer than p_max_distance; a passage with twins in p_template_docs or more other
-- documents is a template and does not count. A pair is a candidate with at least p_min_twins
-- such passages, or when they make up at least p_min_share of one document's passages. Both
-- documents get the finding:
--   duplicate_candidate {"partners": [{"document_id", "twins", "share"}], "count": n}
create function knowledge.curator_duplicates(
  p_max_distance  float8,
  p_template_docs int,
  p_min_twins     int,
  p_min_share     float8
) returns table (document_id uuid, kind text, detail jsonb)
language sql stable security definer
set search_path = ''
set jit = off
as $$
  with in_force as (
    select d.id
    from public.documents d
    where d.deleted_at is null and d.valid and (d.valid_until is null or d.valid_until >= now())
  ),
  tw as (
    select t.chunk_id, ca.document_id as da, cb.document_id as db
    from curator.chunk_twin t
    join public.document_chunks ca on ca.id = t.chunk_id
    join public.documents da on da.id = ca.document_id
      and da.deleted_at is null and da.valid
      and (da.valid_until is null or da.valid_until >= now())
    join public.document_chunks cb on cb.id = t.twin_chunk_id
    join public.documents db on db.id = cb.document_id
      and db.deleted_at is null and db.valid
      and (db.valid_until is null or db.valid_until >= now())
    where t.distance < p_max_distance
  ),
  spread as (
    select tw.chunk_id, count(distinct tw.db) as docs
    from tw
    group by tw.chunk_id
  ),
  evidence as (
    select tw.da, tw.db, count(distinct tw.chunk_id)::int as twins
    from tw
    join spread s on s.chunk_id = tw.chunk_id
    where s.docs < p_template_docs
      and tw.da in (select id from in_force)
      and tw.db in (select id from in_force)
    group by tw.da, tw.db
  ),
  chunk_counts as (
    select c.document_id, count(*) as n
    from public.document_chunks c
    join in_force f on f.id = c.document_id
    group by c.document_id
  ),
  pairs as (
    select least(e.da, e.db) as a, greatest(e.da, e.db) as b,
           max(e.twins) as twins, max(e.twins::float8 / cc.n) as share
    from evidence e
    join chunk_counts cc on cc.document_id = e.da
    group by least(e.da, e.db), greatest(e.da, e.db)
    having max(e.twins) >= p_min_twins or max(e.twins::float8 / cc.n) >= p_min_share
  ),
  sides as (
    select a as doc, b as other, twins, share from pairs
    union all
    select b, a, twins, share from pairs
  )
  select s.doc, 'duplicate_candidate',
         jsonb_build_object(
           'partners', jsonb_agg(jsonb_build_object('document_id', s.other, 'twins', s.twins,
                                                    'share', round(s.share::numeric, 2))
                                 order by s.share desc, s.other),
           'count', count(*))
  from sides s
  group by s.doc
$$;

revoke all on function knowledge.curator_duplicates(float8, int, int, float8) from public;
grant execute on function knowledge.curator_duplicates(float8, int, int, float8) to ks_app;

-- knowledge.curator_twin_pairs lists the twin passages of two documents, by chunk id and
-- position, closest first, for showing them side by side. No text: the caller reads that under
-- the person's own rights.
create function knowledge.curator_twin_pairs(p_a uuid, p_b uuid, p_max_distance float8)
returns table (chunk_a uuid, index_a int, chunk_b uuid, index_b int, distance float8)
language sql stable security definer
set search_path = ''
as $$
  select ca.id, ca.chunk_index, cb.id, cb.chunk_index, t.distance
  from curator.chunk_twin t
  join public.document_chunks ca on ca.id = t.chunk_id and ca.document_id = p_a
  join public.document_chunks cb on cb.id = t.twin_chunk_id and cb.document_id = p_b
  where t.distance < p_max_distance
  order by t.distance, ca.chunk_index
  limit 50
$$;

revoke all on function knowledge.curator_twin_pairs(uuid, uuid, float8) from public;
grant execute on function knowledge.curator_twin_pairs(uuid, uuid, float8) to ks_app;

commit;
