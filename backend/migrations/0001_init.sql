-- 0001_init.sql — The Knowledge: initial schema + RLS.
--
-- Implements the two-dimension RBAC model and document metadata.
--
-- Apply AFTER the stack is up (GoTrue must have created auth.users): `just migrate`.
-- Visibility rule: a document is visible only when BOTH dimensions match —
-- clearance >= classification AND group membership (or company-wide). Rows that
-- do not match are filtered by RLS: silent zero results, never an error.

begin;

create extension if not exists vector;

create schema if not exists knowledge;   -- helper functions
create schema if not exists auth_admin;   -- MCP tokens (never exposed to authenticated)
create schema if not exists audit;        -- security events (never exposed to authenticated)

-- ---------------------------------------------------------------------------
-- Reference: classification levels (ordered; per-installation configurable)
-- ---------------------------------------------------------------------------
create table public.classification_levels (
  rank             int primary key,           -- higher = more secret
  name             text not null unique,
  -- Two-tier visibility: may the mere existence/metadata be seen without
  -- content clearance? Strict single-tier is used in v1; this flag prepares
  -- the per-level relaxation for lower levels (top secret stays fully hidden).
  metadata_visible boolean not null default false
);

insert into public.classification_levels (rank, name, metadata_visible) values
  (0, 'oeffentlich',   true),
  (1, 'intern',        true),
  (2, 'vertraulich',   false),
  (3, 'streng_geheim', false);

-- ---------------------------------------------------------------------------
-- Groups / departments and per-user profile + memberships
-- ---------------------------------------------------------------------------
create table public.groups (
  id         uuid primary key default gen_random_uuid(),
  name       text not null unique,
  created_at timestamptz not null default now()
);

create table public.profiles (
  user_id            uuid primary key references auth.users(id) on delete cascade,
  display_name       text,
  max_clearance_rank int not null default 0,
  is_admin           boolean not null default false,
  created_at         timestamptz not null default now()
);

create table public.memberships (
  id         uuid primary key default gen_random_uuid(),
  user_id    uuid not null references auth.users(id) on delete cascade,
  group_id   uuid not null references public.groups(id) on delete cascade,
  role       text not null default 'reader' check (role in ('reader', 'author', 'approver')),
  created_at timestamptz not null default now(),
  unique (user_id, group_id)
);

-- ---------------------------------------------------------------------------
-- Helper: most restrictive rank (default for new documents = safest)
-- ---------------------------------------------------------------------------
create function knowledge.max_classification_rank() returns int
  language sql stable security definer set search_path = '' as $$
  select coalesce(max(rank), 0) from public.classification_levels
$$;

-- ---------------------------------------------------------------------------
-- Documents (metadata) and their embedded chunks
-- ---------------------------------------------------------------------------
create table public.documents (
  id                    uuid primary key default gen_random_uuid(),
  title                 text not null,
  -- New documents default to the MOST restrictive level (KI-first safety).
  classification_rank   int not null default knowledge.max_classification_rank()
                          references public.classification_levels(rank),
  owner_group_id        uuid references public.groups(id),
  shared_with_group_ids uuid[] not null default '{}',
  company_wide          boolean not null default false,
  owner_user_id         uuid references auth.users(id),  -- steward
  -- Validity (time dimension); valid_until NULL = unbefristet.
  valid                 boolean not null default true,
  valid_from            timestamptz,
  valid_until           timestamptz,
  -- DSGVO: marks documents that name persons, so they are findable for redaction.
  has_person_reference  boolean not null default false,
  -- Physical file location in Supabase Storage.
  storage_path          text,
  -- Provenance (name + timestamp).
  created_by_name       text,
  created_at            timestamptz not null default now(),
  approved_by_name      text,
  approved_at           timestamptz,
  changed_by_name       text,
  changed_at            timestamptz
);

create index documents_classification_idx on public.documents (classification_rank);
create index documents_owner_group_idx on public.documents (owner_group_id);
create index documents_shared_with_idx on public.documents using gin (shared_with_group_ids);
create index documents_validity_idx on public.documents (valid, valid_from, valid_until);

create table public.document_chunks (
  id          uuid primary key default gen_random_uuid(),
  document_id uuid not null references public.documents(id) on delete cascade,
  chunk_index int not null,
  content     text not null,
  -- BGE-M3 dense embedding dimension.
  embedding   vector(1024),
  -- Full-text vector for the keyword half of the hybrid search.
  fts         tsvector generated always as (to_tsvector('simple', content)) stored,
  unique (document_id, chunk_index)
);

create index document_chunks_fts_idx on public.document_chunks using gin (fts);
create index document_chunks_embedding_idx
  on public.document_chunks using hnsw (embedding vector_cosine_ops);

-- ---------------------------------------------------------------------------
-- RLS helper functions (SECURITY DEFINER: read clearance/groups bypassing RLS)
-- ---------------------------------------------------------------------------
create function knowledge.is_admin() returns boolean
  language sql stable security definer set search_path = '' as $$
  select coalesce((select p.is_admin from public.profiles p where p.user_id = auth.uid()), false)
$$;

create function knowledge.current_max_clearance() returns int
  language sql stable security definer set search_path = '' as $$
  select coalesce((select p.max_clearance_rank from public.profiles p where p.user_id = auth.uid()), 0)
$$;

create function knowledge.user_group_ids() returns uuid[]
  language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(m.group_id), '{}'::uuid[])
  from public.memberships m where m.user_id = auth.uid()
$$;

create function knowledge.user_writable_group_ids() returns uuid[]
  language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(m.group_id), '{}'::uuid[])
  from public.memberships m
  where m.user_id = auth.uid() and m.role in ('author', 'approver')
$$;

create function knowledge.can_access_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and (
        knowledge.is_admin()
        or (
          knowledge.current_max_clearance() >= d.classification_rank
          and (
            d.company_wide
            or d.owner_group_id = any (knowledge.user_group_ids())
            or d.shared_with_group_ids && knowledge.user_group_ids()
          )
        )
      )
  )
$$;

create function knowledge.can_write_document(doc_id uuid) returns boolean
  language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.documents d
    where d.id = doc_id
      and (
        knowledge.is_admin()
        or d.owner_group_id = any (knowledge.user_writable_group_ids())
      )
  )
$$;

-- ---------------------------------------------------------------------------
-- RLS: reference + membership tables
-- ---------------------------------------------------------------------------
alter table public.classification_levels enable row level security;
create policy classification_levels_read on public.classification_levels
  for select to authenticated using (true);

alter table public.groups enable row level security;
create policy groups_read on public.groups
  for select to authenticated using (true);

alter table public.profiles enable row level security;
create policy profiles_read_self_or_admin on public.profiles
  for select to authenticated using (user_id = auth.uid() or knowledge.is_admin());

alter table public.memberships enable row level security;
create policy memberships_read_self_or_admin on public.memberships
  for select to authenticated using (user_id = auth.uid() or knowledge.is_admin());

-- ---------------------------------------------------------------------------
-- RLS: documents — the two-dimension visibility rule (silent zero results)
-- ---------------------------------------------------------------------------
alter table public.documents enable row level security;

create policy documents_read on public.documents
  for select to authenticated using (
    knowledge.is_admin()
    or (
      knowledge.current_max_clearance() >= classification_rank
      and (
        company_wide
        or owner_group_id = any (knowledge.user_group_ids())
        or shared_with_group_ids && knowledge.user_group_ids()
      )
    )
  );

create policy documents_insert on public.documents
  for insert to authenticated with check (
    knowledge.is_admin() or owner_group_id = any (knowledge.user_writable_group_ids())
  );

create policy documents_update on public.documents
  for update to authenticated
  using (knowledge.is_admin() or owner_group_id = any (knowledge.user_writable_group_ids()))
  with check (knowledge.is_admin() or owner_group_id = any (knowledge.user_writable_group_ids()));

create policy documents_delete on public.documents
  for delete to authenticated using (knowledge.is_admin());

-- ---------------------------------------------------------------------------
-- RLS: chunks follow their parent document
-- ---------------------------------------------------------------------------
alter table public.document_chunks enable row level security;

create policy document_chunks_read on public.document_chunks
  for select to authenticated using (knowledge.can_access_document(document_id));

create policy document_chunks_insert on public.document_chunks
  for insert to authenticated with check (knowledge.can_write_document(document_id));

create policy document_chunks_update on public.document_chunks
  for update to authenticated
  using (knowledge.can_write_document(document_id))
  with check (knowledge.can_write_document(document_id));

create policy document_chunks_delete on public.document_chunks
  for delete to authenticated using (knowledge.is_admin());

-- ---------------------------------------------------------------------------
-- Infra tables: never exposed to `authenticated`. Only the backend via
-- service_role (which bypasses RLS) may touch them.
-- ---------------------------------------------------------------------------
create table auth_admin.mcp_tokens (
  id                uuid primary key default gen_random_uuid(),
  token_hash        text not null unique,   -- sha256, never the plaintext
  supabase_user_id  uuid not null references auth.users(id) on delete cascade,
  label             text,
  scopes            text[],
  created_at        timestamptz not null default now(),
  expires_at        timestamptz,
  last_used_at      timestamptz,
  revoked_at        timestamptz
);
alter table auth_admin.mcp_tokens enable row level security;  -- no policy = deny all

create table audit.security_event (
  id                            bigint generated always as identity primary key,
  occurred_at                   timestamptz not null default now(),
  supabase_user_id              uuid not null,
  tool_name                     text not null,
  hidden_count                  int not null,   -- > 0, else no row is written
  highest_hidden_classification text not null
);
alter table audit.security_event enable row level security;  -- no policy = deny all

-- ---------------------------------------------------------------------------
-- Grants. authenticated gets table privileges; RLS then filters the rows.
-- service_role (bypasses RLS) manages everything, incl. the infra schemas.
-- ---------------------------------------------------------------------------
grant usage on schema knowledge to authenticated;
grant execute on all functions in schema knowledge to authenticated;

grant select on public.classification_levels, public.groups, public.profiles, public.memberships to authenticated;
grant select, insert, update, delete on public.documents, public.document_chunks to authenticated;

grant usage on schema knowledge, auth_admin, audit to service_role;
grant all on all tables in schema public to service_role;
grant all on all tables in schema auth_admin to service_role;
grant all on all tables in schema audit to service_role;
grant execute on all functions in schema knowledge to service_role;

-- ---------------------------------------------------------------------------
-- Migration bookkeeping (for the future backend-owned runner)
-- ---------------------------------------------------------------------------
create table if not exists knowledge.schema_migrations (
  version    text primary key,
  applied_at timestamptz not null default now()
);
insert into knowledge.schema_migrations (version) values ('0001');

commit;
