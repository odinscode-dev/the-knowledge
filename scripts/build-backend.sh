#!/usr/bin/env bash
# build-backend.sh — builds the backend image (Go server + embedded
# frontend, see backend/Dockerfile and internal/webui).
#
# This is a thin wrapper around `docker buildx bake` (see below) rather than a reason to
# call that directly, so bundle.sh and a plain developer build share one place to add
# build-time checks.
set -euo pipefail
cd "$(dirname "$0")/.."

# Compose 5 builds through buildx bake. Bake does not read COMPOSE_ENV_FILES, and the images
# do not contain these values, so placeholders satisfy the required variables.
export KS_APP_DB_PASSWORD="${KS_APP_DB_PASSWORD:-build-placeholder}"
export KS_GRAPH_APP_PASSWORD="${KS_GRAPH_APP_PASSWORD:-build-placeholder}"
export KS_BACKUP_KEY="${KS_BACKUP_KEY:-build-placeholder}"
export KS_SECRETS_KEY="${KS_SECRETS_KEY:-build-placeholder}"
# The commit the image is built from, served at GET /api/v1/version.
KS_VERSION="${KS_VERSION:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
export KS_VERSION

# The backup container (backend/Dockerfile.backup) is part of the stack too; it has to be in
# the image bundle for an air-gapped install. Its image has no name in the compose file
# (Compose derives it from the project name), so bake gets it here.
docker buildx bake -f docker-compose.yml \
  --set "backup.tags=knowledge-server-backup:latest" \
  --load backend db backup
