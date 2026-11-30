-- 0052_search_quality.sql — how good the best hit of every search was
-- (curator knowledge gaps).
--
-- search_term_daily (0027) counts how often a term is searched, nothing about
-- what the search found. Since the soft vector cutoff a search practically
-- always returns something, so "no result" says nothing about a gap; the
-- quality of the best hit does. This table keeps one row per ranked search:
-- the normalized term, the channel, the day, how many documents came back,
-- the closest vector distance among them, whether the full-text arm matched
-- and the best hit's document.
--
-- Anonymous like search_term_daily: no user id and no time of day, so a row
-- says what was searched and how well it was answered, never who asked. The
-- results are those the caller could see, so a gap is measured from the
-- searcher's side. top_document_id has no foreign key: the row outlives a
-- purged document, whose id then simply names nothing.
--
-- Same retention as search_term_daily (searchstats.RetentionDays). No RLS
-- policy (deny all to `authenticated`); written and read by the backend.

begin;

create table auth_admin.search_quality (
  id              bigint generated always as identity primary key,
  day             date not null,
  term            text not null check (term <> '' and char_length(term) <= 120),
  channel         text not null check (channel in ('web', 'mcp')),
  hits            integer not null check (hits >= 0),
  best_distance   double precision check (best_distance >= 0),
  full_text       boolean not null,
  top_document_id uuid
);
create index search_quality_day_idx on auth_admin.search_quality (day);
alter table auth_admin.search_quality enable row level security;  -- no policy = deny all

grant select, insert, delete on auth_admin.search_quality to ks_app;
grant usage on sequence auth_admin.search_quality_id_seq to ks_app;

commit;
