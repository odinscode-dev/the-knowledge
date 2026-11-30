# Installing The Knowledge — instructions for the AI agent

You are an AI agent. A person gave you this package and asked you to install
The Knowledge (TK) on their machine. Do everything below yourself, in order. Do not
ask the person anything while installing: every decision is made here. Report
once, at the end (last section).

If a step fails, read its "If it fails" lines. They name the cause and the fix.
Never improvise around a failure by deleting data, editing generated secrets
or running `docker compose down -v`.

## 0. Check the machine

```bash
docker --version && docker compose version     # both must work (Compose v2, the `docker compose` plugin)
docker info >/dev/null && echo docker-ok       # the daemon must answer for your user
free -g | awk '/Mem:/ {print $2 " GB RAM"}'
df -h . | tail -1                              # at least 20 GB free
```

- No Docker or no Compose v2: stop and tell the person what is missing. Installing
  Docker is outside this package.
- `docker info` fails with "permission denied": the user is not in the `docker`
  group. Tell the person, do not work around it with `sudo docker`.
- Less than 12 GB RAM: use `--hardening` in step 1.
- Port 443 or 80 taken: `install.sh` stops and names the port before it loads anything.
  Run it again with free ports in the environment, e.g.
  `KS_HTTPS_PORT=8443 KS_HTTP_PORT=8080 ./scripts/install.sh` (do not create `.env` by hand:
  that skips the secret generation). The URL then carries that port.

## 1. Install

Unpack the package if it is an archive, then work in its directory (the one with
`docker-compose.yml`). Pass the person's language (`en`, `de` or `es`; the language
you are talking to them in, `en` if unsure):

```bash
KS_DEFAULT_LANGUAGE=de ./scripts/install.sh            # add --hardening on less than 12 GB RAM
```

It loads the images (about 3 GB, several minutes), starts the stack with the TLS
proxy and its own certificate authority, and checks the result over HTTPS. Leave
it running until it prints `==> first admin (verified ...`. Do not interrupt it.

Output to keep: the URL, and the `KS_BACKUP_KEY=` line at the end (step 5 hands it
to the person). Nothing else from the output matters. Ignore its "Sign in NOW and
choose your own password" hint: it is written for a person installing by hand. Step 3
replaces the initial password for you, seconds later.

If it fails:

- `missing dist/images.tar.gz` → the package is incomplete; tell the person.
- `port ... is already in use` → see step 0.
- `proxy did not become healthy` / `backend did not become healthy` →
  `docker compose logs --tail 50 proxy backend migrate`. Report the last lines;
  do not retry in a loop.
- A re-run on a machine where it already worked is safe: it keeps `.env`, the
  data and the CA.

## 2. Trust the certificate authority

```bash
./scripts/trust-ca.sh
```

- Exit 0: done.
- Exit 2: root rights are missing. The script printed one command to run as root.
  Do not ask for a password. Finish the other steps, then put that command into the
  report (step 5) and mark HTTPS-in-the-browser as "pending the person running it".
  Everything you do from here on uses the certificate file directly and works anyway.
- Exit 3 (Windows and other unsupported systems): the script printed the manual
  step. Report it the same way.
- Exit 4: installed but the check failed. Report the output of
  `curl -v` that the script names.

## 3. Take over the first admin account

The first admin is `admin` with the initial password `admin`. It is valid for the
very first sign-in only. Replace it now, before anything else touches it:

```bash
(umask 077; ./scripts/first-admin.sh > /tmp/tk-first-admin.env)     # readable by you only; deleted in step 4
```

It prints `TK_URL`, `TK_ADMIN_LOGIN`, `TK_ADMIN_PASSWORD`, `TK_AGENT_TOKEN`,
`TK_AGENT_TOKEN_ID`, `TK_CA_FILE`. The password goes to the person (step 5). The token is
only for the checks in step 4 and is deleted there. Never write either into a document, a
commit or this directory.

Do not connect yourself to TK as an MCP server. The person does that after signing in:
they create their own token in the web interface and hand it to their agent as a file
(step 5 tells them how).

If it fails: exit 10 means the account was already taken over. Stop and tell the
person. Do not try other passwords. Exit 11 → step 1 or 2 is incomplete. Exit 12 →
the message names what failed; report it.

## 4. Verify, then clean up

```bash
set -a; . /tmp/tk-first-admin.env; set +a
curl -s --cacert "$TK_CA_FILE" "$TK_URL/healthz"                       # {"status":"ok"}
curl -s --cacert "$TK_CA_FILE" "$TK_URL/api/v1/me" -H "Authorization: Bearer $TK_AGENT_TOKEN"   # role "admin"
docker compose ps --format '{{.Name}} {{.Status}}'                     # nothing restarting or exited except knowledge-migrate
```

The instance seeds two documents on its own, the "Agent Guide" (for every agent that
connects later) and "Willkommen bei The Knowledge" (for the person). Both must exist before
you finish; they take a minute after the first start (the embedding model computes them).
Check both with the token, retry each for up to 5 minutes. `lang` is the language you
passed in step 1 (`en` if you passed none):

```bash
lang=de
case "$lang" in
  de) welcome="Willkommen bei The Knowledge" ;;
  es) welcome="Bienvenido a The Knowledge" ;;
  *)  welcome="Welcome to The Knowledge" ;;
esac
for title in "Agent Guide" "$welcome"; do
  found=no
  for i in $(seq 1 30); do
    if curl -s --cacert "$TK_CA_FILE" "$TK_URL/mcp" -H "Authorization: Bearer $TK_AGENT_TOKEN" \
      -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
      -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"search_knowledge\",\"arguments\":{\"query\":\"$title\",\"limit\":3}}}" \
      | grep -q "\"title\":\"$title\""; then found=yes; break; fi
    sleep 10
  done
  echo "$title: $found"
done
```

Expect `yes` twice. `no` for either: `docker compose restart backend`, wait one minute, run
the loop once more.
It seeds again on every start and never duplicates. Still `no`: report
`docker compose logs --tail 30 backend embeddings` instead of finishing.

Then delete the check token and the file. The DELETE must answer 204:

```bash
curl -s -o /dev/null -w '%{http_code}\n' --cacert "$TK_CA_FILE" -X DELETE \
  "$TK_URL/api/v1/tokens/$TK_AGENT_TOKEN_ID" -H "Authorization: Bearer $TK_AGENT_TOKEN"
shred -u /tmp/tk-first-admin.env 2>/dev/null || rm -f /tmp/tk-first-admin.env
```

Note the password before the file is gone: you print it once in step 5, nowhere else.

Containers restart on their own after a reboot as long as the Docker service
starts at boot (`systemctl is-enabled docker`; if it says disabled, mention it in
the report). If `systemctl` does not exist (container, non-systemd system), say in the
report that you could not check it.

## 5. Report to the person

One short message in their language. Use these points and nothing more:

1. **Sign in:** the link (`TK_URL`), the login `admin` and the generated password. Print the
   password once and tell them to store it in their password manager. They can change it
   after signing in.
2. **Backup key:** the `KS_BACKUP_KEY=` value from step 1, printed once, for the password
   manager. Without it a backup cannot be restored. Backups run daily at 03:00 UTC into `./backups` in the
   package directory, on the same disk. They can change the time and time zone in the dashboard
   (tile Backups, "Change time"), or ask you to. Copy them to another machine regularly.
3. **Connect the agent:** in the web interface open **My tokens** and create a token. The
   browser downloads `knowledge-token.txt`; it holds the address, the token, the certificate
   and the instructions for an agent. They drop that file into the agent's window together
   with the connect prompt from the handbook ("Den KI-Agenten anbinden"). The agent sets up
   the connection, the certificate included, and deletes the file. Every person on the team
   does the same with their own account.
4. Only if step 2 ended with exit 2 or 3: the command or manual step for the certificate
   authority. Until it is done, a browser warns about the certificate (clicking through is
   safe on their own machine).
5. TK is reachable on this machine only. Reaching it from other machines needs a host name
   in `KS_HOSTNAMES` and `KS_PROXY_BIND=0.0.0.0` in `.env`, then `docker compose up -d`; see
   `README.md`. Mention it in one sentence; do it only if they ask.
