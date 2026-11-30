-- 0046_backup_schedule.sql — the time of the daily backup is a setting.
--
-- Until now only KS_BACKUP_AT in the .env set it. The backup container reads these two
-- values from app_settings before every wait and takes them over without a restart;
-- NULL means "what the .env says" (KS_BACKUP_AT, default 03:00; the container's time
-- zone, default UTC). The settings go through the same endpoints, the same admin-only
-- policy and the same audit event as every other setting.
--
-- The time zone is a name from the IANA database; the backup container checks it when
-- it loads it and falls back to the .env value for a name it does not know, so a wrong
-- entry never stops the backups.

begin;

alter table public.app_settings
  add column backup_at text
    check (backup_at is null or backup_at ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
  add column backup_timezone text
    check (backup_timezone is null or length(backup_timezone) between 1 and 64);

commit;
