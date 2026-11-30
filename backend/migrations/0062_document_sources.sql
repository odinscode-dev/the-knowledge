-- 0062_document_sources.sql — documents mirrored from repositories.
--
-- README and decision records (ADR) of repositories on the own Forgejo are mirrored as
-- documents: a push webhook tells the backend which files changed, it fetches them and
-- stores them. Such a document belongs to its file: it is changed in the repository,
-- never here. A trigger refuses every change to its title or text and its deletion,
-- whatever path it comes from (web, REST, MCP); only the backend's sync, which marks
-- its transaction with ks.source_sync = 'on', may. Approval and departments stay
-- changeable like on any document. The database owner (migrations, restores,
-- maintenance) is not affected.

begin;

create table public.document_sources (
  document_id  uuid primary key references public.documents(id) on delete cascade,
  repository   text not null check (char_length(repository) between 1 and 200),
  path         text not null check (char_length(path) between 1 and 500),
  commit_sha   text not null default '' check (char_length(commit_sha) <= 64),
  synced_at    timestamptz not null default now(),
  unique (repository, path)
);

alter table public.document_sources enable row level security;

create policy document_sources_read on public.document_sources
  for select to authenticated using (
    ((select knowledge.can_see_all()) and document_id not in (select knowledge.trashed_document_ids()))
    or document_id in (select knowledge.visible_document_ids())
  );
create policy document_sources_sync on public.document_sources
  for select to ks_app using (true);

grant select on public.document_sources to authenticated, ks_app;

-- The sync records where a document comes from (ks_app only: nobody can make a
-- document read-only, or writable again, by hand).
create or replace function knowledge.record_document_source(p_document uuid, p_repository text, p_path text, p_commit text)
  returns void language sql security definer set search_path = '' as $$
  insert into public.document_sources (document_id, repository, path, commit_sha, synced_at)
  values (p_document, p_repository, p_path, coalesce(p_commit, ''), now())
  on conflict (document_id) do update set
    repository = excluded.repository, path = excluded.path,
    commit_sha = excluded.commit_sha, synced_at = now()
$$;
revoke all on function knowledge.record_document_source(uuid, text, text, text) from public;
grant execute on function knowledge.record_document_source(uuid, text, text, text) to ks_app;

create or replace function knowledge.protect_sourced_document() returns trigger
  language plpgsql security definer set search_path = '' as $$
begin
  if current_setting('ks.source_sync', true) = 'on' then
    return coalesce(new, old);
  end if;
  -- The protection is against the application's paths: a request runs as
  -- `authenticated` (db.WithUser), background work as ks_app. The database owner —
  -- migrations, a restore, maintenance by hand — is not stopped.
  if coalesce(current_setting('role', true), 'none') <> 'authenticated' and session_user <> 'ks_app' then
    return coalesce(new, old);
  end if;
  -- Only the sync puts a mirrored document into the trash (its file was removed), so
  -- one already there may be purged — by an admin or the retention job.
  if tg_op = 'DELETE' and old.deleted_at is not null then
    return old;
  end if;
  if exists (select 1 from public.document_sources s where s.document_id = old.id) then
    if tg_op = 'DELETE'
       or new.title is distinct from old.title
       or new.text is distinct from old.text
       or new.deleted_at is distinct from old.deleted_at then
      raise exception 'this document mirrors a file in a repository and is read-only here: change the file in the repository'
        using errcode = 'P0001';
    end if;
  end if;
  return coalesce(new, old);
end
$$;

create trigger documents_protect_sourced
  before update or delete on public.documents
  for each row execute function knowledge.protect_sourced_document();

commit;
