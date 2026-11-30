# Operations: backups and restore

Backups, the encrypted off-site copy, restore drills and rebuilding from a backup, for a development checkout (commands via `just`). The installed package ships the same instructions without `just` as [`RESTORE.md`](../RESTORE.md).


The `backup` service backs up daily at 03:00 (the container's time zone, UTC by default). An admin sets the time in the dashboard (tile "Backups", "Change time"), or an agent via `update_settings` (`backup_at`, `backup_timezone`). The service picks up the change within a few seconds. Without a setting of its own, `KS_BACKUP_AT` and `TZ` from `.env` apply. Each backup is a folder `ks-<timestamp>` in `KS_BACKUP_DIR` (default `./backups`) containing:

| File | Contents |
|---|---|
| `globals.sql` | the server's database roles (they do not belong to a single database; without them, objects owned by other roles cannot be restored) |
| `main.dump` | main database: users, documents, access rules, audit log, file storage metadata |
| `graph.dump` | graph database (derived data, but faster to restore than to recompute) |
| `files.tar.gz` | stored original files with their extended attributes (Supabase Storage keeps the content type in `user.supabase.*`) |
| `db-config.tar.gz.enc` | keys for `pgsodium` (Supabase Vault) from the `db-config` volume, **sealed** |
| `config.env.enc` | this deployment's `.env`, **sealed** |
| `manifest.json` | file list with checksums |

A set is only published once it has been verified (checksums, readable dumps and archives). If a run fails, nothing half-finished is left behind; the reason is in `status.json` and in the dashboard ("Backups" tile). The newest set of each of the last 7 days, 4 weeks and 6 months is kept (`KS_BACKUP_KEEP_DAILY`/`_WEEKLY`/`_MONTHLY`); at most one set per day remains. If the server was off, the service catches up on an overdue backup at startup.

**Two things are up to you as the operator:**

- The backups contain the company's knowledge. The **secrets** (the `.env` and the database key archive) are in the set only in **sealed** form (AES-256-GCM), with the key `KS_BACKUP_KEY`, which is not in the set: a copied or stolen set on its own reveals neither passwords nor `JWT_SECRET` nor `KS_SECRETS_KEY` (and therefore not the credentials of the off-site target). **Keep `KS_BACKUP_KEY` outside this server** (password manager); `scripts/install.sh` generates it, otherwise put `openssl rand -base64 32` into `.env`. Without it, the `.env` cannot be recovered from a set; the `backup` service does not start without it. The company knowledge itself is not encrypted by this: `KS_BACKUP_DIR` belongs on an encrypted drive, and the folder is owned by `root` and closed to others. Sets from before sealing was introduced (`config.env`, `db-config.tar.gz`) remain readable and contain the secrets in plain text; retention replaces them over time.
- A backup on the same disk does not survive a disk failure. Set up the off-site copy in the dashboard (next section) or copy the folder to another machine yourself.

Commands: `just backup-now`, `just backup-list`, `just backup-verify [set]`. The customer package contains these instructions as `RESTORE.md`, with the commands without `just` and without a checkout, plus `restore-drill.sh`, `offsite-drill.sh` and `rotate-secrets.sh`.

## Off-site copy

In the dashboard under "Backups", an admin chooses a target for the copy: **S3-compatible storage** (Garage, MinIO, Backblaze B2, Hetzner, AWS …) or **SFTP**. From then on the `backup` service copies every finished backup there, encrypted **before it leaves the server** (`rclone crypt`: contents and file names; the key is a passphrase the admin sets during setup). The target only ever sees unreadable data. Google Drive and other OAuth services are deliberately not supported; if you want them, use a target that forwards there (for example an S3 store whose contents a second job copies to Drive).

- **Credentials** (keys, passwords) are stored encrypted in the database (AES-256-GCM, key `KS_SECRETS_KEY` from `.env`; `scripts/install.sh` generates it, otherwise `openssl rand -base64 32`). They are never shown again; leaving a field empty when editing keeps the stored value.
- **The passphrase must be kept outside this server** (password manager). It is shown in plain text only during setup, can neither be displayed nor changed later (copies already made would otherwise become unreadable), and is also part of the backup itself: if the server fails, you cannot get at the off-site backup without your own copy of the passphrase.
- **Schedule:** after every daily backup, immediately after the settings are saved, and on demand ("Copy now"). A set only counts as complete at the target once its `manifest.json` is there (it is uploaded last), and it is checked against the sizes after copying. An error shows up in the tile; the service retries every 15 minutes.
- **Retention at the target** is the same as locally (`KS_BACKUP_KEEP_*`). The target is never mirrored: an empty local folder deletes nothing there; sets are only added and removed according to the rule. Other folders in the bucket are left untouched.
- **Target keys:** issue them for this bucket only (read and write only, no bucket creation); the bucket must exist beforehand.
- **Private certificate:** if the S3 store sits behind your own CA, enter the CA certificate (PEM) in the form. The container must be able to resolve the host name (if needed, `extra_hosts` in a `docker-compose.override.yml`).

**The way back.** All you need is the target (address and keys) and the passphrase; the server's database and the local backup folder may be lost. `ks-backup` fetches a set from the target, decrypts it, checks it with `verify` and only then stores it as a set in `KS_BACKUP_DIR` (until then the folder is called `….partial` and does not count). An existing local set is never overwritten; the target is only read.

The target is given in `KS_PULL_*` variables (so credentials and passphrase never appear on the command line):

| Variable | Meaning |
|---|---|
| `KS_PULL_KIND` | `s3` or `sftp`; without it, the target stored in the dashboard applies |
| `KS_PULL_PASSPHRASE` or `KS_PULL_PASSPHRASE_FILE` | the passphrase (the file e.g. `/dev/stdin`, so it does not sit in the environment) |
| S3: `KS_PULL_ENDPOINT`, `_REGION`, `_BUCKET`, `_PATH`, `_ACCESS_KEY`, `_SECRET_KEY`, `_CA_CERT_FILE` | as in the dashboard form; `_PATH` and `_REGION` are optional |
| SFTP: `KS_PULL_HOST`, `_PORT`, `_USER`, `_HOST_KEY`, `_PATH`, `_PASSWORD` or `_PRIVATE_KEY_FILE` | as in the dashboard form; `_HOST_KEY` is a `known_hosts` line |

Keys and passwords each have a `_FILE` form (`KS_PULL_SECRET_KEY_FILE`, …); the file wins.

```bash
ks-backup check-target       # read-only: target reachable, passphrase correct, newest set decryptable
ks-backup pull --list        # which complete sets are at the target
ks-backup pull latest        # fetch the newest set (or a name: ks-20260929T030000Z)
ks-backup verify ks-20260929T030000Z
```

On a new machine: `docker compose run --rm -e KS_PULL_KIND=s3 -e … backup pull latest` (preferably with the variables from a file via `--env-file`), then continue as under "Rebuilding from a backup". `just backup-offsite-check` checks the target stored in the dashboard, `just backup-offsite` triggers a copy right away.

**Checking the passphrase.** `check-target` distinguishes three cases: the target is empty (nothing copied yet), the passphrase is correct (the newest set is read and its `manifest.json` decrypted), or the target holds copies this passphrase cannot read (message "this passphrase does not decrypt them"). Do this once after setup with the passphrase from your password manager, not with the one you just typed: only then do you know that the copy in your password manager is correct. **Without the passphrase the copies are irrecoverably lost**; there is no back door and no reset.

**End-to-end drill.** `just backup-offsite-drill /path/to/offsite.env` fetches the newest set from the target into a throwaway folder, checks it and loads it into a throwaway database (the same as `just backup-drill`, only with the target as the source). It only reads the target and touches neither the running server nor `KS_BACKUP_DIR`. The file contains the `KS_PULL_*` lines, one per line without quotes, and therefore the passphrase: keep it outside the checkout, `chmod 600`, delete it afterwards. If your own CA's certificate sits next to the file, the file says `KS_PULL_CA_CERT_FILE=/pull/ca.pem`; if only the server knows the target's host name, pass it with `DRILL_DOCKER_ARGS="--add-host s3:192.0.2.10"`. Run the drill once after setting up the target and from then on as part of the restore drill routine.

The drill has been run with the real `rclone` against an S3 store (copy, verify, fetch, wrong passphrase, restore); the test for it is `TestOffsite_RealRclone` (opt-in via `KS_TEST_S3_*`, see `backend/internal/backup/offsite_integration_test.go`).

It also works without `ks-backup`, with `rclone` alone (the passphrase and the target's credentials are enough); the result must then pass `ks-backup verify`:

```bash
export RCLONE_CONFIG_D_TYPE=s3 RCLONE_CONFIG_D_PROVIDER=Other RCLONE_CONFIG_D_ENDPOINT=https://s3.example.com \
  RCLONE_CONFIG_D_ACCESS_KEY_ID=... RCLONE_CONFIG_D_SECRET_ACCESS_KEY=... RCLONE_CONFIG_D_FORCE_PATH_STYLE=true
export RCLONE_CONFIG_C_TYPE=crypt RCLONE_CONFIG_C_REMOTE=D:bucket/folder \
  RCLONE_CONFIG_C_PASSWORD="$(rclone obscure 'YOUR PASSPHRASE')"
rclone lsf C: --dirs-only            # which sets exist
rclone copy C:ks-20260929T030000Z ./backups/ks-20260929T030000Z
ks-backup verify ks-20260929T030000Z # checksums (in the backup container)
```

## Testing restores (do it regularly)

A backup that has never been restored is only a hope. `just backup-drill [set]` (`scripts/restore-drill.sh`, weekly via `scripts/tk-drill.timer`, result in `drill-status.json` and in the dashboard) starts a throwaway database from the same image and the same init scripts, loads roles, main database, graph and files, and checks: documents, passages, users and audit log are there, every file storage row has its file, and the files' content types and the access rules are preserved. The running system is not touched.

## Rebuilding from a backup

On a fresh machine with a checkout of this repository; the backup sets are already in `KS_BACKUP_DIR`. `SET` is the folder name; `set -a; . ./.env; set +a` reads the passwords.

```bash
# The key KS_BACKUP_KEY comes from your password manager, not from the set:
export KS_BACKUP_KEY='…'
docker build -f backend/Dockerfile.backup -t ks-backup backend
docker run --rm -e KS_BACKUP_KEY -e KS_BACKUP_DIR=/backups -e KS_BACKUP_DATABASE_URL=postgres://x@y/z \
  -v "$KS_BACKUP_DIR":/backups:ro ks-backup open-config SET > .env && chmod 600 .env
set -a && . ./.env && set +a

# 1. Restore the encryption keys BEFORE the database starts for the first time
docker compose run --rm --no-deps -v knowledge-server_db-config:/restore backup restore-files SET /restore db-config

# 2. Start empty databases
docker compose up -d db graph-db

# 3. Roles ("already exists" messages are normal)
docker compose run --rm --no-deps -e PGPASSWORD="$POSTGRES_PASSWORD" --entrypoint psql backup \
  -h db -p "$POSTGRES_PORT" -U supabase_admin -d postgres -q -f /backups/SET/globals.sql

# 4. Main database
docker compose run --rm --no-deps -e PGPASSWORD="$POSTGRES_PASSWORD" --entrypoint pg_restore backup \
  -h db -p "$POSTGRES_PORT" -U supabase_admin -d postgres --clean --if-exists /backups/SET/main.dump

# 5. Graph: into a freshly created empty database (restoring over an existing one does not work)
docker compose run --rm --no-deps -e PGPASSWORD="$GRAPH_DB_PASSWORD" --entrypoint psql backup \
  -h graph-db -U "${GRAPH_DB_USER:-graph}" -d postgres -c "drop database ${GRAPH_DB_NAME:-knowledge_graph}" -c "create database ${GRAPH_DB_NAME:-knowledge_graph}"
# --no-owner --no-privileges: the dump names the role ks_graph, which does not exist yet in the fresh database; `migrate` sets it up at startup, takes over the objects and sets the privileges
docker compose run --rm --no-deps -e PGPASSWORD="$GRAPH_DB_PASSWORD" --entrypoint /usr/libexec/postgresql16/pg_restore backup \
  --no-owner --no-privileges -h graph-db -U "${GRAPH_DB_USER:-graph}" -d "${GRAPH_DB_NAME:-knowledge_graph}" /backups/SET/graph.dump
# then repair the graph (AGE identifies a graph by the oid of its schema, and the restore assigns a new one)
docker compose exec -T graph-db psql -U "${GRAPH_DB_USER:-graph}" -d "${GRAPH_DB_NAME:-knowledge_graph}" -v ON_ERROR_STOP=1 < graph-db/repair-after-restore.sql

# 6. Files
docker compose run --rm --no-deps -v ./supabase/volumes/storage:/restore backup restore-files SET /restore

# 7. Start everything
docker compose up -d
```

`scripts/restore-drill.sh` runs the commands of steps 3 to 5 and the extraction from step 6 in exactly this form on every run (against throwaway databases), plus the data checks. For step 1 (keys), the test only checks the contents of the archive; writing it back into the volume itself is not drilled.
