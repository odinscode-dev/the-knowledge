# Knowledge — recurring commands. Run `just` to list.

default:
    @just --list

# Start the infra stack (Postgres + backend) in the background.
up:
    docker compose up -d --build

# Stop the stack.
down:
    docker compose down

# Start the stack capped at the documented v1 "Minimum" sizing profile
# (8 GB RAM / ~3 cores total — docker-compose.hardening.yml) to measure
# whether that estimate actually holds instead of trusting it.
hardening-test:
    docker compose -f docker-compose.yml -f docker-compose.hardening.yml up -d --build

# Applies pending migrations and sets the ks_app password: what the `migrate`
# compose service does on every `up`, run by hand.
migrate:
    docker compose run --rm migrate

# Debugging: applies the SQL files straight through psql (as the database owner)
# to see a migration's own error output. Does not record them in
# public.schema_migrations and does not set the ks_app password — run `just
# migrate` afterwards.
migrate-psql:
    #!/usr/bin/env bash
    set -euo pipefail
    for f in backend/migrations/*.sql; do
      echo "applying $f"
      docker compose exec -T db psql -U postgres -d "${POSTGRES_DB:-postgres}" -v ON_ERROR_STOP=1 < "$f"
    done

# Follow backend logs.
logs:
    docker compose logs -f backend

# Checks that every tool the other recipes need is installed, and installs the
# frontend packages. Go and just go to ~/.local without root.
dev-setup:
    #!/usr/bin/env bash
    set -uo pipefail
    missing=0
    for t in go node pnpm docker air tesseract pdftoppm; do
      if command -v "$t" >/dev/null; then printf '  ok      %s\n' "$t"; else printf '  missing %s\n' "$t"; missing=1; fi
    done
    command -v air >/dev/null || echo "  air: go install github.com/air-verse/air@latest"
    docker info >/dev/null 2>&1 || { echo "  docker daemon not reachable (needed for up and the RLS tests)"; missing=1; }
    (cd frontend && pnpm install --frozen-lockfile) || missing=1
    exit $missing

# Run the Go backend with live reload (needs `air`).
dev-backend:
    cd backend && air

# Run the frontend dev server (Angular).
dev-frontend:
    cd frontend && pnpm start

# Build everything.
build:
    cd backend && go build ./...
    cd frontend && pnpm build

# Lint / typecheck / test. The Go test run includes the RLS integration suite
# (internal/rlstest), which starts a throwaway Postgres via testcontainers and
# self-skips when Docker is unavailable — so this stays green on a machine
# without a Docker socket.
check:
    cd backend && go vet ./...
    cd backend && KS_RLS_REQUIRED=1 go test ./...
    cd frontend && pnpm check
    cd frontend && pnpm typecheck
    cd frontend && pnpm test
    # The build compiles the templates, which typecheck does not look at.
    cd frontend && pnpm build

# Just the RLS/role integration suite: runs the real
# migrations against a throwaway Postgres and checks the access policies through
# the app's own db.WithUser entry point. Needs a reachable Docker socket.
test-rls:
    cd backend && KS_RLS_REQUIRED=1 go test -v -count=1 ./internal/rlstest/

# Seed the shipped "Agent Guide" onboarding document — run once
# per new deployment, with an admin/supervisor PAT (KS_PAT env var). Without
# it, a connecting agent's initialize instructions point at a document that
# doesn't exist yet.
seed-onboarding-doc:
    ./scripts/seed-onboarding-doc.sh

# Build the air-gapped image bundle (dist/images.tar.gz + embeddings-data.tar.gz).
# Needs internet; run this on a machine that has it, before `just package`.
bundle:
    ./scripts/bundle.sh

# Pack the single downloadable artifact (dist/the-knowledge-<date>.tar.gz):
# compose files, install/secret-generation scripts and the image bundle from
# `just bundle` — nothing else needed on the target machine.
package:
    ./scripts/package.sh

# Make a backup right now (the daily one runs on its own; see docs/OPERATIONS.md).
backup-now:
    docker compose exec backup ks-backup once

# List the backup sets.
backup-list:
    docker compose exec backup ks-backup list

# Check a backup set (default: the newest): checksums, readable dumps and archives.
backup-verify set="latest":
    docker compose exec backup ks-backup verify {{set}}

# Prove a backup can be restored: restores it into a throwaway database and
# checks the result. Never touches the running stack.
backup-drill set="latest":
    ./scripts/restore-drill.sh {{set}}

# Copy the backups to the off-site target now (set up in the dashboard, docs/OPERATIONS.md "Off-site copy").
backup-offsite:
    docker compose exec backup ks-backup offsite

# Check, read-only, that the off-site target and its passphrase work (target from the dashboard).
backup-offsite-check:
    docker compose exec backup ks-backup check-target

# Prove the way back: fetch the newest set from the off-site target into a
# throwaway directory and restore it into a scratch database. Only reads the
# target. env_file holds the target as KS_PULL_* (docs/OPERATIONS.md "Off-site copy").
backup-offsite-drill env_file set="latest":
    ./scripts/offsite-drill.sh {{env_file}} {{set}}
