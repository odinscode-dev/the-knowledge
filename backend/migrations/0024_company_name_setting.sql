-- 0024_company_name_setting.sql — lets the admin set the company name shown
-- in the app header instead of the hardcoded "knowledge".
-- Reuses the existing app_settings single-row table (0009) — same read-for-
-- everyone/update-admin-only policies already cover it, nothing new needed.

begin;

alter table public.app_settings
  add column company_name text;

commit;
