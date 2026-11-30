# Install The Knowledge

This guide starts with a `the-knowledge-<date>.tar.gz` bundle. It contains the container
images and embedding model for a fresh instance. On the target Linux x86-64 host you
need Docker with the Compose plugin and `openssl`. You can install without internet access.
If you have a Git checkout and internet access, run
`./scripts/install.sh --online` instead; it pulls TK's images built by GitHub.
See [Run from a checkout](https://github.com/odinscode-dev/the-knowledge/blob/HEAD/docs/DEVELOPMENT.md#run-from-a-checkout).

## First sign-in

1. Unpack the bundle and run the installer from the extracted directory.
2. On the installation host, run `./scripts/trust-ca.sh` so the browser trusts the
   local HTTPS certificate. For access from another machine, follow the network
   setup below.
3. Open the address printed by the installer, normally `https://localhost`.
   Sign in as `admin` with the printed password and immediately choose a new one.
4. Open **?** for the handbook. Search for **Agent Guide** to try search, or create
   a token under **Tokens** to connect an MCP client.

## Installing with an AI agent (recommended)

Unpack the package, then give the agent (Claude Code or any other agent allowed to run
shell commands) this task — with the actual path:

> Install The Knowledge from `/path/to/the/unpacked/package`. First read
> `AGENT-INSTALL.md` in it completely and carry out every step yourself without
> asking questions. Finish with exactly the report its last section asks for.

The agent installs TK, sets up HTTPS with your own certificate authority, immediately
replaces the initial password `admin`/`admin` with a strong one, connects itself to TK
and at the end hands you the address, the password and the next steps. After that,
start a **new** agent session.

## Installing by hand

```bash
tar xzf the-knowledge-YYYY-MM-DD.tar.gz
cd the-knowledge-YYYY-MM-DD
./scripts/install.sh
```

Replace `YYYY-MM-DD` with the date in the bundle's filename.

The script

1. creates a `.env` on its first run and replaces all secrets in it with freshly
   generated, real values (not the publicly known Supabase demo keys that
   `.env.example` otherwise ships with),
2. checks whether the required ports (`KS_HTTPS_PORT` 443, `KS_HTTP_PORT` 80,
   `BACKEND_PORT` 8080) are free on this machine and stops with a clear message if
   not (then start again with free ports, e.g.
   `KS_HTTPS_PORT=8443 KS_HTTP_PORT=8080 ./scripts/install.sh`) — instead of failing
   halfway through startup with a cryptic Docker error,
3. loads the bundled Docker images (`dist/images.tar.gz`) and the embedding model
   (`dist/embeddings-data.tar.gz`),
4. starts the stack (`docker compose up -d`) including the TLS proxy
   (Caddy, `docker-compose.proxy.yml`). On its first start the proxy creates its own
   certificate authority; its public root certificate is then in
   `certs/knowledge-root-ca.crt`,
5. creates the first admin account (login `admin`, initial password `admin` unless
   you set `KS_INITIAL_ADMIN_PASSWORD`), checks by signing in that it works, and
   shows the credentials at the end. The first admin must choose a new password
   before the app allows normal use. **Sign in and change it right away**. Until
   then, anyone on this machine who knows the initial password
   can take over the account. That is why the proxy initially listens only on
   `127.0.0.1`. Afterwards the credentials are no longer in `.env`.
6. seeds the "Agent Guide" (for AI agents) and "Welcome to The Knowledge" (for human
   users) automatically in the background — no manual step needed, but on very slow
   hardware it can take a few minutes (computing the embeddings).

On limited hardware (~8 GB RAM, 2–4 cores) use `./scripts/install.sh --hardening`
— it limits the stack to the documented minimum sizing profile
(`docker-compose.hardening.yml`).

The interface then runs at `https://localhost` (port from `KS_HTTPS_PORT`; the names
it can be reached under are in `KS_HOSTNAMES`). So that browsers and tools trust the
certificate, run once

```bash
./scripts/trust-ca.sh
```

It adds the root certificate to this machine's certificate store (and to the browser
stores) and checks the result. Without `sudo` rights it prints the command an
administrator has to run. Node-based clients (Claude Code and other MCP clients) do
not read the system store: they need `NODE_EXTRA_CA_CERTS=<path to
certs/knowledge-root-ca.crt>`.

By default the proxy listens only on `127.0.0.1` (`KS_PROXY_BIND`). For access from
the network: add the machine's name to `KS_HOSTNAMES` (names, not bare IP addresses
— without a name the server cannot pick the certificate), set
`KS_PROXY_BIND=0.0.0.0` and run `docker compose up -d` — only after the first admin
has changed their password. On other computers, fetch the root certificate from
`http://<name>/ca.crt` and add it there as well. The root certificate and its key live
in the `proxy-data` volume; if it is lost, all clients have to trust a new root. The
Supabase gateway port is deliberately not exposed on the host.

## Afterwards

- **Permanent operation (systemd):** copy `scripts/tk.service` as a template to
  `/etc/systemd/system/tk.service`, set `User=` to the actual local user (in the
  `docker` group), then
  `sudo systemctl daemon-reload && sudo systemctl enable --now tk`. From then on the
  stack starts automatically at boot, and can still be stopped and started cleanly at
  any time with `sudo systemctl stop/start tk`.
- **Restore drill:** copy `scripts/tk-drill.service` and `scripts/tk-drill.timer` to `/etc/systemd/system/` as well (adjust the user), then `sudo systemctl enable --now tk-drill.timer`: once a week the newest backup set is restored into a throwaway database and checked; the result shows up in the dashboard (details in `RESTORE.md`).
- **Sizing:** see `--hardening` above.
- **Monitoring:** add a token to `.env` (`KS_MONITOR_TOKEN=$(openssl rand -hex 24)`) and restart the
  backend. `GET /api/v1/status` then responds with 200 when everything is fine, and with 503 and the
  reasons when it is not: database, backup (older than 36 hours counts as stale), off-site copy
  and embedding service. A monitoring service such as Uptime Kuma calls the address with the header
  `Authorization: Bearer <token>`. The token opens only this endpoint.
- **Updates:** unpack the new package into its own folder and run
  `./scripts/update.sh --check` there. It shows what changes: program files and missing
  values in `.env`. Then run `./scripts/update.sh`. The script first takes a verified
  backup, replaces the program files, loads the images, names the services that will
  restart, restarts them and checks the result. `.env`, `backups/`, the data and
  `certs/` are left untouched. A file you changed locally that the new package also
  changes stays as it is; the new version is placed next to it as `<file>.new`.
  If something fails and no database migration has run yet, the script rolls back by
  itself. If one has already run, the way back is the backup (`RESTORE.md`), because
  migrations only run forward.

## License

The Knowledge is licensed under the [PolyForm Noncommercial License 1.0.0](LICENSE).
Personal use and use by noncommercial organisations (charities, schools, universities,
public research institutions, government bodies) are free; any commercial use, including
internal use in a company, requires a commercial license (vitali.wottschel@outlook.com).
The package contains
components by other authors (Supabase stack, Apache AGE, Caddy, BGE-M3 via Hugging Face
Text Embeddings Inference and others) under their own licenses; an overview and source
notes are in `THIRD-PARTY-NOTICES.md`, and the license texts of the built-in libraries in
`THIRD-PARTY-LICENSES.txt`.
