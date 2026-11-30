-- 0029_backup_target.sql — where the backup container copies finished backups
-- to, off this server.
--
-- One row at most (the primary key can only be true). The connection settings
-- are not secret; everything that is (access keys, passwords, the passphrase
-- the copies are encrypted with) is one AES-GCM sealed blob, opened only with
-- KS_SECRETS_KEY from the deployment's .env (internal/backup/secretbox.go).
--
-- Same shape as the other infra tables in auth_admin: no RLS policy at all
-- (deny-all to `authenticated`). The backend reads and writes it on the
-- privileged pool behind an admin check; the backup container reads it.

begin;

create table auth_admin.backup_target (
  id             boolean primary key default true check (id),
  kind           text not null check (kind in ('s3', 'sftp')),
  settings       jsonb not null,
  secrets        bytea not null,
  enabled        boolean not null default true,
  -- "Copy now" from the dashboard: the backup container clears it once it
  -- has tried.
  sync_requested boolean not null default false,
  updated_at     timestamptz not null default now()
);
alter table auth_admin.backup_target enable row level security;  -- no policy = deny all

commit;
