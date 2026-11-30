#!/usr/bin/env bash
# offsite-drill.sh — the way back from the off-site target, end to end.
# A copy nobody has fetched back is a hope, not a
# backup. This fetches the newest set from the target into a throwaway
# directory, verifies it, and restores it into a scratch database
# (scripts/restore-drill.sh). It only READS the target and never touches the
# running stack or the real backup directory.
#
#   scripts/offsite-drill.sh ENV_FILE [SET]     SET is a set name, default: the newest
#
# ENV_FILE holds the target the way the docs/OPERATIONS.md ("Off-site copy") lists it,
# one KEY=VALUE per line, no quotes (docker reads it as it is), for example:
#
#   KS_PULL_KIND=s3
#   KS_PULL_ENDPOINT=https://s3.example.com
#   KS_PULL_REGION=garage
#   KS_PULL_BUCKET=tk-backups
#   KS_PULL_PATH=knowledge
#   KS_PULL_ACCESS_KEY=...
#   KS_PULL_SECRET_KEY=...
#   KS_PULL_PASSPHRASE=...
#   KS_PULL_CA_CERT_FILE=/pull/ca.pem      # optional; the file sits next to ENV_FILE
#
# The file holds the passphrase: keep it outside this checkout, chmod 600, and
# delete it afterwards. Nothing secret goes on a command line.
#
# Needs docker and the `backup` image (docker compose build backup). If the
# target's host name is only known to the server (extra_hosts in an override),
# set DRILL_DOCKER_ARGS, e.g. DRILL_DOCKER_ARGS="--add-host s3:10.0.0.5".
set -euo pipefail
cd "$(dirname "$0")/.."

env_file="${1:-}"
[ -f "$env_file" ] || { echo "usage: scripts/offsite-drill.sh ENV_FILE [SET]" >&2; exit 2; }
env_file="$(cd "$(dirname "$env_file")" && pwd)/$(basename "$env_file")"
set_name="${2:-latest}"

backup_image="$(docker compose config --images | grep -E '^knowledge-server-backup' | head -1)"
[ -n "$backup_image" ] || { echo "could not determine the backup image from docker-compose.yml" >&2; exit 1; }

work="$(mktemp -d)"
cleanup() {
  # The set is owned by root inside; remove it from a container.
  docker run --rm -v "$work":/w --entrypoint sh "$backup_image" -c 'rm -rf /w/* /w/.[!.]*' >/dev/null 2>&1 || true
  rmdir "$work" 2>/dev/null || true
}
trap cleanup EXIT

# shellcheck disable=SC2086
ks_backup() {
  docker run --rm ${DRILL_DOCKER_ARGS:-} --env-file "$env_file" \
    -v "$work":/backups -v "$(dirname "$env_file")":/pull:ro \
    -e KS_BACKUP_DIR=/backups -e KS_BACKUP_DATABASE_URL=postgres://x@y/z \
    "$backup_image" "$@"
}

printf '\n==> the target answers and the passphrase decrypts\n'
ks_backup check-target

printf '\n==> fetching %s from the target\n' "$set_name"
ks_backup pull "$set_name"
if [ "$set_name" = latest ]; then
  set_name="$(ks_backup list | head -1 | awk '{print $1}')"
fi

printf '\n==> restoring %s into a scratch database\n' "$set_name"
KS_DRILL_STATUS=0 KS_BACKUP_DIR="$work" ./scripts/restore-drill.sh "$set_name"

printf '\nThe way back works: fetched from the target, decrypted, verified and restored.\n'
