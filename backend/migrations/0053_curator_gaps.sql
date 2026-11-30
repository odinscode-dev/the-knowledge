-- 0053_curator_gaps.sql — the decisions on knowledge gap candidates
-- (evaluation).
--
-- The curator groups the searches of auth_admin.search_quality (0052) by their words, in
-- any order, and lists the groups searched often with weak best hits as gap candidates.
-- The groups are computed when the list is read; only what an admin decides about one is
-- stored, here, under the group's key: the distinct words of the term, sorted bytewise
-- (collate "C", the same order Go's sort.Strings gives) and joined by single spaces.
--
-- Three outcomes:
--   gap          the knowledge is missing; reference names the ticket or TK task that
--                will write it (required)
--   findability  the document exists but is not found; it gets reworded
--   ignore       the question does not belong in TK; the group is not listed again
-- A decision holds until an admin takes it back. The terms are masked before they are
-- stored, so a key never carries a secret.
--
-- Same shape as the other curator tables: RLS on, no policy, written and read by the
-- backend on its own connection, the handlers gate who may.

begin;

create table curator.gap_decision (
  key             text primary key check (key <> '' and char_length(key) <= 120),
  outcome         text not null check (outcome in ('gap', 'findability', 'ignore')),
  reason          text not null check (length(btrim(reason)) between 1 and 500),
  reference       text check (reference is null or char_length(reference) between 1 and 300),
  decided_by      uuid references auth.users(id) on delete set null,
  decided_by_name text,
  decided_at      timestamptz not null default now(),
  check (outcome <> 'gap' or reference is not null)
);
alter table curator.gap_decision enable row level security;  -- no policy = deny all

grant select, insert, update, delete on curator.gap_decision to ks_app;

commit;
