-- 0054_notification_email.sql — e-mail as the second notification channel.
--
-- Expand only, so the version before this migration keeps working on the migrated
-- database: the allowed channel kinds grow by one, and the log learns which channel a
-- row belongs to (rows before this are the webhook's, the default). The state of the
-- e-mail channel lives in the same table as the webhook's under keys with the prefix
-- 'email:' ('email:backup'), so the old key stays the webhook's and nothing is moved.

begin;

alter table auth_admin.notification_channel
  drop constraint notification_channel_kind_check;
alter table auth_admin.notification_channel
  add constraint notification_channel_kind_check check (kind in ('webhook', 'email'));

alter table auth_admin.notification_log
  add column channel text not null default 'webhook'
  check (channel in ('webhook', 'email'));

commit;
