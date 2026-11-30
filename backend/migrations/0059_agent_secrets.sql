-- 0059_agent_secrets.sql — secrets an agent can use without seeing them.
--
-- Access keys for other services (ticket system, registries, APIs) used to sit in
-- plain text in an agent's own configuration. Here a person stores them, sealed with
-- KS_SECRETS_KEY like the SMTP password, and their agent uses them through TK: the
-- agent names the secret and the request, TK inserts the value and sends it
-- (call_with_secret). The agent never receives the value.
--
-- Each secret says how it is inserted (a header, or a query parameter, with a format
-- such as "Bearer {secret}") and to which hosts it may be sent; a request to any other
-- host is refused, so a secret cannot be steered somewhere else and TK cannot be used
-- to reach arbitrary addresses.
--
-- A secret belongs to the account that stored it and is visible to that account only,
-- admins included (like the working memory of 0056). Creating, changing and deleting
-- happens in the web interface only (internal/httpapi), never through a token; a token
-- may use secrets only when its owner switched that on for it (use_secrets).

begin;

create table public.agent_secrets (
  id             uuid primary key default gen_random_uuid(),
  owner_user_id  uuid not null default auth.uid() references auth.users(id) on delete cascade,
  name           text not null check (name ~ '^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$'),
  description    text not null default '' check (char_length(description) <= 500),
  sealed_value   bytea not null,
  inject_kind    text not null check (inject_kind in ('header', 'query')),
  inject_name    text not null check (inject_name ~ '^[A-Za-z0-9_.-]{1,100}$'),
  inject_format  text not null default '{secret}'
                 check (position('{secret}' in inject_format) > 0 and char_length(inject_format) <= 200),
  allowed_hosts  text[] not null check (cardinality(allowed_hosts) between 1 and 10),
  created_at     timestamptz not null default now(),
  updated_at     timestamptz not null default now(),
  last_used_at   timestamptz
);

create unique index agent_secrets_name_idx on public.agent_secrets (owner_user_id, lower(name));

alter table public.agent_secrets enable row level security;

create policy agent_secrets_owner on public.agent_secrets
  for all to authenticated
  using (owner_user_id = auth.uid())
  with check (owner_user_id = auth.uid());

grant select, insert, delete on public.agent_secrets to authenticated;
grant update (name, description, sealed_value, inject_kind, inject_name, inject_format,
              allowed_hosts, updated_at, last_used_at)
  on public.agent_secrets to authenticated;

alter table auth_admin.mcp_tokens
  add column use_secrets boolean not null default false;

comment on column auth_admin.mcp_tokens.use_secrets is
  'The agent using this token may send requests with its owner''s stored secrets (call_with_secret). Set only from a web session.';

commit;
