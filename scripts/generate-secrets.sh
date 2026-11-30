#!/usr/bin/env bash
# generate-secrets.sh — fill a fresh .env with real random secrets instead of
# the public Supabase demo values .env.example ships with.
#
# Merges upstream Supabase's utils/generate-keys.sh (legacy HS256 secrets:
# JWT_SECRET, ANON_KEY, SERVICE_ROLE_KEY, ...) and utils/add-new-auth-keys.sh
# (EC P-256 keypair + JWKS, opaque publishable/secret keys), plus our own
# addition (GRAPH_DB_PASSWORD, for the separate Apache AGE Postgres instance).
# Source: https://github.com/supabase/supabase/tree/master/docker/utils
# Portions derived from Inder Singh's setup.sh, Apache License 2.0:
# https://github.com/singh-inder/supabase-automated-self-host/blob/main/setup.sh
#
# Usage: scripts/generate-secrets.sh [path-to-.env]  (default: .env)
#
# Always overwrites the secret/key fields in place; leaves every other
# line (ports, feature flags, URLs, ...) untouched. Meant to run once, right
# after an install copies .env.example to .env — never against a .env that
# already has real, in-use secrets.
set -euo pipefail

env_file="${1:-.env}"
if [ ! -f "$env_file" ]; then
    echo "Error: $env_file not found." >&2
    exit 1
fi

if ! command -v openssl >/dev/null 2>&1; then
    echo "Error: openssl is required but not found." >&2
    exit 1
fi

gen_hex() { openssl rand -hex "$1"; }
gen_base64() { openssl rand -base64 "$1"; }
base64_url_encode() { openssl enc -base64 -A | tr '+/' '-_' | tr -d '='; }

jwt_secret="$(gen_base64 30)"

header='{"alg":"HS256","typ":"JWT"}'
iat=$(date +%s)
exp=$((iat + 5 * 3600 * 24 * 365)) # 5 years

gen_token() {
    payload=$1
    payload_base64=$(printf %s "$payload" | base64_url_encode)
    header_base64=$(printf %s "$header" | base64_url_encode)
    signed_content="${header_base64}.${payload_base64}"
    signature=$(printf %s "$signed_content" | openssl dgst -binary -sha256 -hmac "$jwt_secret" | base64_url_encode)
    printf '%s' "${signed_content}.${signature}"
}

anon_key=$(gen_token "{\"role\":\"anon\",\"iss\":\"supabase\",\"iat\":$iat,\"exp\":$exp}")
service_role_key=$(gen_token "{\"role\":\"service_role\",\"iss\":\"supabase\",\"iat\":$iat,\"exp\":$exp}")

secret_key_base=$(gen_base64 48)
realtime_db_enc_key=$(gen_hex 8)
vault_enc_key=$(gen_hex 16)
pg_meta_crypto_key=$(gen_base64 24)
logflare_public_access_token=$(gen_base64 24)
logflare_private_access_token=$(gen_base64 24)
s3_protocol_access_key_id=$(gen_hex 16)
s3_protocol_access_key_secret=$(gen_hex 32)
minio_root_password=$(gen_hex 16)
postgres_password=$(gen_hex 16)
dashboard_password=$(gen_hex 16)
graph_db_password=$(gen_hex 16)
app_db_password=$(gen_hex 24)
graph_app_password=$(gen_hex 24)
pooler_tenant_id=$(gen_hex 8)

echo "==> legacy symmetric secrets + passwords: generated"

sed -i.bak \
    -e "s|^JWT_SECRET=.*$|JWT_SECRET=${jwt_secret}|" \
    -e "s|^ANON_KEY=.*$|ANON_KEY=${anon_key}|" \
    -e "s|^SERVICE_ROLE_KEY=.*$|SERVICE_ROLE_KEY=${service_role_key}|" \
    -e "s|^SECRET_KEY_BASE=.*$|SECRET_KEY_BASE=${secret_key_base}|" \
    -e "s|^REALTIME_DB_ENC_KEY=.*$|REALTIME_DB_ENC_KEY=${realtime_db_enc_key}|" \
    -e "s|^VAULT_ENC_KEY=.*$|VAULT_ENC_KEY=${vault_enc_key}|" \
    -e "s|^PG_META_CRYPTO_KEY=.*$|PG_META_CRYPTO_KEY=${pg_meta_crypto_key}|" \
    -e "s|^LOGFLARE_PUBLIC_ACCESS_TOKEN=.*$|LOGFLARE_PUBLIC_ACCESS_TOKEN=${logflare_public_access_token}|" \
    -e "s|^LOGFLARE_PRIVATE_ACCESS_TOKEN=.*$|LOGFLARE_PRIVATE_ACCESS_TOKEN=${logflare_private_access_token}|" \
    -e "s|^S3_PROTOCOL_ACCESS_KEY_ID=.*$|S3_PROTOCOL_ACCESS_KEY_ID=${s3_protocol_access_key_id}|" \
    -e "s|^S3_PROTOCOL_ACCESS_KEY_SECRET=.*$|S3_PROTOCOL_ACCESS_KEY_SECRET=${s3_protocol_access_key_secret}|" \
    -e "s|^MINIO_ROOT_PASSWORD=.*$|MINIO_ROOT_PASSWORD=${minio_root_password}|" \
    -e "s|^POSTGRES_PASSWORD=.*$|POSTGRES_PASSWORD=${postgres_password}|" \
    -e "s|^DASHBOARD_PASSWORD=.*$|DASHBOARD_PASSWORD=${dashboard_password}|" \
    -e "s|^GRAPH_DB_PASSWORD=.*$|GRAPH_DB_PASSWORD=${graph_db_password}|" \
    -e "s|^KS_APP_DB_PASSWORD=.*$|KS_APP_DB_PASSWORD=${app_db_password}|" \
    -e "s|^KS_GRAPH_APP_PASSWORD=.*$|KS_GRAPH_APP_PASSWORD=${graph_app_password}|" \
    -e "s|^POOLER_TENANT_ID=.*$|POOLER_TENANT_ID=${pooler_tenant_id}|" \
    "$env_file"

# --- EC P-256 keypair + JWKS + opaque keys (needs node; not fatal without it) ---
node_ok() {
    command -v node >/dev/null 2>&1 || return 1
    major=$(node -v 2>/dev/null | sed 's/^v//' | cut -d. -f1)
    [ -n "$major" ] && [ "$major" -ge 16 ] 2>/dev/null
}

if node_ok; then
    node_runner="node"
elif command -v docker >/dev/null 2>&1 && ${DOCKER:-docker} info >/dev/null 2>&1; then
    if ! ${DOCKER:-docker} image inspect node:22-alpine >/dev/null 2>&1; then
        echo "==> pulling node:22-alpine (first run only, for JWKS generation)"
        ${DOCKER:-docker} pull node:22-alpine
    fi
    node_runner="${DOCKER:-docker} run --rm node:22-alpine node"
else
    node_runner=""
fi

if [ -z "$node_runner" ]; then
    echo "==> warning: no usable node (>=16) or docker found — leaving" \
         "SUPABASE_PUBLISHABLE_KEY/SUPABASE_SECRET_KEY/JWT_KEYS/JWT_JWKS/*_ASYMMETRIC" \
         "unset. Not currently wired into this deployment's docker-compose.yml" \
         "(commented out), so this is not fatal — run scripts/generate-secrets.sh" \
         "again later with node or docker available if you ever enable them." >&2
else
    echo "==> EC P-256 keypair + JWKS + opaque keys: generating"
    jwks_output=$($node_runner -e '
const crypto = require("crypto");
const jwtSecret = process.argv[1];

const { privateKey } = crypto.generateKeyPairSync("ec", { namedCurve: "P-256" });
const jwkPrivate = privateKey.export({ format: "jwk" });
const kid = crypto.randomUUID();

const octKey = { kty: "oct", k: Buffer.from(jwtSecret).toString("base64url"), alg: "HS256" };

const jwksKeypair = { keys: [
    { kty: "EC", kid, use: "sig", key_ops: ["sign", "verify"], alg: "ES256", ext: true,
      crv: jwkPrivate.crv, x: jwkPrivate.x, y: jwkPrivate.y, d: jwkPrivate.d },
    octKey
]};
const jwksPublic = { keys: [
    { kty: "EC", kid, use: "sig", key_ops: ["verify"], alg: "ES256", ext: true,
      crv: jwkPrivate.crv, x: jwkPrivate.x, y: jwkPrivate.y },
    octKey
]};

function signES256(payload) {
    const header = { alg: "ES256", typ: "JWT", kid };
    const b64Header = Buffer.from(JSON.stringify(header)).toString("base64url");
    const b64Payload = Buffer.from(JSON.stringify(payload)).toString("base64url");
    const data = b64Header + "." + b64Payload;
    const sig = crypto.sign("SHA256", Buffer.from(data), { key: privateKey, dsaEncoding: "ieee-p1363" }).toString("base64url");
    return data + "." + sig;
}

const iat = Math.floor(Date.now() / 1000);
const exp = iat + 5 * 365 * 24 * 3600;
const anonJwt = signES256({ role: "anon", iss: "supabase", iat, exp });
const serviceJwt = signES256({ role: "service_role", iss: "supabase", iat, exp });

const PROJECT_REF = "supabase-self-hosted";
function generateOpaqueKey(prefix) {
    const random = crypto.randomBytes(17).toString("base64url").slice(0, 22);
    const intermediate = prefix + random;
    const checksum = crypto.createHash("sha256").update(PROJECT_REF + "|" + intermediate).digest("base64url").slice(0, 8);
    return intermediate + "_" + checksum;
}

console.log("SUPABASE_PUBLISHABLE_KEY=" + generateOpaqueKey("sb_publishable_"));
console.log("SUPABASE_SECRET_KEY=" + generateOpaqueKey("sb_secret_"));
console.log("ANON_KEY_ASYMMETRIC=" + anonJwt);
console.log("SERVICE_ROLE_KEY_ASYMMETRIC=" + serviceJwt);
console.log("JWT_KEYS=" + JSON.stringify(jwksKeypair.keys));
console.log("JWT_JWKS=" + JSON.stringify(jwksPublic));
' "$jwt_secret")

    supabase_publishable_key=$(printf '%s\n' "$jwks_output" | grep '^SUPABASE_PUBLISHABLE_KEY=' | cut -d= -f2-)
    supabase_secret_key=$(printf '%s\n' "$jwks_output" | grep '^SUPABASE_SECRET_KEY=' | cut -d= -f2-)
    anon_key_asymmetric=$(printf '%s\n' "$jwks_output" | grep '^ANON_KEY_ASYMMETRIC=' | cut -d= -f2-)
    service_role_key_asymmetric=$(printf '%s\n' "$jwks_output" | grep '^SERVICE_ROLE_KEY_ASYMMETRIC=' | cut -d= -f2-)
    jwt_keys=$(printf '%s\n' "$jwks_output" | grep '^JWT_KEYS=' | cut -d= -f2-)
    jwt_jwks=$(printf '%s\n' "$jwks_output" | grep '^JWT_JWKS=' | cut -d= -f2-)

    for var in SUPABASE_PUBLISHABLE_KEY SUPABASE_SECRET_KEY ANON_KEY_ASYMMETRIC SERVICE_ROLE_KEY_ASYMMETRIC JWT_KEYS JWT_JWKS; do
        eval "val=\$$(echo "$var" | tr '[:upper:]' '[:lower:]')"
        escaped=$(printf '%s' "$val" | sed 's/[&|\]/\\&/g')
        if grep -q "^${var}=" "$env_file"; then
            sed -i.bak -e "s|^${var}=.*$|${var}=${escaped}|" "$env_file"
        else
            echo "${var}=${val}" >> "$env_file"
        fi
    done
fi

rm -f "${env_file}.bak"
echo "==> $env_file updated with fresh secrets."
