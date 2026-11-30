# Veröffentlichungsprüfung The Knowledge (TK)

Branch `docs/english-polyform`, Stand 2026-11-29. Nichts committet, alles im Arbeitsbaum.

## Zusammenfassung

Der aktuelle Baum ist weitgehend sauber. Es gab keine echten Zugangsdaten, keine Dateien aus `.claude/`, Editor- oder Backup-Ordnern im Index und keine internen Ticketnummern außer allgemeinen Beispielen. Gefunden wurden:

| Kategorie | Treffer | Davon bereinigt |
|---|---|---|
| Interne Hosts (ocg/ock/oct, Ports) in Kommentaren, Texten, Testdaten | 4 Stellen (`projects.go:89`, `projects_test.go:21`, `agent-guide.md:468`, `gitdocs_test.go:31`) | 4 |
| Rechner- und Projektnamen aus Odins Netz (`gdog/knowledge-server`, `flux`, `10.0.0.46`) | 8 Stellen in 6 Dateien | 8 |
| Funktionale Abhängigkeit von ocg (Registry) | `frontend/.npmrc:1`, `frontend/pnpm-lock.yaml` (5 Tarball-URLs), README 264, 294 | 0 (Auftrag: nicht anfassen) |
| Go-Modulpfad `ocg/odinscode/the-knowledge` | 198 Dateien, 467 Zeilen (davon 2 Nicht-Go-Dateien: `backend/go.mod`, `backend/Dockerfile:94` im ldflags) | 0 (Auftrag) |
| Interne Ticketnummern | 0 echte; nur generische Beispiele `TK-15`, `TK-17`, `TK-18`, `TK-1…5` in Doku, Tool-Beschreibungen und Tests | 0 nötig |
| Zugangsdaten | 0 echte. `.env.example` enthält nur die öffentlichen Supabase-Demowerte, `KS_YOUTRACK_TOKEN=perm-...` ist ein Platzhalter, die Testdateien enthalten erkennbar erfundene Werte (`ks_Fake…`, `perm-abc`, `hunter2x`) | 0 |
| Personennamen, E-Mail, Heimatpfade | Außer den erlaubten Stellen (Vitali Wottschel) keine. Kein `/home/odin`, kein "Odin" im Baum | 0 |
| Interne Dateien | keine getrackt. `.claude/`, `.idea/`, `.directory`, `.env`, `backend/censor/runs/` sind vorhanden, aber ignoriert und nicht im Index | 0 |

## Was geändert wurde

- `backend/internal/mcp/projects.go:89`: Beispiel-Repository in der Tool-Beschreibung von `ssh://git@ocg:2222/odinscode/the-knowledge.git` auf `ssh://git@git.example.com:2222/org/project.git` (nur Beschreibungstext).
- `backend/internal/rlstest/projects_test.go:21`: Test-Repository-URL auf `git.example.com`.
- `backend/internal/rlstest/gitdocs_test.go:31`: Repo-Name `odinscode/mirror-…` auf `example-org/mirror-…` (rein lokale Testvariable).
- `backend/onboarding/agent-guide.md:468`: Beispiel `odinscode/the-knowledge:` auf `example-org/project:`. Der Text wird als Dokument gesät. Die Seeding-Logik nimmt die neue Fassung über die aufgezeichneten Hashes automatisch auf, `history.go` braucht keinen Eintrag.
- `backend/internal/censor/links/links_test.go:38`: Testadresse `https://git/gdog/knowledge-server` auf `https://git/org/project` (gofmt angewendet).
- `scripts/install.sh:63`: Kommentar ohne die Rechnernamen `gdog/knowledge-server, flux-server`.
- `backend/internal/secrets/ssh_test.go`: IP `10.0.0.46` auf `10.0.0.5`, Name `flux` auf `deploy` (Testwerte).
- `frontend/src/app/i18n/catalog/admin.de.ts`, `admin.en.ts`, `admin.es.ts`: Beispiel-IP `10.0.0.46` im Hilfetext auf `10.0.0.5` (in allen drei Katalogen gleich, Schlüssel und Text konsistent).

## Was bleibt und warum

1. **Go-Modulpfad** `ocg/odinscode/the-knowledge`: 198 Dateien, 467 Zeilen; zusätzlich `backend/internal/migrate/migrate.go:1` (Kommentar) und `backend/Dockerfile:94` (ldflags). Nicht angefasst, wie vereinbart.
2. **Private Pakete `@odinscode/*`** (nicht angefasst), Fundstellen:
   - Konfiguration: `frontend/.npmrc:1` (Registry `https://ocg/api/packages/odinscode/npm/`), `frontend/package.json:25-28` (carbide-ng-core, -icons, -shell, -token), `:39` (`@odinscode/biome-config`), `frontend/pnpm-workspace.yaml:8`, `frontend/biome.json:2`, `frontend/pnpm-lock.yaml` (Einträge plus 5 Tarball-URLs mit `https://ocg/…`, nicht von Hand ändern), `frontend/src/styles.css:1`, `renovate.json:8-9`.
   - Build: `backend/Dockerfile:15,34` (Kommentare zur privaten Forgejo-Registry, BuildKit-Secret `npmrc`), `docker-compose.yml:28` (Kommentar, Secrets `NPMRC_PATH`, `NPM_REGISTRY_CA_PATH`), `scripts/third-party-licenses.sh:68-71`.
   - Doku: `README.md:264,293-294,357-358`, `FEATURES.md:177`, `frontend/README.md:3`.
   - Quelltext: 69 Dateien unter `frontend/src` importieren `@odinscode/carbide-ng-core`, `-icons` oder `-shell`; unter anderem alle Seiten unter `pages/`, `layout/*`, `shared/confirm-dialog.ts`, `api/preferences.ts`, `app.ts`. `tsconfig` und Biome kommen über `@odinscode/biome-config` (`biome.json`); `frontend/tsconfig*.json` selbst verweist nicht darauf, README 357 nennt aber `@odinscode/tsconfig`.
3. **Dev-Proxy `frontend/proxy.conf.json`**: `127.0.0.1:8183` ist der lokale Backend-Port der Entwicklung (funktional, kein Geheimnis; ist nicht in `scripts/dev-backend.sh` oder README dokumentiert).
4. **Allgemeine Beispiele**, bewusst belassen: Ticketschlüssel `TK-15` usw. (Doku, Tool-Beschreibungen, Tests), `knowledge.local` (Standard-Login-Domain in `config.go:15`), Hosts wie `garage`, `nas.lan`, `git`, `embeddings`, `10.0.0.x`/`192.168.1.11` in Tests, Fake-Tokens in Maskierungstests, die Supabase-Demo-JWTs in `.env.example:35-36`.
5. `supabase/`: nichts Auffälliges gefunden (kein ocg/ock/oct/odin).

## Offene Fragen für Odin

1. **Go-Modulpfad**: Muss vor dem Release umgestellt werden (`ocg/…` ist kein auflösbarer Pfad, `go install`/`go get` von außen geht damit nicht). Empfehlung: auf `github.com/<konto>/the-knowledge` setzen, sobald der Name feststeht; mechanisch per `sed` über 198 Dateien plus `go.mod` und `Dockerfile:94`.
2. **`@odinscode/*` und `pnpm-lock.yaml`**: Das Lockfile enthält Tarball-URLs auf `https://ocg/`. Nach der Lösung der Paketfrage muss es neu erzeugt werden. Empfehlung: erst Pakete öffentlich machen (npmjs oder GitHub Packages), dann `.npmrc`, Lockfile, Dockerfile-Kommentare und README gemeinsam anpassen.
3. **Doppelte Bilder im Wurzelverzeichnis**: `the-knowledge-logo.png` und `the-knowledge-background.png` sind getrackt, dazu `assets/knowledge-*` und `frontend/public/knowledge-*`. Unklar, ob die Wurzel-Kopien benutzt werden. Nicht gelöscht. Empfehlung: Verwendung prüfen (README?) und sonst entfernen.
4. **Eigenes Branding in `assets/`/Logo**: Bitte prüfen, ob die Bilder frei veröffentlicht werden dürfen (keine Dritt-Bildrechte). Aus dem Baum nicht erkennbar.
5. **`scripts/tk-drill.service` / `.timer`, `scripts/tk.service`**: nur auf Pfade wie `/home` und feste Benutzer geprüft, nichts gefunden. Empfehlung: bei Gelegenheit einmal von Hand gegenlesen.
6. **`backend/Dockerfile:15,34`, `docker-compose.yml:28`** sprechen von der "privaten Forgejo-Registry" und von "this machine's ~/.npmrc". Folgt der Paketfrage; Texte nach der Entscheidung neutral fassen.

## Build und Tests

- `go build ./...` ohne Fehler.
- `go vet ./...` ohne Ausgabe (sauber).
- `gofmt -l` auf `internal cmd onboarding`: leer (nach `gofmt -w` auf `links_test.go`).
- `go test ./internal/censor/links ./internal/mcp ./internal/secrets ./onboarding ./internal/rlstest`: alle `ok` (rlstest 38 s; die Datenbank war offenbar verfügbar, andernfalls hätten die Tests übersprungen).
- Front end nicht installiert und nicht gebaut (privates Registry); die Katalogänderungen sind reine Textersetzungen in Zeichenketten.

## Werkzeuge

Die OCK-Tools (`knowledge`: `project_brief`, `remember`, Aufgabenliste) waren in dieser Sitzung nicht verfügbar (ToolSearch fand sie nicht). Es wurden daher keine Projektnotizen und keine OCK-Aufgabenliste angelegt; die Arbeit lief ohne Aufgabenliste. Es wurde kein Token in Dateien oder Berichte geschrieben.
