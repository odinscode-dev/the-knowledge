#!/usr/bin/env bash
# install.sh — bring up the stack from a bundle produced by scripts/bundle.sh,
# without needing internet access on this machine.
#
# Run from the repo root, with dist/images.tar.gz and
# dist/embeddings-data.tar.gz already copied into place (from scripts/bundle.sh
# on a machine with internet, via USB stick or an internal network — whatever
# air-gapped means for that target).
#
# Usage: ./scripts/install.sh [--online] [--hardening]
#   --online pulls the project images from GitHub Container Registry and lets
#            the embeddings service download its model on first start. Use
#            this after git clone on an internet-connected Linux x86-64 host.
#   --hardening also layers docker-compose.hardening.yml (the documented
#   "Minimum" sizing profile, ~8 GB RAM / 2-4 cores) — for hardware at or
#   below that line, not for a normal dev/server machine.
#
# The stack always includes docker-compose.proxy.yml: Caddy in front of the
# backend, with its own CA, so the instance is served over HTTPS from the first
# start. The CA's public root is exported to certs/knowledge-root-ca.crt;
# scripts/trust-ca.sh makes this machine trust it.
set -euo pipefail
cd "$(dirname "$0")/.."

compose_files=(-f docker-compose.yml -f docker-compose.proxy.yml)
compose_file_var="docker-compose.yml:docker-compose.proxy.yml"
online=false
hardening=false
for arg in "$@"; do
  case "$arg" in
    --online) online=true ;;
    --hardening) hardening=true ;;
    *) echo "usage: $0 [--online] [--hardening]" >&2; exit 2 ;;
  esac
done
if [ "$online" = true ]; then
  compose_files+=(-f docker-compose.registry.yml)
  compose_file_var="${compose_file_var}:docker-compose.registry.yml"
fi
if [ "$hardening" = true ]; then
  compose_files+=(-f docker-compose.hardening.yml)
  compose_file_var="${compose_file_var}:docker-compose.hardening.yml"
  echo "==> --hardening: capping the stack to the Minimum sizing profile (docker-compose.hardening.yml)"
fi

dist=dist
if [ "$online" != true ] && { [ ! -f "$dist/images.tar.gz" ] || [ ! -f "$dist/embeddings-data.tar.gz" ]; }; then
  echo "missing $dist/images.tar.gz and/or $dist/embeddings-data.tar.gz — copy the bundle from scripts/bundle.sh here first" >&2
  exit 1
fi

# env_get KEY — last value of KEY in .env (empty when unset or when .env does not exist yet).
env_get() { { grep -E "^$1=" .env 2>/dev/null || true; } | tail -1 | cut -d= -f2-; }

# sed_escape VALUE — VALUE as the replacement text of a sed s||| command: a password with & or | or a
# backslash must be stored as typed, not as what sed makes of it.
sed_escape() { printf '%s' "$1" | sed -e 's/[\\|&]/\\&/g'; }

# json_escape VALUE — VALUE inside a JSON string.
json_escape() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'; }

# env_set KEY VALUE — replace the KEY line in .env, or append it.
env_set() {
  if grep -qE "^$1=" .env; then
    sed -i.bak "s|^$1=.*$|$1=$(sed_escape "$2")|" .env && rm -f .env.bak
  else
    printf '%s=%s\n' "$1" "$2" >> .env
  fi
}

# A value in the environment wins over .env, so a fresh install can be pointed at free ports
# (KS_HTTPS_PORT=8443 ./scripts/install.sh) without creating .env by hand, which would skip
# the secret generation below.
https_port=${KS_HTTPS_PORT:-$(env_get KS_HTTPS_PORT)}; https_port=${https_port:-443}
http_port=${KS_HTTP_PORT:-$(env_get KS_HTTP_PORT)}; http_port=${http_port:-80}

# Fails fast with a clear, actionable message instead of a docker daemon
# error buried after several minutes of image loading — found in testing on
# a real machine that already had its
# own Postgres on 5432 and another service on 8080. Uses bash's /dev/tcp
# (no extra tools needed) rather than ss/netstat, which are not guaranteed
# present on every target machine.
port_in_use() {
  (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
}

check_ports() {
  local backend_port
  backend_port=${BACKEND_PORT:-$(env_get BACKEND_PORT)}
  backend_port=${backend_port:-8080}

  local conflict=false entry port
  for entry in "BACKEND_PORT=$backend_port" "KS_HTTPS_PORT=$https_port" "KS_HTTP_PORT=$http_port"; do
    port=${entry#*=}
    if port_in_use "$port"; then
      echo "port $port (${entry%%=*}) is already in use by something else on this machine." >&2
      conflict=true
    fi
  done
  if [ "$conflict" = true ]; then
    echo "Run again with a free port, e.g.: KS_HTTPS_PORT=8443 KS_HTTP_PORT=8080 ./scripts/install.sh   (BACKEND_PORT works the same way)." >&2
    exit 1
  fi
}

# A re-run on a machine whose stack is already up must not trip over its own ports.
if [ -z "$(docker ps -q --filter name='^knowledge-(backend|proxy)$')" ]; then
  check_ports
fi

# Images first: the secret generator below runs a helper image (node) and the
# model restore runs another (alpine); both come from the bundle, so a machine
# without internet access works.
if [ "$online" = true ]; then
  echo "==> online install: project images will be pulled from GHCR"
else
  echo "==> loading images"
  gunzip -c "$dist/images.tar.gz" | docker load
fi

fresh_install=false
bootstrap_password=""
if [ ! -f .env ]; then
  fresh_install=true
  echo "==> no .env yet — copying .env.example and generating fresh secrets (replaces the public Supabase demo keys it ships with)."
  cp .env.example .env
  ./scripts/generate-secrets.sh .env
  for var in KS_HTTPS_PORT KS_HTTP_PORT BACKEND_PORT KS_HOSTNAMES KS_PROXY_BIND; do
    if [ -n "${!var:-}" ]; then env_set "$var" "${!var}"; fi
  done

  # Initial password of the first admin. "admin" on purpose: it is valid for one login only
  # (must_change_password), the proxy listens on loopback until then, and an agent installing
  # this for someone else can name it without ever seeing a secret. KS_INITIAL_ADMIN_PASSWORD
  # overrides it (a stronger one, or a random one: KS_INITIAL_ADMIN_PASSWORD=$(openssl rand -hex 12)).
  bootstrap_password=${KS_INITIAL_ADMIN_PASSWORD:-admin}
  # Interface language of the instance and of its seeded documents (en, de, es); an installing agent passes the user's.
  if [ -n "${KS_DEFAULT_LANGUAGE:-}" ]; then env_set KS_DEFAULT_LANGUAGE "$KS_DEFAULT_LANGUAGE"; fi
  secrets_key=$(openssl rand -base64 32)
  backup_key=$(openssl rand -base64 32)
  sed -i.bak \
    -e "s|^KS_SECRETS_KEY=.*$|KS_SECRETS_KEY=$(sed_escape "$secrets_key")|" \
    -e "s|^KS_BACKUP_KEY=.*$|KS_BACKUP_KEY=$(sed_escape "$backup_key")|" \
    -e "s|^KS_BOOTSTRAP_ADMIN_LOGIN=.*$|KS_BOOTSTRAP_ADMIN_LOGIN=admin|" \
    -e "s|^KS_BOOTSTRAP_ADMIN_PASSWORD=.*$|KS_BOOTSTRAP_ADMIN_PASSWORD=$(sed_escape "$bootstrap_password")|" \
    .env
  rm -f .env.bak
else
  # A run that died before the first admin logged in (slow hardware) leaves the
  # initial password in .env; it is cleared only after a verified login. Show it again.
  pending_password=$(env_get KS_BOOTSTRAP_ADMIN_PASSWORD)
  if [ -n "$pending_password" ]; then
    fresh_install=true
    bootstrap_password=$pending_password
    echo "==> an earlier run did not finish: the first admin is still unclaimed, its initial password is shown again at the end."
  fi
fi

# From here on a plain `docker compose ...` in this directory sees the same files
# as this script. Always written, so an install made before the proxy existed
# picks it up on the next run.
env_set COMPOSE_FILE "$compose_file_var"
env_set KS_COOKIE_SECURE true
if [ "$https_port" = 443 ]; then env_set KS_HTTPS_SUFFIX ""; else env_set KS_HTTPS_SUFFIX ":${https_port}"; fi

if [ "$online" = true ]; then
  echo "==> the embeddings service will download BGE-M3 on first start (several GB)"
else
  echo "==> restoring the embedding model volume"
  # Labels as Compose writes them, so Compose adopts the volume without its "not created by Compose" warning.
  docker volume create --label com.docker.compose.project=knowledge-server --label com.docker.compose.volume=embeddings-data knowledge-server_embeddings-data >/dev/null
  helper_image=$(cat scripts/helper-image)
  docker run --rm \
    -v knowledge-server_embeddings-data:/data \
    -v "$(pwd)/$dist:/in" \
    "$helper_image" sh -c "tar xzf /in/embeddings-data.tar.gz -C /data"
fi

echo "==> starting the stack"
if [ "$online" = true ]; then
  docker compose "${compose_files[@]}" up -d --no-build
else
  docker compose "${compose_files[@]}" up -d
fi

# First name in KS_HOSTNAMES is the address printed and probed below.
host=$(env_get KS_HOSTNAMES); host=${host:-localhost}; host=${host%%,*}; host=${host// /}
url="https://${host}$([ "$https_port" = 443 ] || echo ":${https_port}")"
ca_file=certs/knowledge-root-ca.crt

echo "==> waiting for the proxy and its CA"
proxy_ready=false
for _ in $(seq 1 60); do
  if [ "$(docker inspect -f '{{.State.Health.Status}}' knowledge-proxy 2>/dev/null)" = healthy ]; then
    proxy_ready=true
    break
  fi
  sleep 2
done
if [ "$proxy_ready" != true ]; then
  echo "proxy did not become healthy in time — check: docker compose logs proxy" >&2
  exit 1
fi
mkdir -p certs
docker compose "${compose_files[@]}" cp proxy:/data/caddy/pki/authorities/local/root.crt "$ca_file"
echo "==> local CA root exported: $ca_file (public certificate only)"

echo "==> waiting for the backend (the migrate step applies the DB migrations first, internal/migrate)"
for _ in $(seq 1 60); do
  if curl -sf --cacert "$ca_file" --resolve "${host}:${https_port}:127.0.0.1" "${url}/healthz" >/dev/null 2>&1; then
    echo "==> up, verified over HTTPS against the local CA: ${url}/healthz"
    echo ""
    echo "==> next: ./scripts/trust-ca.sh   (makes this machine trust the CA; without it browsers warn)"
    if [ "$fresh_install" = true ]; then
      # Prove the first admin really exists and must change the password, then drop the
      # initial credentials from .env: they are spent and would only mislead later.
      admin_ok=false
      for _ in $(seq 1 15); do
        login_answer=$(curl -s --cacert "$ca_file" --resolve "${host}:${https_port}:127.0.0.1" \
          -X POST "${url}/api/auth/login" -H 'Content-Type: application/json' \
          -d "{\"username\":\"admin\",\"password\":\"$(json_escape "$bootstrap_password")\"}" || true)
        if grep -q '"must_change_password":true' <<<"$login_answer"; then admin_ok=true; break; fi
        sleep 2
      done
      if [ "$admin_ok" != true ]; then
        echo "the first admin could not log in with the initial password — answer was: ${login_answer:-<none>}" >&2
        echo "check: docker compose logs backend" >&2
        exit 1
      fi
      env_set KS_BOOTSTRAP_ADMIN_LOGIN ""
      env_set KS_BOOTSTRAP_ADMIN_PASSWORD ""
      echo ""
      echo "==> first admin (verified: the login works and demands a new password):"
      echo "    url:      ${url}"
      echo "    login:    admin"
      echo "    password: ${bootstrap_password}"
      echo "    Sign in NOW and choose your own password; until then anyone on this machine"
      echo "    can claim the account. The initial credentials are no longer stored in .env."
      echo ""
      echo "==> KEEP THIS KEY OUTSIDE THIS SERVER (password manager). It seals the secrets"
      echo "    inside every backup; without it a backup cannot be rebuilt into a .env:"
      echo "    KS_BACKUP_KEY=$(env_get KS_BACKUP_KEY)"
    fi
    exit 0
  fi
  sleep 2
done
echo "backend did not become healthy in time — check: docker compose logs backend" >&2
exit 1
