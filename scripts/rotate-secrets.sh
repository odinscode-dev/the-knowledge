#!/usr/bin/env bash
# rotate-secrets.sh — replace secrets of a RUNNING installation that still use the
# public Supabase demo values of .env.example.
#
# generate-secrets.sh does this for a fresh install and must never run against a
# .env in use. This script is for an installation that is already running: it
# changes the secrets in the stack AND in the databases, in stages, with a check
# after each, and keeps the old .env so a stage can be undone.
#
# Usage (from the deployment directory, e.g. /opt/knowledge):
#   scripts/rotate-secrets.sh check              what is still a demo value (names only)
#   scripts/rotate-secrets.sh jwt                JWT_SECRET, ANON_KEY, SERVICE_ROLE_KEY, S3 keys, dashboard password
#   scripts/rotate-secrets.sh postgres           POSTGRES_PASSWORD (all Supabase roles), pooler tenant + keys
#   scripts/rotate-secrets.sh graph              GRAPH_DB_PASSWORD
#   scripts/rotate-secrets.sh verify             health, and that the old demo secret no longer opens a session
#   scripts/rotate-secrets.sh rollback FILE      put an earlier .env back (FILE = .env.pre-rotation-…)
#
# What it does NOT do: print a secret. Values are generated into the .env and the
# databases, never to the terminal. Stage "jwt" ends every web session (people sign
# in again); personal access tokens keep working (only their hashes are stored).
#
# The run needs a short window: stages recreate containers, the database restarts
# once in "postgres".
set -euo pipefail

cmd="${1:-}"
env_file="${ENV_FILE:-.env}"
example="${ENV_EXAMPLE:-.env.example}"
DC=(docker compose)

die() { echo "Error: $*" >&2; exit 1; }
[ -f "$env_file" ] || die "$env_file not found (run this from the deployment directory)"
command -v openssl >/dev/null || die "openssl is required"

get() { grep -m1 "^$1=" "$env_file" | cut -d= -f2-; }
example_get() { grep -m1 "^$1=" "$example" 2>/dev/null | cut -d= -f2-; }

# set_var NAME VALUE — replaces or appends; the value goes through a file, not a
# command line, so it is not visible in the process list.
set_var() {
    local name="$1" value="$2" tmp
    tmp="$(mktemp "${env_file}.XXXXXX")"
    chmod 600 "$tmp"
    if grep -q "^${name}=" "$env_file"; then
        awk -v n="$name" -v v="$value" 'BEGIN{FS=OFS="="} $1==n {print n "=" v; next} {print}' "$env_file" > "$tmp"
    else
        cat "$env_file" > "$tmp"
        printf '%s=%s\n' "$name" "$value" >> "$tmp"
    fi
    mv "$tmp" "$env_file"
}

gen_hex() { openssl rand -hex "$1"; }
gen_base64() { openssl rand -base64 "$1"; }
b64url() { openssl enc -base64 -A | tr '+/' '-_' | tr -d '='; }

# HS256 token with the given role, valid five years (like upstream's generate-keys.sh).
make_token() {
    local secret="$1" role="$2" iat exp header payload signed
    iat=$(date +%s); exp=$((iat + 5 * 365 * 24 * 3600))
    header=$(printf %s '{"alg":"HS256","typ":"JWT"}' | b64url)
    payload=$(printf %s "{\"role\":\"${role}\",\"iss\":\"supabase\",\"iat\":${iat},\"exp\":${exp}}" | b64url)
    signed="${header}.${payload}"
    printf '%s.%s' "$signed" "$(printf %s "$signed" | openssl dgst -binary -sha256 -hmac "$secret" | b64url)"
}

snapshot() {
    local f
    f="${env_file}.pre-rotation-$(date +%Y%m%dT%H%M%S)"
    cp -p "$env_file" "$f"; chmod 600 "$f"
    echo "==> old $env_file kept as $f (the way back; it holds the OLD secrets, keep it private and delete it when the rotation is settled)"
}

fresh_backup() {
    if [ "${SKIP_BACKUP:-}" = 1 ]; then echo "==> SKIP_BACKUP=1: no backup taken (rehearsal only)"; return; fi
    echo "==> taking a backup before changing anything"
    "${DC[@]}" exec -T backup ks-backup once >/dev/null 2>&1 || die "the backup failed; nothing was changed"
}

wait_healthy() {
    local n
    for n in $(seq 1 40); do
        if "${DC[@]}" ps --format '{{.Service}} {{.Status}}' | grep -E '^(db|auth|storage) ' | grep -qv healthy; then sleep 3; else return 0; fi
    done
    die "services did not become healthy; see: docker compose ps"
}

# psql inside the db container, SQL on stdin (no secret on a command line).
DB_CONTAINER="${DB_CONTAINER:-supabase-db}"
GRAPH_CONTAINER="${GRAPH_CONTAINER:-knowledge-graph-db}"
dbsql() { docker exec -i "$DB_CONTAINER" psql -U supabase_admin -d postgres -v ON_ERROR_STOP=1 -q "$@"; }

# Every login role Supabase created with POSTGRES_PASSWORD at init. ks_app and the
# graph roles have their own passwords and are not touched here.
set_db_passwords() {
    local pw="$1"
    {
        printf '\\set pw %s\n' "'${pw}'"
        cat <<'SQL'
select format('alter role %I password %L', rolname, :'pw')
from pg_roles
where rolcanlogin and rolname in ('postgres','supabase_admin','authenticator','pgbouncer',
  'supabase_auth_admin','supabase_storage_admin','supabase_functions_admin','supabase_etl_admin',
  'supabase_read_only_user','supabase_replication_admin','dashboard_user')
\gexec
SQL
    } | dbsql >/dev/null
}

case "$cmd" in
check)
    echo "Values equal to the public demo values in $example (names only):"
    found=0
    for k in POSTGRES_PASSWORD JWT_SECRET ANON_KEY SERVICE_ROLE_KEY SECRET_KEY_BASE VAULT_ENC_KEY \
             DASHBOARD_PASSWORD S3_PROTOCOL_ACCESS_KEY_ID S3_PROTOCOL_ACCESS_KEY_SECRET MINIO_ROOT_PASSWORD \
             LOGFLARE_PUBLIC_ACCESS_TOKEN LOGFLARE_PRIVATE_ACCESS_TOKEN PG_META_CRYPTO_KEY REALTIME_DB_ENC_KEY POOLER_TENANT_ID; do
        v="$(get "$k")"; e="$(example_get "$k")"
        if [ -n "$e" ] && [ "$v" = "$e" ]; then echo "  $k"; found=1; fi
    done
    case "$(get GRAPH_DB_PASSWORD)" in dev-*|"") echo "  GRAPH_DB_PASSWORD (placeholder)"; found=1 ;; esac
    if [ "$found" = 0 ]; then echo "  none"; fi
    ;;

jwt)
    fresh_backup; snapshot
    jwt="$(gen_base64 30)"
    set_var JWT_SECRET "$jwt"
    set_var ANON_KEY "$(make_token "$jwt" anon)"
    set_var SERVICE_ROLE_KEY "$(make_token "$jwt" service_role)"
    set_var S3_PROTOCOL_ACCESS_KEY_ID "$(gen_hex 16)"
    set_var S3_PROTOCOL_ACCESS_KEY_SECRET "$(gen_hex 32)"
    set_var DASHBOARD_PASSWORD "$(gen_hex 16)"
    set_var MINIO_ROOT_PASSWORD "$(gen_hex 16)"
    set_var LOGFLARE_PUBLIC_ACCESS_TOKEN "$(gen_base64 24)"
    set_var LOGFLARE_PRIVATE_ACCESS_TOKEN "$(gen_base64 24)"
    echo "==> recreating the services that hold these values"
    "${DC[@]}" up -d >/dev/null
    wait_healthy
    echo "==> stage jwt done: every web session ended, tokens (PAT) keep working. Run: $0 verify"
    ;;

postgres)
    fresh_backup; snapshot
    new="$(gen_hex 16)"
    echo "==> changing the password of every Supabase login role inside the database"
    set_db_passwords "$new"
    set_var POSTGRES_PASSWORD "$new"
    # The pooler creates its tenant (with the database password stored encrypted)
    # only when it does not exist yet: a new tenant id makes it create one with the
    # new password; the old tenant is never asked for again.
    set_var POOLER_TENANT_ID "$(gen_hex 8)"
    set_var SECRET_KEY_BASE "$(gen_base64 48)"
    set_var VAULT_ENC_KEY "$(gen_hex 16)"
    set_var PG_META_CRYPTO_KEY "$(gen_base64 24)"
    set_var REALTIME_DB_ENC_KEY "$(gen_hex 8)"
    echo "==> recreating the services (the database restarts once)"
    "${DC[@]}" up -d >/dev/null
    wait_healthy
    echo "==> stage postgres done. Run: $0 verify"
    ;;

graph)
    fresh_backup; snapshot
    new="$(gen_hex 16)"
    printf 'alter role graph password %s;\n' "'${new}'" | docker exec -i "$GRAPH_CONTAINER" psql -U graph -d knowledge_graph -v ON_ERROR_STOP=1 -q >/dev/null
    set_var GRAPH_DB_PASSWORD "$new"
    "${DC[@]}" up -d >/dev/null
    echo "==> stage graph done. Run: $0 verify"
    ;;

verify)
    ok=1
    port="$(get BACKEND_PORT)"; port="${port:-8080}"
    base="http://127.0.0.1:${port}"
    if curl -sf -o /dev/null "$base/healthz"; then echo "  ok    backend answers"; else echo "  FAIL  backend does not answer"; ok=0; fi
    if "${DC[@]}" ps --format '{{.Service}} {{.Status}}' | grep -E '^(db|auth|storage) ' | grep -qv healthy; then echo "  FAIL  a Supabase service is not healthy"; ok=0; else echo "  ok    db, auth and storage are healthy"; fi
    # The public demo secret must no longer open a session.
    demo="$(example_get JWT_SECRET)"
    if [ -n "$demo" ] && [ "$demo" != "$(get JWT_SECRET)" ]; then
        header=$(printf %s '{"alg":"HS256","typ":"JWT"}' | b64url)
        exp=$(( $(date +%s) + 600 ))
        payload=$(printf %s "{\"sub\":\"00000000-0000-0000-0000-000000000001\",\"role\":\"authenticated\",\"aud\":\"authenticated\",\"exp\":${exp}}" | b64url)
        sig=$(printf %s "${header}.${payload}" | openssl dgst -binary -sha256 -hmac "$demo" | b64url)
        code=$(curl -s -o /dev/null -w '%{http_code}' -H "Cookie: ks_session=${header}.${payload}.${sig}" "$base/api/v1/me" || true)
        if [ "$code" = 401 ]; then echo "  ok    a session signed with the demo secret is refused (401)"; else echo "  FAIL  a session signed with the demo secret got HTTP $code"; ok=0; fi
    fi
    if [ -n "${KS_VERIFY_TOKEN:-}" ]; then
        code=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer ${KS_VERIFY_TOKEN}" "$base/api/v1/me" || true)
        if [ "$code" = 200 ]; then echo "  ok    a personal access token still works"; else echo "  FAIL  the access token got HTTP $code"; ok=0; fi
    fi
    [ "$ok" = 1 ] || exit 1
    ;;

rollback)
    file="${2:-}"
    [ -f "$file" ] || die "usage: $0 rollback .env.pre-rotation-…"
    # Database role passwords go back to the old value too, or the services could not connect.
    old_pg="$(grep -m1 '^POSTGRES_PASSWORD=' "$file" | cut -d= -f2-)"
    old_graph="$(grep -m1 '^GRAPH_DB_PASSWORD=' "$file" | cut -d= -f2-)"
    # Always, not only when the .env differs: a stage that stopped half way has changed
    # the database but maybe not yet the .env, and only the old value heals that.
    set_db_passwords "$old_pg"
    printf 'alter role graph password %s;\n' "'${old_graph}'" | docker exec -i "$GRAPH_CONTAINER" psql -U graph -d knowledge_graph -v ON_ERROR_STOP=1 -q >/dev/null
    cp -p "$file" "$env_file"
    "${DC[@]}" up -d >/dev/null
    wait_healthy
    echo "==> the earlier $env_file is back in use"
    ;;

*)
    sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
