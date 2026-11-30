#!/usr/bin/env bash
# update.sh — update a running installation from a newer package.
#
# Run it from the folder of the NEW, unpacked package. The installation to update
# is found from the running backend container, or named with --target:
#
#   ./scripts/update.sh [--target DIR] [--check] [--yes] [--skip-backup] [--restore-model]
#
#   --check          only look: preflight, plan, changed files; nothing is touched
#   --yes            no questions (needed when there is no terminal)
#   --skip-backup    no backup before the update (rehearsal on a throw-away instance only)
#   --restore-model  also restore the embedding model volume from the new package
#                    (needed only when EMBED_MODEL changed)
#
# What it does, in this order:
#   1. preflight    Docker, the installation, version, disk space, required .env values
#   2. plan         which program files change, which were edited locally
#   3. backup       a fresh backup set, verified; without a green set it stops
#   4. snapshot     the files to be replaced and the current images are kept for the way back
#   5. update       replace program files, load the images, `docker compose up -d`
#   6. checks       backend answers, migrate finished, db/auth/storage healthy, no errors in the log
#   7. on failure   no migration applied: files and images go back by themselves.
#                   A migration applied: the way back is the backup set (RESTORE.md),
#                   because migrations only run forward.
#
# Never touched: .env (only missing secrets are added), backups/, supabase/volumes/db/data,
# supabase/volumes/storage, certs/, docker-compose.override.yml and every file that is not
# part of the package.
set -euo pipefail

pkg="$(cd "$(dirname "$0")/.." && pwd)"
target=""
check_only=false
assume_yes=false
skip_backup=false
restore_model=false
while [ $# -gt 0 ]; do
  case "$1" in
    --target) target="${2:?--target needs a directory}"; shift ;;
    --check) check_only=true ;;
    --yes|-y) assume_yes=true ;;
    --skip-backup) skip_backup=true ;;
    --restore-model) restore_model=true ;;
    -h|--help) sed -n '2,29p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option: $1 (see --help)" >&2; exit 2 ;;
  esac
  shift
done

say()  { printf '\n==> %s\n' "$*"; }
note() { printf '    %s\n' "$*"; }
die()  { printf 'Error: %s\n' "$*" >&2; exit 1; }

# ---------------------------------------------------------------- preflight
say "preflight"
command -v docker >/dev/null || die "docker is not installed"
docker compose version >/dev/null 2>&1 || die "the docker compose plugin is missing"
docker info >/dev/null 2>&1 || die "cannot talk to the Docker daemon (is this user in the docker group?)"
command -v curl >/dev/null || die "curl is required"
command -v sha256sum >/dev/null || die "sha256sum is required"

[ -f "$pkg/MANIFEST.sha256" ] || die "$pkg is not a package (MANIFEST.sha256 is missing)"
[ -f "$pkg/VERSION" ] || die "$pkg is not a package (VERSION is missing)"
[ -f "$pkg/dist/images.tar.gz" ] || die "$pkg/dist/images.tar.gz is missing"

if [ -z "$target" ]; then
  target="$(docker inspect knowledge-backend --format '{{ index .Config.Labels "com.docker.compose.project.working_dir" }}' 2>/dev/null || true)"
  [ -n "$target" ] || die "no running installation found (container knowledge-backend); name the folder with --target"
fi
target="$(cd "$target" 2>/dev/null && pwd)" || die "installation folder not found"
[ "$target" != "$pkg" ] || die "run this from the NEW package folder, not from the installation itself"
[ -f "$target/docker-compose.yml" ] && [ -f "$target/.env" ] || die "$target is not an installation (docker-compose.yml or .env missing)"
note "installation: $target"
note "new package:  $pkg"

env_get() { { grep -E "^$1=" "$target/.env" 2>/dev/null || true; } | tail -1 | cut -d= -f2-; }
env_set() {
  if grep -qE "^$1=" "$target/.env"; then sed -i.bak "s|^$1=.*$|$1=$2|" "$target/.env" && rm -f "$target/.env.bak"
  else printf '%s=%s\n' "$1" "$2" >> "$target/.env"; fi
}

old_version="$(cat "$target/VERSION" 2>/dev/null || echo 'unknown (installed before VERSION existed)')"
new_version="$(cat "$pkg/VERSION")"
note "installed version: $old_version"
note "new version:       $new_version"
if [ -f "$target/VERSION" ]; then
  old_date="${old_version%% *}"; new_date="${new_version%% *}"
  if [[ "$new_date" < "$old_date" ]]; then
    die "the new package ($new_date) is older than the installation ($old_date). Migrations only run forward; going back means restoring a backup (RESTORE.md)."
  fi
  if [ "$old_version" = "$new_version" ]; then note "same version: the files and images are compared anyway"; fi
fi

# Free space: the images are loaded next to the ones in use.
need_kb=$(( $(du -k "$pkg/dist/images.tar.gz" | cut -f1) * 3 ))
root_dir="$(docker info --format '{{.DockerRootDir}}' 2>/dev/null || true)"
if [ -n "$root_dir" ] && [ -d "$root_dir" ]; then
  free_kb="$(df -Pk "$root_dir" 2>/dev/null | awk 'NR==2 {print $4}')"
  if [ -n "$free_kb" ] && [ "$free_kb" -lt "$need_kb" ]; then
    die "not enough free space in $root_dir: $((free_kb / 1024)) MB free, about $((need_kb / 1024)) MB needed"
  fi
  note "disk space ok ($root_dir)"
else
  note "disk space not checked (Docker root directory not readable)"
fi

# Required values: every ${NAME:?…} in the NEW compose files must have a value in .env.
mapfile -t required < <(cat "$pkg"/docker-compose*.yml "$pkg/supabase/docker-compose.yml" | grep -oE '\$\{[A-Z0-9_]+:\?' | tr -d '${:?' | sort -u)
missing=()
for v in "${required[@]}"; do
  if [ -z "$(env_get "$v")" ]; then missing+=("$v"); fi
done
# Secrets that earlier packages did not have are generated; nothing else is guessed.
generable=" KS_APP_DB_PASSWORD KS_GRAPH_APP_PASSWORD KS_BACKUP_KEY KS_SECRETS_KEY "
to_generate=(); unknown_missing=()
for v in "${missing[@]}"; do
  case "$generable" in *" $v "*) to_generate+=("$v") ;; *) unknown_missing+=("$v") ;; esac
done
if [ "${#unknown_missing[@]}" -gt 0 ]; then
  die "the new package needs values that .env does not have: ${unknown_missing[*]} (see .env.example in the new package)"
fi
if [ "${#to_generate[@]}" -gt 0 ]; then note "will be generated into .env: ${to_generate[*]}"; fi
# New settings of the package that .env does not know yet: they run on their default, listed so nothing
# is a surprise. Not blocking, and never written into .env here.
new_keys=()
while IFS= read -r k; do
  grep -qE "^$k=" "$target/.env" || new_keys+=("$k")
done < <(grep -oE '^[A-Z][A-Z0-9_]*=' "$pkg/.env.example" | tr -d '=')
if [ "${#new_keys[@]}" -gt 0 ]; then note "settings in the new .env.example that this .env does not have (defaults apply): ${new_keys[*]}"; fi

# ---------------------------------------------------------------- plan: program files
say "plan: program files"
sha() { sha256sum "$1" | cut -d' ' -f1; }
declare -A new_sum base_sum
while read -r s f; do new_sum["$f"]="$s"; done < <(sed -E 's/^([0-9a-f]{64})  (.*)$/\1 \2/' "$pkg/MANIFEST.sha256")
has_baseline=false
if [ -f "$target/MANIFEST.sha256" ]; then
  has_baseline=true
  while read -r s f; do base_sum["$f"]="$s"; done < <(sed -E 's/^([0-9a-f]{64})  (.*)$/\1 \2/' "$target/MANIFEST.sha256")
fi

replace=(); add=(); keep_local=(); same=0
for f in "${!new_sum[@]}"; do
  if [ ! -e "$target/$f" ]; then add+=("$f"); continue; fi
  cur="$(sha "$target/$f")"
  if [ "$cur" = "${new_sum[$f]}" ]; then same=$((same + 1)); continue; fi
  if $has_baseline && [ -n "${base_sum[$f]:-}" ]; then
    if [ "$cur" = "${base_sum[$f]}" ]; then replace+=("$f")            # untouched locally, package changed it
    elif [ "${new_sum[$f]}" = "${base_sum[$f]}" ]; then same=$((same + 1))  # edited locally, package did not change it
    else keep_local+=("$f"); fi                                          # edited locally AND changed by the package
  else
    replace+=("$f")                                                      # no baseline: differs, replaced (a copy is kept)
  fi
done
obsolete=()
if $has_baseline; then
  for f in "${!base_sum[@]}"; do [ -z "${new_sum[$f]:-}" ] && [ -e "$target/$f" ] && obsolete+=("$f"); done
fi
mapfile -t replace < <(printf '%s\n' "${replace[@]}" | sed '/^$/d' | sort)
mapfile -t add < <(printf '%s\n' "${add[@]}" | sed '/^$/d' | sort)
note "unchanged: $same file(s)"
if [ -n "${replace[*]:-}" ]; then note "replaced (${#replace[@]}):"; printf '      %s\n' "${replace[@]}"; fi
if [ -n "${add[*]:-}" ]; then note "new (${#add[@]}):"; printf '      %s\n' "${add[@]}"; fi
if [ "${#keep_local[@]}" -gt 0 ]; then
  note "edited here AND changed by the package: your version stays, the package's lands as <file>.new:"
  printf '      %s\n' "${keep_local[@]}"
fi
if [ "${#obsolete[@]}" -gt 0 ]; then note "no longer part of the package (left in place): ${obsolete[*]}"; fi
if ! $has_baseline; then note "no MANIFEST.sha256 in the installation (installed before it existed): every differing file is replaced, copies are kept."; fi

if $check_only; then
  say "check only: nothing was changed"
  exit 0
fi

# ---------------------------------------------------------------- confirm
confirm() {
  $assume_yes && return 0
  [ -t 0 ] || die "no terminal to ask on; run again with --yes"
  local a; read -r -p "$1 [y/N] " a; [[ "$a" =~ ^[Yy]$ ]]
}
confirm "Update $target from $old_version to $new_version?" || { echo "aborted, nothing changed."; exit 1; }

stamp="$(date +%Y%m%dT%H%M%S)"
keep="$target/.update-backup/$stamp"
cd "$target"

# ---------------------------------------------------------------- backup
if $skip_backup; then
  say "backup skipped (--skip-backup)"
else
  say "backup before the update"
  docker compose exec -T backup ks-backup once >/dev/null 2>&1 || die "the backup failed; nothing was changed"
  docker compose exec -T backup ks-backup verify latest >/dev/null 2>&1 || die "the new backup set does not verify; nothing was changed"
  backup_set="$(docker compose exec -T backup ks-backup list 2>/dev/null | head -1 | awk '{print $1}')"
  note "backup set: ${backup_set:-unknown}"
fi

migrations_before="$(docker compose exec -T db psql -U supabase_admin -d postgres -Atc 'select count(*) from public.schema_migrations' 2>/dev/null | tr -d '\r' || echo '?')"

# ---------------------------------------------------------------- snapshot
say "snapshot for the way back"
mkdir -p "$keep"
for f in "${replace[@]:-}"; do
  [ -n "$f" ] || continue
  mkdir -p "$keep/files/$(dirname "$f")"; cp -p "$target/$f" "$keep/files/$f"
done
[ -f "$target/MANIFEST.sha256" ] && cp -p "$target/MANIFEST.sha256" "$keep/MANIFEST.sha256"
[ -f "$target/VERSION" ] && cp -p "$target/VERSION" "$keep/VERSION"
cp -p "$target/.env" "$keep/env"; chmod 600 "$keep/env"
: > "$keep/images.txt"
while read -r img; do
  case "$img" in knowledge-server-*) ;; *) continue ;; esac
  id="$(docker image inspect "$img" --format '{{.Id}}' 2>/dev/null || true)"
  [ -n "$id" ] || continue
  echo "$img $id" >> "$keep/images.txt"
  docker tag "$id" "${img%%:*}:rollback-$stamp"
done < <(docker compose config --images 2>/dev/null | sort -u | sed '/[:@]/!s/$/:latest/')
note "kept in $keep (images tagged rollback-$stamp)"

# ---------------------------------------------------------------- rollback
rollback() {
  say "ROLLBACK: $1"
  local migrations_now
  migrations_now="$(docker compose exec -T db psql -U supabase_admin -d postgres -Atc 'select count(*) from public.schema_migrations' 2>/dev/null | tr -d '\r' || echo '?')"
  if [ "$migrations_before" != '?' ] && [ "$migrations_now" != "$migrations_before" ]; then
    echo "A database migration was already applied ($migrations_before -> $migrations_now); the old version cannot run on the migrated database." >&2
    echo "Nothing was rolled back. The way back is the backup set ${backup_set:-taken before the update}: see RESTORE.md." >&2
    echo "Files and images of the old version are kept in $keep." >&2
    exit 1
  fi
  for f in "${replace[@]:-}"; do [ -n "$f" ] && cp -p "$keep/files/$f" "$target/$f"; done
  for f in "${add[@]:-}"; do [ -n "$f" ] && rm -f "$target/$f"; done
  [ -f "$keep/MANIFEST.sha256" ] && cp -p "$keep/MANIFEST.sha256" "$target/MANIFEST.sha256"
  [ -f "$keep/VERSION" ] && cp -p "$keep/VERSION" "$target/VERSION" || rm -f "$target/VERSION"
  cp -p "$keep/env" "$target/.env"
  while read -r img id; do [ -n "$img" ] && docker tag "$id" "$img"; done < "$keep/images.txt"
  docker compose up -d >/dev/null 2>&1 || true
  echo "The earlier files and images are back; the stack was restarted with them. Check: docker compose ps" >&2
  exit 1
}

# ---------------------------------------------------------------- update
say "update"
for v in "${to_generate[@]:-}"; do
  [ -n "$v" ] || continue
  case "$v" in
    KS_APP_DB_PASSWORD|KS_GRAPH_APP_PASSWORD) env_set "$v" "$(openssl rand -hex 24)" ;;
    KS_BACKUP_KEY|KS_SECRETS_KEY) env_set "$v" "$(openssl rand -base64 32)" ;;
  esac
done
new_backup_key=false
case " ${to_generate[*]:-} " in *" KS_BACKUP_KEY "*) new_backup_key=true ;; esac

for f in "${replace[@]:-}" "${add[@]:-}"; do
  [ -n "$f" ] || continue
  mkdir -p "$target/$(dirname "$f")"; cp -p "$pkg/$f" "$target/$f"
done
for f in "${keep_local[@]:-}"; do
  [ -n "$f" ] || continue
  cp -p "$pkg/$f" "$target/$f.new"
done
cp -p "$pkg/VERSION" "$target/VERSION"
# The baseline for the next update: the package's list, minus files that stayed local edits.
cp -p "$pkg/MANIFEST.sha256" "$target/MANIFEST.sha256"
for f in "${keep_local[@]:-}"; do
  [ -n "$f" ] || continue
  # a manifest line is 64 hex characters, two spaces, then the path
  awk -v p="$f" 'substr($0, 67) != p' "$target/MANIFEST.sha256" > "$target/MANIFEST.sha256.tmp" && mv "$target/MANIFEST.sha256.tmp" "$target/MANIFEST.sha256"
  [ -n "${base_sum[$f]:-}" ] && printf '%s  %s\n' "${base_sum[$f]}" "$f" >> "$target/MANIFEST.sha256"
done
chmod +x "$target"/scripts/*.sh 2>/dev/null || true

say "loading the images"
gunzip -c "$pkg/dist/images.tar.gz" | docker load >/dev/null || rollback "docker load failed"
if $restore_model; then
  say "restoring the embedding model volume"
  helper_image="$(cat "$pkg/scripts/helper-image")"
  docker run --rm -v knowledge-server_embeddings-data:/data -v "$pkg/dist:/in" "$helper_image" \
    sh -c "tar xzf /in/embeddings-data.tar.gz -C /data" || rollback "restoring the model failed"
fi

say "what the new files change in the running stack"
docker compose --dry-run up -d 2>&1 | grep -E 'Recreate|Create|Start|Restart|Remove' | sed 's/^ */    /' || true
docker compose up -d || rollback "docker compose up failed"

# ---------------------------------------------------------------- checks
say "checks"
port="$(env_get BACKEND_PORT)"; port="${port:-8080}"
ok=false
for _ in $(seq 1 90); do
  if curl -sf "http://127.0.0.1:${port}/healthz" >/dev/null 2>&1; then ok=true; break; fi
  sleep 2
done
$ok || rollback "the backend did not answer on /healthz"
note "backend answers"

migrate_state=""
for _ in $(seq 1 30); do
  migrate_state="$(docker inspect knowledge-migrate --format '{{.State.Status}} {{.State.ExitCode}}' 2>/dev/null || true)"
  case "$migrate_state" in exited*) break ;; esac
  sleep 2
done
[ "$migrate_state" = "exited 0" ] || rollback "migrate did not finish cleanly (state: ${migrate_state:-unknown})"
note "migrate finished"

# Services recreated with a new health check (the embedding model loads for a minute or more) get time.
unhealthy=""
for _ in $(seq 1 120); do
  unhealthy="$(docker compose ps --format '{{.Service}} {{.Health}}' 2>/dev/null | awk '$2!="" && $2!="healthy" {print $1}' | tr '\n' ' ')"
  [ -z "$unhealthy" ] && break
  sleep 5
done
[ -z "$unhealthy" ] || rollback "not healthy after 10 minutes: $unhealthy"
note "all services with a health check are healthy"

errors="$(docker logs --since 2m knowledge-backend 2>&1 | grep -c '"level":"ERROR"' || true)"
if [ "${errors:-0}" -gt 0 ]; then
  docker logs --since 2m knowledge-backend 2>&1 | grep '"level":"ERROR"' | tail -5 | cut -c1-220 >&2
  rollback "$errors error line(s) in the backend log"
fi
note "no errors in the backend log"

migrations_after="$(docker compose exec -T db psql -U supabase_admin -d postgres -Atc 'select count(*) from public.schema_migrations' 2>/dev/null | tr -d '\r' || echo '?')"

# ---------------------------------------------------------------- report
say "done: $old_version -> $new_version"
note "migrations applied: $migrations_before -> $migrations_after"
note "files replaced: ${#replace[@]}, new: ${#add[@]}, kept as local edits: ${#keep_local[@]}"
note "the way back for this update: $keep (files, .env, image list; images tagged rollback-$stamp)"
if [ "${#keep_local[@]}" -gt 0 ]; then note "compare and merge the *.new files by hand: ${keep_local[*]}"; fi
if $new_backup_key; then
  echo ""
  echo "==> KEEP THIS KEY OUTSIDE THIS SERVER (password manager). It seals the secrets inside every backup;"
  echo "    without it a backup cannot be rebuilt into a .env. Earlier backups were made without it."
  echo "    KS_BACKUP_KEY=$(env_get KS_BACKUP_KEY)"
fi
