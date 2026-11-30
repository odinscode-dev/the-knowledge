-- 0045_trash.sql — trash: deleting moves a document aside, it does not remove it.
--
-- A document in the trash carries deleted_at / deleted_by / deleted_by_name and
-- is invisible EVERYWHERE for everyone, administrators included: read policies,
-- the visible-set function, search (knowledge.search_chunks, knowledge.hidden_hits),
-- the notification counts, the write checks. Its rows, files and graph edges stay
-- until it is removed for good. The graph needs no change: an edge is shown only
-- when every document behind it passes the caller's read policy (httpapi.exploreRelated,
-- doclist relations), and a trashed document does not.
--
-- Who may do what:
--   trash    the creator, admin, supervisor (the old delete rule)
--   restore  the creator, admin, supervisor
--   purge    admin, supervisor, at once; the retention job (app_settings.
--            trash_retention_days, default 30, 0 = remove as soon as trashed)
--
-- Everything that touches a trashed row is a SECURITY DEFINER function that does its
-- own role check, because the read policy hides the row from the caller.
--
-- Visibility rule for the child tables: admin and supervisor skip the per-row
-- membership test (a hashed set of every id would be built for nothing), so they
-- get the SMALL set of trashed ids instead (`not in`, a hashed subplan over the
-- partial index); everyone else is bound by visible_document_ids(), which no
-- longer contains a trashed id.

begin;

alter table public.documents
  add column deleted_at      timestamptz,
  add column deleted_by      uuid,
  add column deleted_by_name text;

create index documents_trashed_idx on public.documents (deleted_at) where deleted_at is not null;

alter table public.app_settings
  add column trash_retention_days int not null default 30
  check (trash_retention_days between 0 and 3650);

create or replace function knowledge.trashed_document_ids() returns setof uuid
  language sql stable security definer set search_path = '' as $$
  select id from public.documents where deleted_at is not null
$$;
revoke all on function knowledge.trashed_document_ids() from public;
grant execute on function knowledge.trashed_document_ids() to authenticated, ks_app;

create or replace function knowledge.visible_document_ids() returns setof uuid
  language sql stable security definer set search_path = '' as $$
  with me as (
    select auth.uid() as uid,
           knowledge.can_see_all() as all_docs,
           knowledge.user_group_ids() as gids
  ),
  vis_dept as (
    select dept.id
    from public.departments dept, me
    where dept.system_slug = 'public'
       or (dept.status = 'pending' and dept.owner_user_id = me.uid)
       or exists (
         select 1 from public.department_groups dg
         where dg.department_id = dept.id and dg.group_id = any (me.gids)
       )
  )
  select d.id from public.documents d, me where me.all_docs and d.deleted_at is null
  union
  select d.id
  from me
  join public.document_departments dd on dd.department_id in (select id from vis_dept)
  join public.documents d on d.id = dd.document_id
  where not me.all_docs
    and d.deleted_at is null
    and (d.approved_at is not null or d.owner_user_id = me.uid)
$$;

create or replace function knowledge.can_access_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and d.deleted_at is null
      and (
        knowledge.can_see_all()
        or (
          (d.approved_at is not null or d.owner_user_id = auth.uid())
          and knowledge.document_visible_via_department(d.id)
        )
      )
  )
$$;

create or replace function knowledge.can_write_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and d.deleted_at is null
      and (knowledge.can_see_all() or d.owner_user_id = auth.uid())
  )
$$;

drop policy documents_read on public.documents;
create policy documents_read on public.documents
  for select to authenticated using (
    deleted_at is null
    and (
      (select knowledge.can_see_all())
      or id in (select knowledge.visible_document_ids())
    )
  );

drop policy document_chunks_read on public.document_chunks;
create policy document_chunks_read on public.document_chunks
  for select to authenticated using (
    ((select knowledge.can_see_all()) and document_id not in (select knowledge.trashed_document_ids()))
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_departments_read on public.document_departments;
create policy document_departments_read on public.document_departments
  for select to authenticated using (
    ((select knowledge.can_see_all()) and document_id not in (select knowledge.trashed_document_ids()))
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_attachments_read on public.document_attachments;
create policy document_attachments_read on public.document_attachments
  for select to authenticated using (
    ((select knowledge.can_see_all()) and document_id not in (select knowledge.trashed_document_ids()))
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_versions_read on public.document_versions;
create policy document_versions_read on public.document_versions
  for select to authenticated using (
    ((select knowledge.can_see_all()) and document_id not in (select knowledge.trashed_document_ids()))
    or document_id in (select knowledge.visible_document_ids())
  );

drop policy document_version_chunks_read on public.document_version_chunks;
create policy document_version_chunks_read on public.document_version_chunks
  for select to authenticated using (
    exists (
      select 1 from public.document_versions dv
      where dv.id = version_id
        and (
          ((select knowledge.can_see_all()) and dv.document_id not in (select knowledge.trashed_document_ids()))
          or dv.document_id in (select knowledge.visible_document_ids())
        )
    )
  );

-- Search: a trashed document is in no arm. (search_chunks and hidden_hits as in
-- 0044, plus `d.deleted_at is null` next to the validity test of each arm.)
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
  v_q tsquery := knowledge.search_tsquery(p_query);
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
        and d.deleted_at is null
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
           ts_rank(c.fts, v_q) as rank,
           count(*) over () as total_matches
    from public.document_chunks c
    join public.documents d on d.id = c.document_id
    where c.fts @@ v_q
      and (v_all or c.document_id = any (v_ids))
      and d.valid
      and d.deleted_at is null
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
  v_q tsquery := knowledge.search_tsquery(p_query);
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
        and d.deleted_at is null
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
    where c.fts @@ v_q
      and d.valid
      and d.deleted_at is null
      and (d.valid_from is null or d.valid_from <= now())
      and (d.valid_until is null or d.valid_until >= now())
    order by ts_rank(c.fts, v_q) desc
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

-- Notification counts: the trash is not "waiting" and not "expiring".
create or replace function knowledge.notification_counts(
  p_waiting_hours      int,
  p_expiring_days      int,
  p_security_hours     int,
  p_security_threshold int,
  out waiting  int,
  out expiring int,
  out security int
) language sql stable security definer set search_path = '' as $$
  select
    (select count(*)::int from public.documents d
      where d.deleted_at is null
        and d.approved_at is null and d.rejected_at is null
        and d.created_at < now() - make_interval(hours => p_waiting_hours)),
    (select count(*)::int from public.documents d
      where d.deleted_at is null
        and d.approved_at is not null and d.valid
        and d.valid_until is not null
        and d.valid_until >= now()
        and d.valid_until <= now() + make_interval(days => p_expiring_days)),
    (select count(*)::int from (
        select e.supabase_user_id
        from audit.security_event e
        where e.occurred_at >= now() - make_interval(hours => p_security_hours)
        group by e.supabase_user_id
        having count(*) >= p_security_threshold
      ) pattern)
$$;
revoke all on function knowledge.notification_counts(int, int, int, int) from public;
grant execute on function knowledge.notification_counts(int, int, int, int) to ks_app;

-- ---------------------------------------------------------------------------
-- The trash itself. Each function does its own role check (the read policy hides
-- a trashed row), takes the caller from auth.uid(), and is callable by
-- `authenticated` only (purge_expired_trash: ks_app only).
-- ---------------------------------------------------------------------------

-- 'ok', 'not_found' (no such document or the caller cannot see it) or
-- 'forbidden' (visible, but not theirs to delete).
create or replace function knowledge.trash_document(p_id uuid) returns text
  language plpgsql security definer set search_path = '' as $$
declare
  v_owner uuid;
begin
  if auth.uid() is null or not (p_id in (select knowledge.visible_document_ids())) then
    return 'not_found';
  end if;
  select owner_user_id into v_owner from public.documents where id = p_id;
  if not (knowledge.can_see_all() or v_owner = auth.uid()) then
    return 'forbidden';
  end if;
  update public.documents
     set deleted_at = now(),
         deleted_by = auth.uid(),
         deleted_by_name = (select p.display_name from public.profiles p where p.user_id = auth.uid())
   where id = p_id and deleted_at is null;
  return 'ok';
end
$$;

-- 'ok' or 'not_found' (not in the trash, or in somebody else's trash).
create or replace function knowledge.restore_document(p_id uuid) returns text
  language plpgsql security definer set search_path = '' as $$
begin
  if auth.uid() is null then
    return 'not_found';
  end if;
  update public.documents
     set deleted_at = null, deleted_by = null, deleted_by_name = null
   where id = p_id
     and deleted_at is not null
     and (knowledge.can_see_all() or owner_user_id = auth.uid());
  return case when found then 'ok' else 'not_found' end;
end
$$;

-- The trash as the caller may see it: admin and supervisor everything, everyone
-- else their own. purge_after is null when the retention is 0 (removed at once).
create or replace function knowledge.list_trash() returns table (
  id              uuid,
  title           text,
  content_type    text,
  created_by_name text,
  deleted_at      timestamptz,
  deleted_by_name text,
  purge_after     timestamptz,
  chunk_count     int
) language sql stable security definer set search_path = '' as $$
  select d.id, d.title, d.content_type, d.created_by_name, d.deleted_at, d.deleted_by_name,
         d.deleted_at + make_interval(days => s.trash_retention_days),
         (select count(*) from public.document_chunks c where c.document_id = d.id)::int
  from public.documents d, public.app_settings s
  where s.id
    and d.deleted_at is not null
    and auth.uid() is not null
    and (knowledge.can_see_all() or d.owner_user_id = auth.uid())
  order by d.deleted_at desc, d.id
$$;

-- Removes a trashed document for good; returns what the backend must delete
-- outside the database (stored files). status: 'ok', 'not_found', 'forbidden'.
create or replace function knowledge.purge_trashed_document(p_id uuid) returns table (
  status               text,
  title                text,
  created_by_name      text,
  storage_path         text,
  storage_preview_path text,
  attachment_paths     text[]
) language plpgsql security definer set search_path = '' as $$
declare
  d public.documents%rowtype;
  v_paths text[];
begin
  if auth.uid() is null then
    return query select 'not_found'::text, null::text, null::text, null::text, null::text, null::text[];
    return;
  end if;
  if not knowledge.can_see_all() then
    return query select 'forbidden'::text, null::text, null::text, null::text, null::text, null::text[];
    return;
  end if;
  select * into d from public.documents where id = p_id and deleted_at is not null for update;
  if not found then
    return query select 'not_found'::text, null::text, null::text, null::text, null::text, null::text[];
    return;
  end if;
  v_paths := array(select a.storage_path from public.document_attachments a where a.document_id = p_id);
  delete from public.documents where id = p_id;
  return query select 'ok'::text, d.title, d.created_by_name, d.storage_path, d.storage_preview_path, v_paths;
end
$$;

-- The retention job (the backend, on its own connection): removes what has been
-- in the trash longer than app_settings.trash_retention_days, at most p_limit
-- documents per call, and returns what the backend must delete outside the database.
create or replace function knowledge.purge_expired_trash(p_limit int default 100) returns table (
  id                   uuid,
  title                text,
  created_by_name      text,
  storage_path         text,
  storage_preview_path text,
  attachment_paths     text[]
) language plpgsql security definer set search_path = '' as $$
declare
  d public.documents%rowtype;
  v_days int;
begin
  select trash_retention_days into v_days from public.app_settings where app_settings.id;
  for d in
    select x.* from public.documents x
    where x.deleted_at is not null
      and x.deleted_at + make_interval(days => v_days) <= now()
    order by x.deleted_at
    limit p_limit
    for update skip locked
  loop
    id := d.id;
    title := d.title;
    created_by_name := d.created_by_name;
    storage_path := d.storage_path;
    storage_preview_path := d.storage_preview_path;
    attachment_paths := array(select a.storage_path from public.document_attachments a where a.document_id = d.id);
    delete from public.documents where documents.id = d.id;
    return next;
  end loop;
end
$$;

revoke all on function knowledge.trash_document(uuid), knowledge.restore_document(uuid),
  knowledge.list_trash(), knowledge.purge_trashed_document(uuid), knowledge.purge_expired_trash(int) from public;
grant execute on function knowledge.trash_document(uuid), knowledge.restore_document(uuid),
  knowledge.list_trash(), knowledge.purge_trashed_document(uuid) to authenticated;
grant execute on function knowledge.purge_expired_trash(int) to ks_app;

-- The new column has no statistics yet; without them `deleted_at is null` is
-- estimated at a fraction of a percent and the planner starts the search arms
-- from `documents` instead of the GIN and HNSW indexes until the next
-- autoanalyze (found by TestSearchChunks_PlanUsesIndexes).
analyze public.documents;

commit;
