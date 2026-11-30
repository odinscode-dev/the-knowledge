# Development

Architecture, repository layout, building and testing, database migrations, interface languages and conventions.

## Architecture (summary)

- **Supabase (self-hosted)** — Postgres + pgvector, Auth (JWT), Storage API, RLS
  as the foundation for RBAC. Analytics (Logflare/Vector) has been deliberately
  **removed** → the Supabase stack is permissively licensed.
- **Go** — protocol and intelligence layer: MCP server (Streamable HTTP),
  PAT→JWT token exchange, hybrid search, graph traversal, security alerting.
  Provider-agnostic: MCP **and** REST, so any AI (Claude, ChatGPT,
  Gemini …) can connect.
- **Front end (Angular + Carbide NG)** — document maintenance, search, admin. Built on
  `@odinscode/carbide-ng-token` / `-core` / `-shell` / `-icons` (from npm).

Tools (licenses verified; all permissive except Poppler, GPL, run as a separate program): OCR **Tesseract**, embeddings
**BGE-M3** (multilingual, CPU), graph **Apache AGE** (separate Postgres 16 sidecar),
backup **pg_dump**/**pg_restore** (PostgreSQL License) and **rclone** (MIT, encrypted off-site copy).

## Structure

```
.
├── backend/            Go: MCP + REST server
│   ├── cmd/knowledge-server/   main
│   └── internal/               config, httpapi, …
├── frontend/           Angular + Carbide NG
├── supabase/           vendored Supabase self-hosting stack (docker/ tree)
│   ├── docker-compose.yml      official services, without analytics/vector
│   ├── .env.example
│   └── volumes/                envoy, db-init, pooler, functions
├── assets/             logo etc.
├── docker-compose.yml  includes supabase/ + backend
└── justfile            recurring commands
```

The Supabase stack under `supabase/` is the official `docker/` tree (pulled in via `include`), deliberately **without** `analytics` (Logflare) and `vector`. To upgrade, pull the files under `supabase/` fresh from the official repository. Services: db (Postgres 17 + pgvector), auth (GoTrue), rest (PostgREST), realtime, storage + imgproxy, meta, functions (Edge), supavisor (pooler), studio (dashboard), api-gw (Envoy).

## Run from a checkout

Use a Linux x86-64 host with internet access, Git, Docker with the Compose
plugin, and `openssl`. GitHub Actions publishes TK's backend, backup, and
database images to GitHub Container Registry after CI passes. The host pulls
those images and downloads the BGE-M3 embedding model on first start, so allow
several GB of disk space. No local Go, Node, or Buildx installation is needed.

```bash
git clone https://github.com/odinscode-dev/the-knowledge.git
cd the-knowledge
./scripts/install.sh --online
./scripts/trust-ca.sh
```

Open the HTTPS address printed by the installer. Sign in as `admin` with the
printed initial password and change it when prompted. Follow the
[installation guide](../QUICKSTART.md) for network access and the
[first session walkthrough](FIRST-SESSION.md) to try TK with an agent.

The installer generates a fresh `.env`, starts the HTTPS proxy, verifies the
first admin login, and prints the address and temporary password. It records
`docker-compose.registry.yml` in `.env`, so later `docker compose up -d` pulls
the current `main` images. `KS_IMAGE_TAG` can select a published release tag.
If the GHCR packages are private, sign in with Docker before installing;
public packages allow anonymous pulls. To build everything locally or install
without internet, use the bundle path below.

### Build an installable package

Run `./scripts/bundle.sh` first. Then install Node 24, the pnpm version declared in
`frontend/package.json`, Go 1.26+, and `jq` on the build machine. The package
script uses them to collect third-party license texts.

```bash
pnpm --dir frontend install --frozen-lockfile
./scripts/package.sh
```

Copy the resulting `dist/the-knowledge-<date>.tar.gz` to the target host and follow the
[installation guide](../QUICKSTART.md). The bundle contains the images and the
embedding model for the standard setup. The optional reranker needs its own model.

## Building and testing

Requirements: Docker, Go 1.26+, Node 22+ with pnpm (the version in
`frontend/package.json` applies), `just`, optionally `air`. `just dev-setup` checks these
and installs the front-end packages, all of them from the public npm registry.

```bash
just dev-setup         # check tools, install front-end packages
just check             # vet, Go tests including the RLS suite (Docker), Biome, types, front-end tests
just build             # build backend and front end
```

`just up` starts the complete stack (run `cp .env.example .env` first, and change the
secrets before production use); `just dev-frontend` starts Angular on :4200 (proxy: see
`frontend/proxy.conf.json`). The RLS suite (`internal/rlstest`) needs Docker. Without
`KS_RLS_REQUIRED=1` it skips itself when its database cannot be set up, so `go test ./...`
works on a machine without Docker; `just check`, `just test-rls` and CI set
`KS_RLS_REQUIRED=1`, which turns a failed setup — Docker missing or a broken migration —
into a failed run.

The database migrations live under `backend/migrations/`, embedded in the
backend binary (`backend/migrations/embed.go`). They are applied by the
Compose service `migrate` (`knowledge-server migrate`, `backend/internal/migrate/`,
tracked in `public.schema_migrations`), which runs before the backend on every
`docker compose up`, applies every migration not yet applied and then sets the
password of the `ks_app` role. If it starts before `storage-api` has bootstrapped
its own `storage` schema (migration 0002 needs it), it retries up to 15 times at
2-second intervals. The backend itself connects only as `ks_app` (migration 0034):
no schema changes, no role creation, no access to `auth.users`, document text or
`storage` — only the tables and columns it needs. Only the `migrate` container knows
the database owner's password. If the backend runs against a schema that is behind
the binary, it exits with a message to run `migrate` first. Anyone adding a new query
on `db.Pool()` (not `WithUser`) adds the grant in a migration; the RLS suite
(`internal/rlstest`) runs as `ks_app` and fails otherwise.
`KS_APP_DB_PASSWORD` (letters/digits, at least 24 characters, `openssl rand -hex 24`)
is in `.env`, as is `KS_GRAPH_APP_PASSWORD` for the graph database (Apache AGE): there the bootstrap user `graph` runs as a superuser, so the backend signs in as the restricted role `ks_graph`, which can only run `cypher()` on the graph `knowledge` (no `COPY ... PROGRAM`, no file access, no new roles). `migrate` sets up the role idempotently on every start, existing instances included; the graph server preloads the `age` library itself (`shared_preload_libraries`). The backup service keeps its access as `graph`. `just migrate` runs the service by hand; `just migrate-psql`
applies the SQL files directly (for debugging: a migration's psql error in plain text).

- Backend health check: `curl localhost:8080/healthz`
- Supabase API gateway (Envoy): deliberately no host port — reachable only on the internal network (the GoTrue signup and token endpoints do not belong on the network)
- Studio (dashboard): through the gateway, login from `DASHBOARD_USERNAME`/`DASHBOARD_PASSWORD`

`.env.example` contains the **insecure Supabase demo secrets** — replace them with `supabase/utils/generate-keys.sh` or your own values before any real use.

## Interface languages

German, English (default) and Spanish. Your own choice in the avatar menu ("Language") takes effect; otherwise the default language an admin sets under "Settings"; otherwise English. Before login, the language of the last session applies, otherwise the browser's.

- **Texts** live in `frontend/src/app/i18n/catalog/`. The catalogs for each language are loaded on demand; every visible text comes from them.
- **Numbers, dates, sizes, relative times** come from `frontend/src/app/i18n/format.ts`, never from `toLocaleString()` without a locale.
- **Welcome document:** on first start it is seeded in the instance language (`backend/onboarding/user-guide.<language>.md`, one title per language; a later language change does not seed a second copy). On a fresh installation, `KS_DEFAULT_LANGUAGE` (`en`, `de`, `es`, empty = English) sets the default language as long as no document exists yet. The Agent Guide stays in English (agents read it) and is only seeded into a fresh database; a later version of the guide goes into an existing document via `update_knowledge`.
- **Accessible names:** row actions in a list (edit, delete, remove …) get an `aria-label` that includes the row (`common.editNamed`, `common.deleteNamed`, …: "Edit: {name}"), so a screen reader does not read out "Edit" twenty times; the visible text stays part of the name.
- **Server error messages** carry a stable code next to the English text: `{"error": "cannot delete your own account", "code": "cannot_delete_self", "params": {}}`. The English text remains for agents, logs and older clients; the interface translates via the catalog key `error.<code>` (`errors.<language>.ts`). An unknown code shows the English text, never a bare key.
  - **New error:** create it in `backend/internal/httpapi/errors.go` with `defineError("code", "English text {placeholder}")`, send it in the handler with `writeError(w, status, errCode, errParams{…})` (return errors from deeper layers as `newError(errCode)` and send them with `writeFailure`), then add `error.<code>` to `errors.en.ts`, `errors.de.ts` and `errors.es.ts`. `go test ./internal/httpapi` checks that both lists match exactly and that the placeholders fit; the backup target's errors (`internal/backup/validation.go`) are included.
  - **In the front end:** the HTTP layer (`frontend/src/app/api/`) throws `ApiError` with the code; the pages show the translated text.
- **Not translated:** the `knowledge-token.txt` file an agent reads, and the MCP responses.
- **New language:** the code in `languages.ts`, `LOCALES` in `translate.ts`, one catalog file per area, the list in `backend/internal/httpapi/language.go` and the checks in a new migration (model: `0030_language.sql`).

## Conventions

pnpm, Biome, Vitest; code (identifiers, comments, strings), documentation and commit
messages in English. The Biome configuration lives in `frontend/biome.json`.
