#!/usr/bin/env bash
# bundle.sh — package this stack for an air-gapped install: every Docker
# image the compose config needs, plus the BGE-M3 embedding model (normally
# downloaded from Hugging Face by the embeddings service on first boot — the
# one other thing besides images that needs internet).
#
# Run this on a machine WITH internet. It writes dist/images.tar.gz and
# dist/embeddings-data.tar.gz; scripts/package.sh then wraps them with the
# compose files and install scripts into dist/the-knowledge-<date>.tar.gz.
#
# Usage: ./scripts/bundle.sh [--refresh-model]
#   --refresh-model  download BGE-M3 again and rebuild dist/embeddings-data.tar.gz
#                    (otherwise an existing file is reused: the model rarely changes
#                    and the download is about 2 GB).
#
# Safe on a machine that runs a production stack from the same checkout name:
# this script never starts, stops or recreates a Compose service. It builds and
# pulls images, warms the model in a throw-away container with its own volume,
# and saves images. The one shared thing is the image tag
# `knowledge-server-backend:latest` / `knowledge-server-backup:latest`: building
# moves it to the new image. A running container keeps the image it started with,
# and the previous image is tagged `rollback-bundle-<time>` first (the same idea as
# the rollback tags of tk-update).
set -euo pipefail
cd "$(dirname "$0")/.."

refresh_model=false
[ "${1:-}" = "--refresh-model" ] && refresh_model=true

# The delivered stack includes the TLS proxy (docker-compose.proxy.yml); bundle its image too.
export COMPOSE_FILE=docker-compose.yml:docker-compose.proxy.yml

dist=dist
mkdir -p "$dist"

# docker-compose.yml refuses to resolve without secrets in .env (required
# variables). Building, pulling and listing images need none of them, so a
# throw-away env file with placeholder values is enough — and no .env of a
# real installation is read or written.
envfile=$(mktemp)
trap 'rm -f "$envfile"; docker rm -f ks-bundle-embeddings >/dev/null 2>&1 || true; docker volume rm ks-bundle-embeddings >/dev/null 2>&1 || true' EXIT
cp .env.example "$envfile"
for var in KS_APP_DB_PASSWORD KS_GRAPH_APP_PASSWORD KS_BACKUP_KEY KS_SECRETS_KEY; do
  sed -i "/^${var}=/d" "$envfile"
  printf '%s=bundle-placeholder-not-a-secret\n' "$var" >> "$envfile"
done
# Every compose call below (and build-backend.sh) uses the placeholder env file. The project name stays
# knowledge-server on purpose: the backup image has no explicit name, Compose derives it from the project,
# and the delivered stack expects knowledge-server-backup. Nothing here ever runs `up`, `down` or `restart`.
export COMPOSE_PROJECT_NAME=knowledge-server COMPOSE_ENV_FILES="$envfile"
compose() { docker compose "$@"; }

stamp=$(date +%Y%m%d%H%M%S)
for repo in knowledge-server-backend knowledge-server-backup; do
  if docker image inspect "$repo:latest" >/dev/null 2>&1; then
    docker tag "$repo:latest" "$repo:rollback-bundle-$stamp"
    echo "==> previous $repo:latest kept as $repo:rollback-bundle-$stamp"
  fi
done

echo "==> building the backend and backup images (Go server + embedded frontend)"
./scripts/build-backend.sh

echo "==> pulling upstream images"
# Two helper images the install scripts run: the model restore (scripts/helper-image) and the
# secret generator (scripts/generate-secrets.sh). They go into the bundle, so the target needs no registry.
helper_image=$(cat scripts/helper-image)
docker pull "$helper_image"
docker pull node:22-alpine
compose pull --ignore-buildable

if [ "$refresh_model" = true ] || [ ! -s "$dist/embeddings-data.tar.gz" ]; then
  echo "==> warming up the embedding model in a throw-away container"
  embed_image=$(compose config --images | grep text-embeddings-inference)
  docker volume create ks-bundle-embeddings >/dev/null
  docker run -d --name ks-bundle-embeddings -v ks-bundle-embeddings:/data \
    "$embed_image" --model-id "${EMBED_MODEL:-BAAI/bge-m3}" --auto-truncate >/dev/null
  ready=false
  for _ in $(seq 1 120); do
    if docker logs ks-bundle-embeddings 2>&1 | grep -q "Ready"; then
      ready=true
      break
    fi
    sleep 5
  done
  if [ "$ready" != true ]; then
    echo "the embedding container did not report ready in time — check: docker logs ks-bundle-embeddings" >&2
    exit 1
  fi
  docker rm -f ks-bundle-embeddings >/dev/null

  echo "==> exporting the embedding model volume to $dist/embeddings-data.tar.gz"
  docker run --rm \
    -v ks-bundle-embeddings:/data:ro \
    -v "$(pwd)/$dist:/out" \
    "$helper_image" sh -c "tar czf /out/embeddings-data.tar.gz -C /data ."
else
  echo "==> reusing $dist/embeddings-data.tar.gz (--refresh-model downloads the model again)"
fi

# The optional reranker (compose profile "reranker") needs no image of its own: it runs
# the same text-embeddings-inference image as the embeddings service, which is saved below. Its
# model (BAAI/bge-reranker-v2-m3) is NOT bundled: without internet, leave the profile off, or
# fill its reranker-data volume by hand the way the embedding model is filled above.
echo "==> saving images to $dist/images.tar.gz"
# Explicit :latest where Compose prints a bare name: a bare repository name makes `docker save` pick
# whatever tags that repository happens to carry (rollback tags included), not necessarily :latest.
images=$(compose config --images | sort -u | sed "/[:@]/!s/$/:latest/")
# shellcheck disable=SC2086
docker save $images "$helper_image" node:22-alpine | gzip > "$dist/images.tar.gz"

echo "==> bundle contents:"
du -sh "$dist"/images.tar.gz "$dist"/embeddings-data.tar.gz
echo "==> done. Next: ./scripts/package.sh, then copy dist/the-knowledge-<date>.tar.gz to the target."
