#!/usr/bin/env bash
# restore-drill.sh — proves that a backup can actually be restored.
# A backup nobody has restored is a hope, not a
# backup, so this does the whole thing on a throwaway database and checks the
# result; it never touches the running stack.
#
#   scripts/restore-drill.sh [SET]        SET is a backup name, default: the newest
#
# What it does:
#   1. verifies the set (checksums, readable dumps, readable archives)
#   2. starts a scratch database from the SAME image and init scripts as the real
#      one (roles, extensions, settings)
#   3. restores the database roles, then the main database dump, into it
#   4. restores the graph database into a second scratch database
#   5. unpacks the stored files, with their extended attributes
#   6. checks that the data is there and consistent: documents, chunks, users and
#      the audit trail exist; every stored-object row has its file; the content
#      type attribute survived
#
# Needs docker and the `backup` image (docker compose build backup). Run it from
# anywhere in the checkout; it reads KS_BACKUP_DIR from the environment or .env.
set -euo pipefail
cd "$(dirname "$0")/.."

# The result goes to drill-status.json next to the backup sets, so the
# dashboard and the status endpoint can say when a restore was last proven. It
# is written by the backup image, as root, like status.json, and replaced
# atomically; this runs on every way out of the script once the backup
# directory is known.
started="$(date +%s)"
checks_json=""
reason=""
status_dir=""
# A JSON string body: control characters dropped, backslash and quote escaped,
# at most 400 bytes.
json_str() { printf '%s' "$1" | LC_ALL=C tr -d '\000-\037' | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' | head -c 400; }
record() { checks_json="${checks_json}${checks_json:+,}{\"status\":\"$1\",\"text\":\"$(json_str "$2")\"}"; }
write_status() {
  [ -n "$status_dir" ] || return 0
  local rc="$1" passed=false
  [ "$rc" -eq 0 ] && [ "$fail" -eq 0 ] && passed=true
  [ "$passed" = true ] || [ -n "$reason" ] || [ "$fail" -ne 0 ] || reason="the drill stopped before it finished (exit code $rc)"
  printf '{"at":"%s","set":"%s","passed":%s,"duration_ms":%s,"reason":"%s","checks":[%s]}\n' \
      "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$(json_str "${set_name:-}")" "$passed" \
      "$(( ($(date +%s) - started) * 1000 ))" "$(json_str "$reason")" "$checks_json" |
    docker run --rm -i -v "$status_dir":/backups --entrypoint sh "${backup_image:-}" -c \
      'cat > /backups/drill-status.json.tmp && chmod 644 /backups/drill-status.json.tmp && mv -f /backups/drill-status.json.tmp /backups/drill-status.json' \
    || printf 'could not write drill-status.json\n' >&2
}
finish() {
  local rc=$?
  trap - EXIT
  if declare -F cleanup >/dev/null; then cleanup; fi
  write_status "$rc"
  exit "$rc"
}

fail=0
ok()   { printf '  ok    %s\n' "$*"; record ok "$*"; }
bad()  { printf '  FAIL  %s\n' "$*"; fail=1; record FAIL "$*"; }
note() { local m; m="$(printf "$@")"; printf '  note  %s\n' "$m"; record note "$m"; }
step() { printf '\n==> %s\n' "$*"; }

env_value() { grep -E "^$1=" .env 2>/dev/null | head -1 | cut -d= -f2- || true; }

bk="${KS_BACKUP_DIR:-$(env_value KS_BACKUP_DIR)}"
bk="${bk:-./backups}"
[ -d "$bk" ] || { echo "backup directory $bk does not exist" >&2; exit 1; }
bk="$(cd "$bk" && pwd)"
# The off-site drill runs this script against a pulled copy and must not stand in for
# the local drill (KS_DRILL_STATUS=0).
[ "${KS_DRILL_STATUS:-1}" = 0 ] || status_dir="$bk"
# A sealed set needs the key; take it from .env like KS_BACKUP_DIR, so a timer needs no environment.
KS_BACKUP_KEY="${KS_BACKUP_KEY:-$(env_value KS_BACKUP_KEY)}"
export KS_BACKUP_KEY
trap finish EXIT

backup_image="$(docker compose config --images | grep -E 'backup(:|$)' | head -1)"
pg_image="$(docker compose config --images | grep -E '^knowledge-server-db' | head -1)"
[ -n "$backup_image" ] && [ -n "$pg_image" ] || { echo "could not determine the images from docker-compose.yml" >&2; reason="could not determine the images from docker-compose.yml"; exit 1; }

# Runs ks-backup / pg_restore from the backup image with the backup directory
# mounted read-only.
# KS_BACKUP_KEY goes along so verify also opens the sealed archives (db-config,
# .env) instead of skipping them; without the key it checks only what is not sealed.
in_backup_image() {
  docker run --rm -v "$bk":/backups:ro \
    -e KS_BACKUP_DIR=/backups -e KS_BACKUP_DATABASE_URL=postgres://x@y/z -e KS_BACKUP_KEY "$@"
}

# Whether the set contains a file. The set directory is owned by root and closed
# to other users, so this asks from inside a container instead of testing here.
set_has() {
  docker run --rm -v "$bk":/backups:ro --entrypoint test "$backup_image" -f "/backups/$set_name/$1"
}

set_name="${1:-latest}"
if [ "$set_name" = latest ]; then
  set_name="$(in_backup_image "$backup_image" list | head -1 | awk '{print $1}')"
  case "$set_name" in ks-*) ;; *) echo "there is no backup set to restore" >&2; reason="there is no backup set to restore"; set_name=""; exit 1 ;; esac
fi

work="$(mktemp -d)"
scratch=ks-restore-drill-db
scratch_graph=ks-restore-drill-graph
cleanup() {
  docker rm -f "$scratch" "$scratch_graph" >/dev/null 2>&1 || true
  # The unpacked files belong to root; remove them the same way they were made.
  docker run --rm -v "$work":/w --entrypoint sh "$backup_image" -c 'rm -rf /w/* /w/.[!.]*' >/dev/null 2>&1 || true
  rmdir "$work" 2>/dev/null || true
}

step "verifying $set_name"
if in_backup_image "$backup_image" verify "$set_name"; then ok "checksums, dumps and archives are intact"; else bad "verification failed"; reason="verifying the set failed"; exit 1; fi

step "starting a scratch database from $pg_image"
pw=drill-$RANDOM$RANDOM
mounts=()
for f in realtime:migrations/99-realtime webhooks:init-scripts/98-webhooks roles:init-scripts/99-roles \
         jwt:init-scripts/99-jwt _supabase:migrations/97-_supabase pooler:migrations/99-pooler; do
  mounts+=(-v "$PWD/supabase/volumes/db/${f%%:*}.sql:/docker-entrypoint-initdb.d/${f#*:}.sql:ro")
done
docker run -d --name "$scratch" \
  -e POSTGRES_PASSWORD="$pw" -e POSTGRES_DB=postgres -e PGPASSWORD="$pw" \
  -e POSTGRES_HOST=/var/run/postgresql -e JWT_EXP=3600 \
  "${mounts[@]}" "$pg_image" \
  postgres -c config_file=/etc/postgresql/postgresql.conf -c log_min_messages=fatal >/dev/null

psql_scratch() { docker exec -e PGPASSWORD="$pw" "$scratch" psql -h localhost -U supabase_admin -d postgres -Atq "$@"; }

ready=false
for _ in $(seq 1 90); do
  if [ "$(psql_scratch -c "select count(*) from pg_roles where rolname = 'authenticated'" 2>/dev/null || true)" = 1 ]; then
    sleep 3 # the image restarts postgres once its init scripts are done
    if psql_scratch -c 'select 1' >/dev/null 2>&1; then ready=true; break; fi
  fi
  sleep 2
done
$ready && ok "scratch database is up" || { bad "scratch database did not come up"; reason="the scratch database did not come up"; docker logs "$scratch" 2>&1 | tail -20; exit 1; }

step "restoring the database roles"
# Roles belong to the whole database server, not to one database; a dump of the
# database alone does not carry them, and objects owned by roles that do not
# exist cannot be restored. Roles the image already created report "already
# exists" — expected and harmless, the ALTER ROLE lines after them still apply.
if docker run --rm --network "container:$scratch" -v "$bk":/backups:ro -e PGPASSWORD="$pw" \
     --entrypoint psql "$backup_image" -h localhost -U supabase_admin -d postgres -q \
     -f "/backups/$set_name/globals.sql" >"$work/globals.log" 2>&1; then
  ok "roles restored ($(grep -c 'already exists' "$work/globals.log" || true) already existed)"
else
  bad "restoring the roles failed"; sed 's/^/        /' "$work/globals.log" | head -20
fi

step "restoring the main database dump"
restore_log="$work/pg_restore.log"
if docker run --rm --network "container:$scratch" -v "$bk":/backups:ro -e PGPASSWORD="$pw" \
     --entrypoint pg_restore "$backup_image" \
     --host localhost --username supabase_admin --dbname postgres \
     --clean --if-exists "/backups/$set_name/main.dump" >"$restore_log" 2>&1; then
  ok "pg_restore finished without errors"
else
  # pg_restore exits non-zero on ANY error, including harmless ones from objects
  # the image pre-creates. Show them so a real problem cannot hide.
  bad "pg_restore reported errors:"
  sed 's/^/        /' "$restore_log" | head -30
fi

step "restoring the graph database"
# A second scratch database, from the same image and init script as the real
# graph store (mounted as 99-init.sql so it runs AFTER the image's own extension
# script — under its real name 001-init.sql it runs first and the image's script
# then aborts). The graph is derived data, but restoring it beats
# re-deriving it.
age_image="$(docker compose config --images | grep -E '^apache/age' | head -1)"
graph_user="$(env_value GRAPH_DB_USER)"; graph_user="${graph_user:-graph}"
graph_db="$(env_value GRAPH_DB_NAME)"; graph_db="${graph_db:-knowledge_graph}"
docker run -d --name "$scratch_graph" \
  -e POSTGRES_USER="$graph_user" -e POSTGRES_PASSWORD="$pw" -e POSTGRES_DB="$graph_db" \
  -v "$PWD/graph-db/init.sql:/docker-entrypoint-initdb.d/99-init.sql:ro" "$age_image" >/dev/null
gready=false
for _ in $(seq 1 60); do
  if docker exec -e PGPASSWORD="$pw" "$scratch_graph" psql -h localhost -U "$graph_user" -d "$graph_db" -Atq \
       -c "select count(*) from ag_catalog.ag_graph" >/dev/null 2>&1; then gready=true; break; fi
  sleep 2
done
if ! $gready; then
  bad "scratch graph database did not come up"
elif ! set_has graph.dump; then
  note 'this set has no graph dump'
else
  # The real recovery does the same: the fresh graph server has already made an
  # (empty) graph database with the extension, and an archive cannot be restored
  # over that, so the database is dropped and created empty first. The archive is
  # read with the PostgreSQL 16 client, matching the server it came from.
  gsql() { docker exec -e PGPASSWORD="$pw" "$scratch_graph" psql -h localhost -U "$graph_user" -Atq "$@"; }
  gsql -d postgres -c "drop database $graph_db" -c "create database $graph_db" >/dev/null
  if docker run --rm --network "container:$scratch_graph" -v "$bk":/backups:ro -e PGPASSWORD="$pw" \
       --entrypoint /usr/libexec/postgresql16/pg_restore "$backup_image" \
       --no-owner --no-privileges --host localhost --username "$graph_user" --dbname "$graph_db" \
       "/backups/$set_name/graph.dump" >"$work/graph_restore.log" 2>&1; then
    ok "graph dump restored without errors"
    # A restored AGE graph points at the old schema oid until repaired: apply the
    # repair and prove the graph answers a real cypher() query, not just that it exists.
    if docker exec -i -e PGPASSWORD="$pw" "$scratch_graph" psql -h localhost -U "$graph_user" -d "$graph_db" -q -v ON_ERROR_STOP=1 < graph-db/repair-after-restore.sql >/dev/null 2>&1; then
      n="$(gsql -d "$graph_db" -c "LOAD 'age'; SET search_path = ag_catalog, \"\$user\", public; SELECT count(*) FROM cypher('knowledge', \$\$ MATCH (n) RETURN n \$\$) AS (n agtype)" 2>/dev/null | tail -1)"
      if [ -n "$n" ] && [ "$n" -ge 0 ] 2>/dev/null; then ok "the restored graph answers cypher() queries ($n nodes)"; else bad "the restored graph does not answer cypher() queries"; fi
    else
      bad "repairing the restored graph's catalog failed"
    fi
  else
    bad "graph restore reported errors:"; sed 's/^/        /' "$work/graph_restore.log" | head -15
  fi
  g="$(gsql -d "$graph_db" -c "select count(*) from ag_catalog.ag_graph where name = 'knowledge'" 2>/dev/null || echo 0)"
  l="$(gsql -d "$graph_db" -c "select count(*) from ag_catalog.ag_label" 2>/dev/null || echo 0)"
  [ "$g" = 1 ] && ok "the 'knowledge' graph exists" || bad "the 'knowledge' graph is missing after the restore"
  [ "$l" -gt 0 ] && ok "the graph has its label tables ($l)" || bad "the graph's label tables are missing"
fi

step "unpacking the stored files"
mkdir -p "$work/files"
if docker run --rm -v "$bk":/backups:ro -v "$work/files":/out \
     -e KS_BACKUP_DIR=/backups -e KS_BACKUP_DATABASE_URL=postgres://x@y/z \
     "$backup_image" restore-files "$set_name" /out; then ok "files unpacked"; else bad "unpacking the files failed"; fi

step "checking the restored data"
count() { psql_scratch -c "select count(*) from $1" 2>/dev/null || echo ERR; }
for t in public.documents public.document_chunks auth.users audit.event storage.objects; do
  n="$(count "$t")"
  if [ "$n" = ERR ]; then bad "$t cannot be read"
  elif [ "$n" -gt 0 ]; then ok "$t has $n rows"
  else note '%s is empty' "$t"; fi
done
p="$(psql_scratch -c "select count(*) from pg_policies where schemaname = 'public'" 2>/dev/null || echo 0)"
[ "$p" -gt 0 ] && ok "row-level security policies are back ($p in public)" || bad "no row-level security policies restored"

# The backend's login role (migration 0034). Roles come back from globals.sql and
# the grants with the dump; a set older than 0034 has neither, and `migrate`
# creates them on the next start.
if [ "$(psql_scratch -c "select count(*) from public.schema_migrations where version = '0034_app_role.sql'" 2>/dev/null || echo 0)" -gt 0 ]; then
  if [ "$(psql_scratch -c "select has_table_privilege('ks_app', 'auth_admin.mcp_tokens', 'select') and pg_has_role('ks_app', 'authenticated', 'set')" 2>/dev/null || echo f)" = t ]; then
    ok "the ks_app role and its grants are back"
  else
    bad "the ks_app role or its grants are missing after the restore"
  fi
else
  note 'this set predates the ks_app role (migration 0034)'
fi

missing=0
checked=0
while IFS='|' read -r bucket name version; do
  [ -n "$bucket" ] || continue
  checked=$((checked + 1))
  if ! find "$work/files" -path "*/$bucket/$name/$version" -type f 2>/dev/null | grep -q .; then
    missing=$((missing + 1))
    printf '        missing file for %s/%s (version %s)\n' "$bucket" "$name" "$version"
  fi
done < <(psql_scratch -c "select bucket_id, name, version from storage.objects" 2>/dev/null || true)
if [ "$missing" -eq 0 ]; then ok "every stored-object row ($checked) has its file"; else bad "$missing of $checked stored objects have no file"; fi

sample="$(find "$work/files" -type f | head -1 || true)"
if [ -z "$sample" ]; then
  note 'no stored files in this set'
elif command -v getfattr >/dev/null 2>&1; then
  if getfattr -n user.supabase.content-type "$sample" >/dev/null 2>&1; then ok "the content-type attribute survived"; else bad "the content-type attribute is missing on $sample"; fi
else
  note 'getfattr is not installed; skipped the attribute check'
fi

mkdir -p "$work/dbconfig"
if set_has db-config.tar.gz.enc || set_has db-config.tar.gz; then
  # A sealed archive needs KS_BACKUP_KEY (export it before running the drill).
  if docker run --rm -v "$bk":/backups:ro -v "$work/dbconfig":/out \
       -e KS_BACKUP_DIR=/backups -e KS_BACKUP_DATABASE_URL=postgres://x@y/z -e KS_BACKUP_KEY \
       "$backup_image" restore-files "$set_name" /out db-config >/dev/null \
     && [ -s "$work/dbconfig/pgsodium_root.key" ]; then
    ok "the database's pgsodium key is in the backup"
  else
    bad "the pgsodium key could not be unpacked from the database config archive (sealed sets need KS_BACKUP_KEY exported)"
  fi
else
  note 'this set has no database config archive'
fi

step "result"
if [ "$fail" -eq 0 ]; then echo "restore drill PASSED for $set_name"; else echo "restore drill FAILED for $set_name"; fi
exit "$fail"
