-- 0068_seeded_documents.sql — what the server seeded, so a newer shipped version can
-- replace it.
--
-- The Agent Guide and the welcome text ship with the server. Before, they were sown
-- once and never touched again: after an update every installation kept the old text
-- until someone replaced it by hand. Now the server records, per seeded document, the
-- SHA-256 of the shipped text it last wrote and of the stored text right after. On
-- start it compares: stored text unchanged since then and a newer version shipped —
-- it writes the new version (the old one stays in the document's history); stored text
-- edited by hand — it leaves it alone and the curator reports it (seed_outdated) until
-- someone updates the document.
--
-- Server bookkeeping on ks_app's own connection, like the curator's tables: RLS on, no
-- policy, no grant to signed-in users.

begin;

create table public.seeded_documents (
  slot           text primary key check (slot in ('agent_guide', 'user_guide')),
  document_id    uuid references public.documents(id) on delete set null,
  shipped_sha    text not null,
  stored_sha     text not null,
  state          text not null default 'current' check (state in ('current', 'diverged')),
  newer_sha      text,
  diverged_since timestamptz,
  updated_at     timestamptz not null default now()
);

alter table public.seeded_documents enable row level security;

grant select, insert, update on public.seeded_documents to ks_app;

commit;
