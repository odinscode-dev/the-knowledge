#!/usr/bin/env bash
# dev-backend.sh — fast iteration loop for backend-only changes:
# builds a plain Go binary (no Docker
# image, no frontend build — internal/webui embeds a committed placeholder
# dist/ for exactly this, see that package's doc comment) and runs it in a
# throwaway container on the SAME docker network as the real /opt/knowledge
# stack, reusing its running Postgres/embeddings/graph-db/auth/storage
# services by their compose DNS names (db, embeddings, auth, storage,
# graph-db) — no image rebuild, no `docker compose up`, and the real
# knowledge-backend container is never touched, so it keeps serving normal
# traffic throughout.
#
# What this deliberately does NOT give you: a separate database. There is
# only ever one Postgres/graph-db behind /opt/knowledge (see CLAUDE.md) — a
# document created here is a REAL document, visible to real search until you
# delete it, same as every other live-verification in this repo's history.
# This script is for testing behavior fast, not for consequence-free
# experimentation; clean up what you create.
#
# Usage: scripts/dev-backend.sh [port]   (default port 8090)
# Then:  curl http://localhost:8090/api/v1/healthz
#        MCP endpoint: http://localhost:8090/mcp (same bearer token as prod)
# Stop:  docker rm -f knowledge-backend-dev
#
# Needs: read access to /opt/knowledge/.env (for the real secrets — never
# printed, never copied into this repo) and the knowledge-server_default
# docker network to already exist (i.e. the real stack is up).
set -euo pipefail
cd "$(dirname "$0")/.."

PORT="${1:-8090}"
ENV_FILE="/opt/knowledge/.env"
NETWORK="knowledge-server_default"
CONTAINER=knowledge-backend-dev
BIN="$(mktemp -d)/knowledge-server"

if [ ! -f "$ENV_FILE" ]; then
  echo "missing $ENV_FILE — this script reuses the real stack's secrets, it does not invent its own." >&2
  exit 1
fi
if ! docker network inspect "$NETWORK" >/dev/null 2>&1; then
  echo "docker network $NETWORK not found — is the real stack up (cd /opt/knowledge && docker compose up -d)?" >&2
  exit 1
fi

echo "building backend/cmd/knowledge-server (no Docker layer, seconds not minutes)..."
( cd backend && CGO_ENABLED=0 GOOS=linux go build -o "$BIN" ./cmd/knowledge-server )

# Pulls only the specific values needed, rather than sourcing the whole file
# (it's Supabase's full self-host .env — unrelated values can contain spaces
# or characters that are not safe to `source` as shell). The composed KS_*
# connection strings below mirror docker-compose.yml's backend service
# environment block exactly, just pointed at a different host port.
envval() { grep -m1 "^${1}=" "$ENV_FILE" | cut -d= -f2-; }
KS_APP_DB_PASSWORD="$(envval KS_APP_DB_PASSWORD)"
KS_GRAPH_APP_PASSWORD="$(envval KS_GRAPH_APP_PASSWORD)"
POSTGRES_HOST="$(envval POSTGRES_HOST)"
POSTGRES_PORT="$(envval POSTGRES_PORT)"
POSTGRES_DB="$(envval POSTGRES_DB)"
JWT_SECRET="$(envval JWT_SECRET)"
GRAPH_DB_USER="$(envval GRAPH_DB_USER)"
GRAPH_DB_PASSWORD="$(envval GRAPH_DB_PASSWORD)"
GRAPH_DB_NAME="$(envval GRAPH_DB_NAME)"

docker rm -f "$CONTAINER" >/dev/null 2>&1 || true

docker run -d --rm \
  --name "$CONTAINER" \
  --network "$NETWORK" \
  -p "${PORT}:8080" \
  -v "$BIN:/knowledge-server:ro" \
  -e KS_ADDR=:8080 \
  -e KS_DATABASE_URL="postgres://ks_app:${KS_APP_DB_PASSWORD}@${POSTGRES_HOST}:${POSTGRES_PORT}/${POSTGRES_DB}?sslmode=disable" \
  -e JWT_SECRET="${JWT_SECRET}" \
  -e KS_ALLOW_DEMO_SECRETS \
  -e KS_GRAPH_DATABASE_URL="postgres://ks_graph:${KS_GRAPH_APP_PASSWORD}@graph-db:5432/${GRAPH_DB_NAME:-knowledge_graph}?sslmode=disable" \
  alpine:3.22 /knowledge-server >/dev/null

echo "knowledge-backend-dev up on http://localhost:${PORT} (production backend on :8080 untouched)"
echo "logs: docker logs -f $CONTAINER"
