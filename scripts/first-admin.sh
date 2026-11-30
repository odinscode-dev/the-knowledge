#!/usr/bin/env bash
# first-admin.sh — take over the first admin account right after scripts/install.sh:
# sign in with the initial password, replace it with a generated strong one and
# create an API token the installing agent uses to check the result.
#
# Usage: ./scripts/first-admin.sh
# Needs the initial password: "admin" unless install.sh ran with KS_INITIAL_ADMIN_PASSWORD
# (export the same value here).
#
# Prints KEY=value lines on stdout (nothing else), e.g. for `eval` or copying:
#   TK_URL, TK_ADMIN_LOGIN, TK_ADMIN_PASSWORD, TK_AGENT_TOKEN, TK_AGENT_TOKEN_ID, TK_CA_FILE
# Progress and errors go to stderr. The password and the token appear nowhere else:
# hand the password to the human once. The token is for checking the installation and is
# deleted afterwards (AGENT-INSTALL.md, step 4); the person creates their own agent token.
#
# Exit codes:
#   0   done
#   10  the initial password no longer works — the account was already taken over (by a
#       human or an earlier run). Nothing was changed. Do not guess passwords.
#   11  the instance is not reachable over HTTPS with the local CA (run install.sh / trust-ca.sh)
#   12  the password change or the token creation failed
set -euo pipefail
cd "$(dirname "$0")/.."

env_get() { { grep -E "^$1=" .env 2>/dev/null || true; } | tail -1 | cut -d= -f2-; }
host=$(env_get KS_HOSTNAMES); host=${host:-localhost}; host=${host%%,*}; host=${host// /}
port=$(env_get KS_HTTPS_PORT); port=${port:-443}
url="https://${host}$([ "$port" = 443 ] || echo ":${port}")"
ca=$(realpath certs/knowledge-root-ca.crt 2>/dev/null || true)
initial=${KS_INITIAL_ADMIN_PASSWORD:-admin}

if [ -z "$ca" ] || [ ! -s "$ca" ]; then
  echo "certs/knowledge-root-ca.crt is missing — run ./scripts/install.sh first" >&2
  exit 11
fi

jar=$(mktemp)
trap 'rm -f "$jar"' EXIT
# VALUE inside a JSON string: an initial password may hold a quote or a backslash.
json_escape() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'; }
api() { curl -s --cacert "$ca" --resolve "${host}:${port}:127.0.0.1" -b "$jar" -c "$jar" -H 'Content-Type: application/json' "$@"; }

if ! api -o /dev/null -f "${url}/healthz"; then
  echo "${url}/healthz is not reachable with the local CA — is the stack up? (docker compose ps)" >&2
  exit 11
fi

answer=$(api -w '\n%{http_code}' -X POST "${url}/api/auth/login" \
  -d "{\"username\":\"admin\",\"password\":\"$(json_escape "$initial")\"}")
if [ "$(tail -n1 <<<"$answer")" != 200 ] || ! grep -q '"must_change_password":true' <<<"$answer"; then
  echo "the initial password does not work (or the account is already in use): $(head -n1 <<<"$answer")" >&2
  exit 10
fi

new_password=$(openssl rand -base64 24 | tr -d '=+/' | cut -c1-24)
code=$(api -o /dev/null -w '%{http_code}' -X POST "${url}/api/auth/change-password" \
  -d "{\"current_password\":\"$(json_escape "$initial")\",\"new_password\":\"${new_password}\"}")
if [ "$code" != 204 ]; then
  echo "changing the password failed (HTTP ${code})" >&2
  exit 12
fi

# The password change rotates the session; sign in again with the new password.
code=$(api -o /dev/null -w '%{http_code}' -X POST "${url}/api/auth/login" \
  -d "{\"username\":\"admin\",\"password\":\"${new_password}\"}")
if [ "$code" != 200 ]; then
  echo "signing in with the new password failed (HTTP ${code}) — the new password is: ${new_password}" >&2
  exit 12
fi

token_answer=$(api -w '\n%{http_code}' -X POST "${url}/api/v1/tokens" -d '{"label":"installing agent"}')
if [ "$(tail -n1 <<<"$token_answer")" != 201 ] && [ "$(tail -n1 <<<"$token_answer")" != 200 ]; then
  echo "creating the token failed: $(head -n1 <<<"$token_answer") — the new admin password is: ${new_password}" >&2
  exit 12
fi
token=$(head -n1 <<<"$token_answer" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
token_id=$(head -n1 <<<"$token_answer" | sed -n 's/.*[{,]"id":"\([^"]*\)".*/\1/p')
if [ -z "$token" ] || [ -z "$token_id" ]; then
  echo "the token answer had no token — the new admin password is: ${new_password}" >&2
  exit 12
fi

echo "==> admin password replaced, agent token created" >&2
printf 'TK_URL=%s\nTK_ADMIN_LOGIN=admin\nTK_ADMIN_PASSWORD=%s\nTK_AGENT_TOKEN=%s\nTK_AGENT_TOKEN_ID=%s\nTK_CA_FILE=%s\n' \
  "$url" "$new_password" "$token" "$token_id" "$ca"
