-- 0072_curator_run_checks.sql — persist which curator groups ran successfully.
begin;
alter table curator.run add column if not exists checks jsonb not null default '{}'::jsonb;
commit;
