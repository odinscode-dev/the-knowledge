-- 0048_curator_settings.sql — the curator can be switched off, and how often it runs is a
-- setting.
--
-- Switched off, the curator does not run and shows nothing: no dashboard page, no findings
-- through the API or MCP. The findings already stored stay; switched on again, the next run
-- brings them up to date. The two values go through the same endpoints, the same admin-only
-- policy and the same audit event as every other setting.

begin;

alter table public.app_settings
  add column curator_enabled boolean not null default true,
  add column curator_interval_hours int not null default 24
    check (curator_interval_hours between 1 and 168);

commit;
