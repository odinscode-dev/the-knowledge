-- 0060_weekly_digest.sql — the numbers of the weekly overview.
--
-- Once a week each notification channel that subscribed to "digest" receives an
-- overview: new and changed documents (in total and per department), what expires
-- soon, what waits for approval, and the curator's open findings. Like the other
-- notifications it names no accounts and no document titles, only numbers (and the
-- department names the numbers belong to). One function, callable by ks_app only, as
-- for notification_counts.

begin;

create or replace function knowledge.digest_counts(
  p_since          timestamptz,
  p_expiring_days  int,
  out new_documents     int,
  out changed_documents int,
  out expiring          int,
  out waiting           int,
  out curator_open      int,
  out departments       jsonb
) language sql stable security definer set search_path = '' as $$
  with live as (
    select d.id, d.created_at, d.changed_at
    from public.documents d
    where d.deleted_at is null
  ), active as (
    select l.id,
           l.created_at >= p_since as is_new,
           l.created_at < p_since and l.changed_at >= p_since as is_changed
    from live l
    where l.created_at >= p_since or l.changed_at >= p_since
  )
  select
    (select count(*)::int from active where is_new),
    (select count(*)::int from active where is_changed),
    (select count(*)::int from public.documents d
      where d.deleted_at is null and d.approved_at is not null and d.valid
        and d.valid_until is not null and d.valid_until >= now()
        and d.valid_until <= now() + make_interval(days => p_expiring_days)),
    (select count(*)::int from public.documents d
      where d.deleted_at is null and d.approved_at is null and d.rejected_at is null),
    coalesce((select r.open_count from curator.run r
              where r.finished_at is not null and r.error is null
              order by r.finished_at desc limit 1), 0),
    coalesce((
      select jsonb_agg(jsonb_build_object('name', x.name, 'new', x.n_new, 'changed', x.n_changed)
                       order by x.n_new + x.n_changed desc, x.name)
      from (
        select dep.name,
               count(*) filter (where a.is_new)::int as n_new,
               count(*) filter (where a.is_changed)::int as n_changed
        from active a
        join public.document_departments dd on dd.document_id = a.id
        join public.departments dep on dep.id = dd.department_id
        group by dep.name
        order by count(*) desc, dep.name
        limit 10
      ) x), '[]'::jsonb)
$$;
revoke all on function knowledge.digest_counts(timestamptz, int) from public;
grant execute on function knowledge.digest_counts(timestamptz, int) to ks_app;

commit;
