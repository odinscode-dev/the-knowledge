-- 0032_purge_document_versions.sql — a deliberate way to remove archived
-- document versions.
--
-- document_versions is append-only (0015): no delete policy, no delete grant.
-- That protects history against accidents, but it also means content that has
-- to disappear (a term that must no longer be traceable, a wrongly stored
-- secret) stays readable in old versions after the document itself was
-- corrected. Only deleting the whole document removed them.
--
-- The append-only protection stays. What is added is ONE narrow door:
-- knowledge.purge_document_versions, security definer, admin/supervisor only,
-- always audited. The table itself is still not deletable by anyone else.
--
-- Version numbers must never be reused after a purge. Audit rows name the
-- version an edit superseded (detail.archived_version); if the highest
-- version were purged and archiveVersion allocated max()+1 again, an old audit
-- row would suddenly point at a different version. documents.version_counter
-- remembers the highest number ever allocated, so numbering stays monotone and
-- gaps stay gaps.

begin;

alter table public.documents add column version_counter int not null default 0;

comment on column public.documents.version_counter is
  'Highest document_versions.version_number ever allocated for this document. '
  'Survives purge_document_versions so a number is never handed out twice.';

update public.documents d
set version_counter = v.highest
from (
  select document_id, max(version_number) as highest
  from public.document_versions group by document_id
) v
where v.document_id = d.id;

-- Removes the archived versions of one document whose number lies within
-- [p_from, p_to] (NULL = unbounded on that side; both NULL = all of them),
-- together with their chunk snapshots (on delete cascade). The live document
-- is not touched. Returns how many versions were removed.
--
-- The audit row records which numbers went, never what they contained.
create or replace function knowledge.purge_document_versions(
  p_document_id uuid, p_from int default null, p_to int default null
) returns int
  language plpgsql security definer set search_path = '' as $$
declare
  removed int[];
begin
  if not knowledge.can_see_all() then
    raise exception 'not allowed to purge document versions' using errcode = '42501';
  end if;

  select coalesce(array_agg(version_number order by version_number), '{}')
    into removed
  from public.document_versions
  where document_id = p_document_id
    and (p_from is null or version_number >= p_from)
    and (p_to is null or version_number <= p_to);

  if cardinality(removed) = 0 then
    return 0;
  end if;

  update public.documents
  set version_counter = greatest(version_counter, removed[cardinality(removed)])
  where id = p_document_id;

  delete from public.document_versions
  where document_id = p_document_id and version_number = any(removed);

  perform audit.log_event(
    'document', p_document_id, 'purge_versions',
    jsonb_build_object('removed', cardinality(removed), 'version_numbers', to_jsonb(removed))
  );
  return cardinality(removed);
end;
$$;

commit;
