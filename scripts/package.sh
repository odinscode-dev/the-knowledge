#!/usr/bin/env bash
# package.sh — assemble the single downloadable artifact: everything a target
# machine needs to run `./install.sh` and get a fresh, empty-database The
# Knowledge instance, with no git checkout and no internet access required.
#
# Prerequisite: dist/images.tar.gz and dist/embeddings-data.tar.gz already
# built by scripts/bundle.sh (this script does not rebuild them — re-run
# bundle.sh first if the backend image or embedding model changed).
#
# Output: dist/the-knowledge-<date>.tar.gz — download this one file, ship it,
# `tar xzf` + `./scripts/install.sh` on the target machine.
set -euo pipefail
cd "$(dirname "$0")/.."

dist=dist
if [ ! -f "$dist/images.tar.gz" ] || [ ! -f "$dist/embeddings-data.tar.gz" ]; then
  echo "missing $dist/images.tar.gz and/or $dist/embeddings-data.tar.gz — run scripts/bundle.sh first" >&2
  exit 1
fi

version=$(date +%Y-%m-%d)
name="the-knowledge-${version}"
stage="$dist/package/${name}"

rm -rf "$dist/package"
mkdir -p "$stage/postgres" "$stage/supabase/volumes/db" "$stage/supabase/volumes/pooler" "$stage/supabase/volumes/api/envoy" "$stage/graph-db" "$stage/scripts"

cp docker-compose.yml docker-compose.proxy.yml docker-compose.hardening.yml .env.example LICENSE THIRD-PARTY-NOTICES.md AGENT-INSTALL.md "$stage/"
./scripts/third-party-licenses.sh "$stage/THIRD-PARTY-LICENSES.txt"
mkdir -p "$stage/proxy"
cp proxy/Caddyfile "$stage/proxy/"
cp QUICKSTART.md "$stage/README.md"
cp RESTORE.md "$stage/"
cp graph-db/init.sql graph-db/repair-after-restore.sql "$stage/graph-db/"
cp postgres/Dockerfile "$stage/postgres/"
cp supabase/docker-compose.yml "$stage/supabase/"
cp supabase/volumes/db/*.sql "$stage/supabase/volumes/db/"
cp supabase/volumes/pooler/pooler.exs "$stage/supabase/volumes/pooler/"
cp supabase/volumes/api/envoy/*.yaml supabase/volumes/api/envoy/docker-entrypoint.sh "$stage/supabase/volumes/api/envoy/"
# Deliberately NOT copied: supabase/volumes/db/data (the actual Postgres data
# directory — gitignored, may hold this dev checkout's local data) and
# supabase/volumes/storage (storage-api's file backend, may hold local test
# uploads). Both are bind-mount targets Docker creates empty on its own when
# the host path doesn't exist yet — leaving them out is what makes the
# downloaded database start genuinely empty, not an accidental omission.
cp scripts/install.sh scripts/trust-ca.sh scripts/first-admin.sh scripts/generate-secrets.sh scripts/helper-image scripts/tk.service scripts/tk-drill.service scripts/tk-drill.timer \
  scripts/restore-drill.sh scripts/offsite-drill.sh scripts/rotate-secrets.sh scripts/update.sh "$stage/scripts/"
chmod +x "$stage/scripts/install.sh" "$stage/scripts/trust-ca.sh" "$stage/scripts/first-admin.sh" "$stage/scripts/generate-secrets.sh" \
  "$stage/scripts/restore-drill.sh" "$stage/scripts/offsite-drill.sh" "$stage/scripts/rotate-secrets.sh" "$stage/scripts/update.sh"

# VERSION and MANIFEST.sha256 let scripts/update.sh tell which version is installed and which
# program files were edited locally. The manifest lists every file except dist/ (the images) and itself.
echo "$(date +%Y-%m-%d) $(git rev-parse --short HEAD 2>/dev/null || echo nogit)" > "$stage/VERSION"
(cd "$stage" && find . -type f ! -path './dist/*' ! -name MANIFEST.sha256 | sed 's|^\./||' | LC_ALL=C sort | xargs sha256sum > MANIFEST.sha256)

echo "==> copying image bundle (this is the big part, several GB)"
cp "$dist/images.tar.gz" "$dist/embeddings-data.tar.gz" "$stage/dist/" 2>/dev/null || {
  mkdir -p "$stage/dist"
  cp "$dist/images.tar.gz" "$dist/embeddings-data.tar.gz" "$stage/dist/"
}

echo "==> packing $dist/${name}.tar.gz"
tar czf "$dist/${name}.tar.gz" -C "$dist/package" "$name"
rm -rf "$dist/package"

echo "==> done:"
du -sh "$dist/${name}.tar.gz"
echo "==> distribute this one file. Target machine: tar xzf ${name}.tar.gz && cd ${name} && ./scripts/install.sh"
