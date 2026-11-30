# The Knowledge — Backup and restore

These instructions are part of the package and need neither `just` nor a Git checkout. All commands run in the package folder (where `docker-compose.yml` and `.env` are).

## What is backed up

The `backup` service backs up daily at 03:00 (the container's time zone, UTC by default). An admin sets the time in the dashboard (tile "Backups", "Change time"), or an agent via `update_settings` (`backup_at`, `backup_timezone`). The service picks up the change within a few seconds. Without a setting of its own, `KS_BACKUP_AT` and `TZ` from `.env` apply. Each backup is a folder `ks-<timestamp>` in `KS_BACKUP_DIR` (default `./backups`):

| File | Contents |
|---|---|
| `globals.sql` | the server's database roles |
| `main.dump` | main database: users, documents, access rules, audit log, file storage metadata |
| `graph.dump` | graph database (derived data, faster to restore than to recompute) |
| `files.tar.gz` | stored original files with their extended attributes |
| `db-config.tar.gz.enc` | keys for `pgsodium` (Supabase Vault), **sealed** |
| `config.env.enc` | this deployment's `.env`, **sealed** |
| `manifest.json` | file list with checksums |

A set is only published once it has been verified (checksums, readable dumps and archives). If a run fails, nothing half-finished is left behind; the reason is shown in the dashboard ("Backups" tile). The newest set of each of the last 7 days, 4 weeks and 6 months is kept (`KS_BACKUP_KEEP_DAILY`, `_WEEKLY`, `_MONTHLY`). If the server was off, the service catches up on an overdue backup at startup.

## Two things are up to you

1. **Keep `KS_BACKUP_KEY` outside the server** (password manager). `scripts/install.sh` printed it at the end of the installation. It seals the `.env` and the key archive in every set (AES-256-GCM). Without it, the `.env` cannot be recovered from a set.
2. **A backup on the same disk does not survive a disk failure.** Set up the off-site copy in the dashboard under "Backups" (section below) or copy `KS_BACKUP_DIR` to another machine yourself. The directory belongs on an encrypted drive: the sets contain the company knowledge in plain text.

## Everyday use

```bash
docker compose exec backup ks-backup once            # back up now
docker compose exec backup ks-backup list            # which sets exist
docker compose exec backup ks-backup verify SET      # checksums, readable dumps and archives (SET = ks-… or latest)
```

## Testing restores (regularly)

A backup that has never been restored is only a hope. The drill starts a throwaway database from the same image, loads roles, main database, graph and files, and checks: documents, passages, users and audit log are there, every file storage row has its file, and the files' content types and the access rules are preserved. The running server is not touched.

```bash
export KS_BACKUP_KEY='…'             # from the password manager; the drill also opens the sealed key archive
./scripts/restore-drill.sh           # the newest set; or: ./scripts/restore-drill.sh ks-20260929T030000Z
```

The result is `restore drill PASSED for …` and exit code 0. Every `FAIL` line is a real finding. The drill runs with Docker and the bundled images, without internet access.

**Regular and visible:** the result of every drill is written to `drill-status.json` next to the backup sets. The dashboard ("Backups" tile, "Restore drill" row) and `GET /api/v1/status` (check `restore_drill`) show it: yellow if the last drill is older than 35 days or never ran, red if it failed (with the `FAIL` lines); the notification event "Restore drill" reports both. The weekly run comes from `scripts/tk-drill.timer` and `scripts/tk-drill.service` (Sunday night, lowest priority): copy both files to `/etc/systemd/system/`, set the user in `tk-drill.service` as in `tk.service`, then `sudo systemctl daemon-reload && sudo systemctl enable --now tk-drill.timer`. The off-site copy drill (`offsite-drill.sh`) does not replace it and writes nothing to `drill-status.json`.

## Off-site copy

In the dashboard under "Backups", an admin chooses the target: S3-compatible storage (Garage, MinIO, Backblaze B2, Hetzner, AWS …) or SFTP. The service copies every finished backup there, encrypted before it leaves the server (`rclone crypt`, contents and file names). The target only ever sees unreadable data.

- You set the **passphrase** during setup. **Keep it outside the server.** It can neither be displayed nor changed later, and without it the copies are irrecoverably lost. If the server fails, the passphrase in your password manager is the only way to get at the copy.
- Issue the target's keys for this bucket only (read and write, no bucket creation). The bucket must exist beforehand.
- Behind your own CA: enter the CA certificate (PEM) in the form. If only the server knows the target's host name, the container needs `extra_hosts` in a `docker-compose.override.yml`.
- Retention at the target matches the local one. The target is never mirrored: an empty local folder deletes nothing there.

```bash
docker compose exec backup ks-backup check-target    # read-only: target reachable, passphrase correct
docker compose exec backup ks-backup offsite         # copy now
```

**Checking the passphrase:** run `check-target` once after setup with the passphrase from your password manager. Only then do you know that the copy there is correct.

### Testing the off-site copy

The drill fetches the newest set from the target into a throwaway folder, checks it and loads it into a throwaway database. It only reads the target.

```bash
./scripts/offsite-drill.sh /path/to/offsite.env      # or with a set name as the second argument
```

`offsite.env` contains the target as `KS_PULL_*`, one line per variable, without quotes:

```
KS_PULL_KIND=s3
KS_PULL_ENDPOINT=https://s3.example.com
KS_PULL_REGION=garage
KS_PULL_BUCKET=tk-backups
KS_PULL_PATH=knowledge
KS_PULL_ACCESS_KEY=…
KS_PULL_SECRET_KEY=…
KS_PULL_PASSPHRASE=…
KS_PULL_CA_CERT_FILE=/pull/ca.pem
```

`KS_PULL_CA_CERT_FILE` is optional; the certificate file sits next to `offsite.env`. For SFTP, use `KS_PULL_HOST`, `_PORT`, `_USER`, `_HOST_KEY` (a `known_hosts` line), `_PATH` and `_PASSWORD` or `_PRIVATE_KEY_FILE`. The file contains the passphrase: keep it outside the package folder, `chmod 600`, delete it after the drill. If only the server knows the target's host name, pass it with `DRILL_DOCKER_ARGS="--add-host s3:192.0.2.10"`.

## Rebuilding from a backup

Starting point: a fresh machine with Docker, the unpacked package, and at least one backup set, either copied into `./backups` (or `KS_BACKUP_DIR`) or fetched from the off-site copy. `SET` stands for the folder name (`ks-20260929T030000Z`). Do **not** run `scripts/install.sh` here: it would generate new secrets that do not match the data in the set.

```bash
cd the-knowledge-*

# 0. Load the images and the embedding model; do not start the stack yet
gunzip -c dist/images.tar.gz | docker load
docker volume create --label com.docker.compose.project=knowledge-server --label com.docker.compose.volume=embeddings-data knowledge-server_embeddings-data
docker run --rm -v knowledge-server_embeddings-data:/data -v "$PWD/dist:/in" "$(cat scripts/helper-image)" \
  sh -c "tar xzf /in/embeddings-data.tar.gz -C /data"
```

If there is no set on this machine, fetch it from the off-site copy. The target is given in a file `offsite.env` as above:

```bash
mkdir -p backups
docker run --rm --env-file /path/to/offsite.env -v "$PWD/backups":/backups -v /path/to:/pull:ro \
  -e KS_BACKUP_DIR=/backups -e KS_BACKUP_DATABASE_URL=postgres://x@y/z knowledge-server-backup:latest pull latest
```

`pull` checks the set with `verify` before storing it as a set. Then:

```bash
# 1. Recover the .env from the set. The key comes from the password manager; it is not in the set.
export KS_BACKUP_KEY='…'
docker run --rm -e KS_BACKUP_KEY -e KS_BACKUP_DIR=/backups -e KS_BACKUP_DATABASE_URL=postgres://x@y/z \
  -v "$PWD/backups":/backups:ro knowledge-server-backup:latest open-config SET > .env && chmod 600 .env
set -a && . ./.env && set +a

# 2. Restore the database encryption keys BEFORE the database starts for the first time
docker compose run --rm --no-deps -v knowledge-server_db-config:/restore backup restore-files SET /restore db-config

# 3. Start empty databases
docker compose up -d db graph-db

# 4. Roles ("already exists" messages are normal)
docker compose run --rm --no-deps -e PGPASSWORD="$POSTGRES_PASSWORD" --entrypoint psql backup \
  -h db -p "$POSTGRES_PORT" -U supabase_admin -d postgres -q -f /backups/SET/globals.sql

# 5. Main database
docker compose run --rm --no-deps -e PGPASSWORD="$POSTGRES_PASSWORD" --entrypoint pg_restore backup \
  -h db -p "$POSTGRES_PORT" -U supabase_admin -d postgres --clean --if-exists /backups/SET/main.dump

# 6. Graph: into a freshly created empty database (restoring over an existing one does not work)
docker compose run --rm --no-deps -e PGPASSWORD="$GRAPH_DB_PASSWORD" --entrypoint psql backup \
  -h graph-db -U "${GRAPH_DB_USER:-graph}" -d postgres \
  -c "drop database ${GRAPH_DB_NAME:-knowledge_graph}" -c "create database ${GRAPH_DB_NAME:-knowledge_graph}"
# --no-owner --no-privileges: the dump names the role ks_graph, which does not exist yet; `migrate` sets it up at startup
docker compose run --rm --no-deps -e PGPASSWORD="$GRAPH_DB_PASSWORD" --entrypoint /usr/libexec/postgresql16/pg_restore backup \
  --no-owner --no-privileges -h graph-db -U "${GRAPH_DB_USER:-graph}" -d "${GRAPH_DB_NAME:-knowledge_graph}" /backups/SET/graph.dump
# Repair the graph: AGE identifies a graph by the oid of its schema, and the restore assigns a new one
docker compose exec -T graph-db psql -U "${GRAPH_DB_USER:-graph}" -d "${GRAPH_DB_NAME:-knowledge_graph}" \
  -v ON_ERROR_STOP=1 < graph-db/repair-after-restore.sql

# 7. Files
docker compose run --rm --no-deps -v ./supabase/volumes/storage:/restore backup restore-files SET /restore

# 8. Start everything
docker compose up -d
```

The set sits in `./backups` for this. If the recovered `.env` sets `KS_BACKUP_DIR` to a different path, put the set there before you run step 2.

Afterwards:

- The proxy creates a **new certificate authority** on the new machine (it is not part of the backup). `./scripts/install.sh` is not needed for this; get the root certificate with `docker compose cp proxy:/data/caddy/pki/authorities/local/root.crt certs/knowledge-root-ca.crt`, then run `./scripts/trust-ca.sh`. Clients that trusted the old CA must trust the new one.
- The users, their passwords and all documents are those from the set. No new admin password is created.
- Check with a sign-in and a search that the data is there.

`scripts/restore-drill.sh` runs the commands of steps 4 to 6 and the extraction from step 7 in exactly this form on every drill, against throwaway databases. For step 2 (writing the keys into the volume), the drill only checks the contents of the archive; writing it back into the volume itself is not drilled.

## Renewing the secrets of a running installation

`scripts/rotate-secrets.sh` replaces the secrets of a running installation in stages, with a backup beforehand and a check after every stage. It never prints a secret to the terminal and keeps the old `.env` as `.env.pre-rotation-…`.

```bash
./scripts/rotate-secrets.sh check       # which values are still public demo values (names only)
./scripts/rotate-secrets.sh jwt         # JWT_SECRET, ANON_KEY, SERVICE_ROLE_KEY, S3 keys, dashboard password
./scripts/rotate-secrets.sh postgres    # POSTGRES_PASSWORD of all Supabase roles, pooler
./scripts/rotate-secrets.sh graph       # GRAPH_DB_PASSWORD
./scripts/rotate-secrets.sh verify      # health; the old demo value no longer opens a session
./scripts/rotate-secrets.sh rollback .env.pre-rotation-…   # restore an earlier .env
```

The `jwt` stage ends all web sessions (people sign in again); personal access tokens (PAT) remain valid. The `postgres` stage restarts the database once. A fresh installation from this package already has its own secrets; the script is for installations that still carry the demo values from `.env.example`. The old `.env.pre-rotation-…` contains the old secrets: keep it private and delete it once the renewal is complete.
