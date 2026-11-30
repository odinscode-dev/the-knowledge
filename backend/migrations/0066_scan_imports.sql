-- 0066_scan_imports.sql — scanned pages and photos become one text.
--
-- An import is one work (say a book chapter in three PDFs): its files in order, the
-- source (a book with title, edition and the printed number of the first page, or a
-- title naming the source), and the departments the document will be filed under.
-- A background job reads every file page by page into import_pages (picture, text,
-- how sure the recognition was); the owner or their agent corrects pages, then the
-- import becomes a document with page markers and the files as attachments.
--
-- Everything belongs to the account that uploaded it; nobody else sees it, staff
-- included (the pages may be photographed books). The background job finds queued
-- imports through knowledge.claim_import() only, and then works with the owner's
-- rights.

begin;

create table public.imports (
  id            uuid primary key default gen_random_uuid(),
  owner_user_id uuid not null default auth.uid() references auth.users(id) on delete cascade,
  title         text not null default '' check (char_length(title) <= 500),
  book_title    text check (char_length(book_title) between 1 and 300),
  book_edition  text check (char_length(book_edition) between 1 and 100),
  first_page    int not null default 1 check (first_page between 0 and 100000),
  departments   text[] not null default '{}',
  status        text not null default 'queued'
                check (status in ('queued', 'processing', 'ready', 'failed', 'done')),
  progress      text not null default '',
  error         text not null default '',
  lease_until   timestamptz,
  attempts      int not null default 0,
  document_id   uuid references public.documents(id) on delete set null,
  created_at    timestamptz not null default now(),
  updated_at    timestamptz not null default now(),
  constraint imports_book_complete check ((book_title is null) = (book_edition is null)),
  constraint imports_source check (book_title is not null or char_length(title) > 0)
);
create index imports_owner_idx on public.imports (owner_user_id, created_at desc);
create index imports_queue_idx on public.imports (status, created_at) where status in ('queued', 'processing');

create table public.import_files (
  id            uuid primary key default gen_random_uuid(),
  import_id     uuid not null references public.imports(id) on delete cascade,
  position      int not null,
  filename      text not null check (char_length(filename) between 1 and 255),
  content_type  text not null,
  size_bytes    bigint not null,
  storage_path  text not null,
  unique (import_id, position)
);

create table public.import_pages (
  id            uuid primary key default gen_random_uuid(),
  import_id     uuid not null references public.imports(id) on delete cascade,
  position      int not null,
  file_id       uuid not null references public.import_files(id) on delete cascade,
  file_page     int not null,
  printed_page  int check (printed_page between 0 and 100000),
  skip          boolean not null default false,
  text          text not null default '' check (char_length(text) <= 100000),
  from_pdf      boolean not null default false,
  confidence    real,
  corrected     boolean not null default false,
  image_path    text,
  unique (import_id, position)
);

alter table public.imports      enable row level security;
alter table public.import_files enable row level security;
alter table public.import_pages enable row level security;

create policy imports_owner on public.imports for all to authenticated
  using (owner_user_id = auth.uid()) with check (owner_user_id = auth.uid());
create policy import_files_owner on public.import_files for all to authenticated
  using (import_id in (select id from public.imports where owner_user_id = auth.uid()))
  with check (import_id in (select id from public.imports where owner_user_id = auth.uid()));
create policy import_pages_owner on public.import_pages for all to authenticated
  using (import_id in (select id from public.imports where owner_user_id = auth.uid()))
  with check (import_id in (select id from public.imports where owner_user_id = auth.uid()));

grant select, insert, update, delete on public.imports, public.import_files, public.import_pages to authenticated;

-- The background job: take the oldest queued import (or one whose run was cut off)
-- and say whose it is; the job then reads and writes with that account's rights.
create function knowledge.claim_import(lease interval)
  returns table (import_id uuid, owner_user_id uuid)
  language sql security definer set search_path = '' as $$
  update public.imports i
     set status = 'processing', lease_until = now() + lease, attempts = i.attempts + 1, updated_at = now()
   where i.id = (
     select x.id from public.imports x
      where (x.status = 'queued' or (x.status = 'processing' and x.lease_until < now()))
        and x.attempts < 3
      order by x.created_at limit 1 for update skip locked)
  returning i.id, i.owner_user_id
$$;
revoke all on function knowledge.claim_import(interval) from public;
grant execute on function knowledge.claim_import(interval) to ks_app;

-- Imports whose run was cut off three times are given up.
create function knowledge.fail_stuck_imports()
  returns int language sql security definer set search_path = '' as $$
  with f as (
    update public.imports set status = 'failed', error = 'reading the files was interrupted three times', updated_at = now()
     where status = 'processing' and lease_until < now() and attempts >= 3
    returning 1)
  select count(*)::int from f
$$;
revoke all on function knowledge.fail_stuck_imports() from public;
grant execute on function knowledge.fail_stuck_imports() to ks_app;

commit;
