# Third-Party Notices

This product's backend image bundles the following third-party binaries as
external command-line tools (invoked as subprocesses via `os/exec`, never
linked into `knowledge-server`'s own Go binary). See `LICENSE` for this
package's own license.

## office2pdf (Apache License 2.0)

Converts DOCX/XLSX/PPTX to PDF for inline preview (`internal/convert`).
Fetched as a prebuilt static binary, pinned by version and checksum in
`backend/Dockerfile`.

- Project: https://github.com/developer0hye/office2pdf
- License: Apache License 2.0 — permissive, no source-offer obligation.

## Tesseract OCR (Apache License 2.0) and Leptonica (BSD-2-Clause)

OCRs standalone scanned images and rasterized PDF pages
(`internal/extract/ocr.go`, `pdf_ocr.go`). Installed from Debian's
`tesseract-ocr` package (with `tesseract-ocr-deu`/`tesseract-ocr-eng`
language data) in `backend/Dockerfile`'s `tesseract` build stage.

- Project: https://github.com/tesseract-ocr/tesseract
- License: Apache License 2.0 — permissive, no source-offer obligation.
- Leptonica (Tesseract's image-processing dependency): BSD-2-Clause —
  permissive, no source-offer obligation.

## Poppler / pdftoppm (GNU GPL v2 or later)

Rasterizes each page of a fully-scanned PDF (one with no embedded text layer
at all) to an image before Tesseract OCRs it (`internal/extract/pdf_ocr.go`).
Installed from Debian's `poppler-utils` package in `backend/Dockerfile`'s
`tesseract` build stage, unmodified from upstream/Debian.

- Project: https://poppler.freedesktop.org/
- License: GNU General Public License, version 2 or (at your option) any
  later version. Full text: https://www.gnu.org/licenses/old-licenses/gpl-2.0.html
  and https://www.gnu.org/licenses/gpl-3.0.html
- **A deliberate exception to the preference for permissive licenses.** Poppler is
  started as a separate program, so `knowledge-server`'s own code stays outside the
  GPL's scope; Poppler is merely aggregated with this product, whose own code is
  licensed under the PolyForm Noncommercial License 1.0.0.
- **Source availability**: Poppler is used entirely unmodified, as packaged
  by Debian. The corresponding source for the exact version bundled in a
  given image can be obtained from Debian's own source packages. Since
  Debian's mirrors eventually rotate old versions out, the durable pointer is
  Debian's snapshot archive:
  `https://snapshot.debian.org/package/poppler/` — look up the version
  installed in the image (see below) and download the matching source
  package from there. Written request: if you received a copy of this
  product and cannot access the above, contact vitali.wottschel@outlook.com to receive
  the corresponding Poppler source for the version you received.
- **Determining the exact bundled version**: the Debian package version
  changes as Debian ships security updates to bookworm; it is not hardcoded
  here to avoid this notice silently going stale. To check what a specific
  built image actually contains:
  ```bash
  docker run --rm --entrypoint /usr/bin/pdftoppm <image> -v
  ```
  (At the time this notice was written, Debian bookworm's candidate version
  was `poppler-utils 22.12.0-2+deb12u3`.)

## Caddy (Apache License 2.0)

TLS reverse proxy in front of the backend, with its own local certificate
authority (`docker-compose.proxy.yml`, `proxy/Caddyfile`). Runs as the unmodified
upstream container image `caddy:2.11.4-alpine`.

- Project: https://caddyserver.com/ (https://github.com/caddyserver/caddy)
- License: Apache License 2.0 — permissive, no source-offer obligation.

## Components from other authors in the delivered images

The package ships container images that are built or pulled unmodified as listed
below. `THIRD-PARTY-LICENSES.txt` holds the license texts of the libraries compiled
into the backend and the web interface (Go modules and npm packages; all MIT, ISC,
BSD, Apache-2.0 or 0BSD).

| Image | Role | License |
|---|---|---|
| `knowledge-server-db` (derived from `supabase/postgres`) | Database | PostgreSQL License; extensions see "Database image" below |
| `supabase/gotrue` | Sign-in (Auth) | MIT |
| `supabase/storage-api` | Original files | Apache-2.0 |
| `supabase/supavisor` | Connection pooler | Apache-2.0 |
| `envoyproxy/envoy` | Internal API gateway | Apache-2.0 |
| `apache/age` | Graph database (extension for PostgreSQL 16) | Apache-2.0 |
| `ghcr.io/huggingface/text-embeddings-inference` | Embedding server | Apache-2.0 |
| BAAI/bge-m3 (model weights, delivered as `embeddings-data.tar.gz`) | Embeddings | MIT |
| `caddy` | TLS proxy | Apache-2.0 (see above) |
| `node:22-alpine` | Runs the secret generator during installation | MIT (Node.js); the Alpine base is listed below |
| `alpine` | Restores the embedding model during installation | Alpine packages, see below |

### Database image: GIS extensions removed

`knowledge-server-db` is the upstream `supabase/postgres` image with PostGIS, pgRouting
(both GPL-2.0 or later) and the libraries they link (SFCGAL, GDAL, GEOS, PROJ) removed;
`postgres/Dockerfile` in this package shows how, and the result is flattened into one
layer so that nothing of them stays in a lower layer. The Knowledge does not use them.
Everything else in the image is the unmodified upstream build.

The PostgreSQL extensions that remain (among them pgvector, pgcrypto, pg_net, pg_cron,
pg_graphql, pgsodium and supabase_vault) are under the PostgreSQL License, MIT, BSD or
Apache-2.0. PGroonga uses the Groonga full-text engine, which is LGPL-2.1; the image links
it as a shared library and does not modify it.

- Source of the image: https://github.com/supabase/postgres (built with Nix from the
  Nixpkgs revision it names). Groonga: https://github.com/groonga/groonga.
- On written request to vitali.wottschel@outlook.com, the maintainer provides the corresponding source of the LGPL and GPL
  components for the version you received, for three years from delivery.

### Operating-system packages in the images

The images rest on these bases: distroless Debian 12 plus the Debian libraries that
Tesseract and Poppler need (backend), Alpine with the official `postgres:17-alpine` (backup),
Alpine (Caddy, `alpine`, `node:22-alpine`), Debian 13 (Apache AGE), Debian 12 (embedding
server), Ubuntu 22.04 (Envoy) and the Nix-built system of the Supabase images. These bases
contain packages under the GPL, LGPL and other licenses (for example BusyBox, the GNU C
library and, in the shell-based images, bash and GNU coreutils). They are unmodified
distribution packages. Their license texts are in the images under
`/usr/share/doc/<package>/copyright` (Debian, Ubuntu) and `/usr/share/licenses`
(Alpine). The corresponding source is available from the distributions
(https://snapshot.debian.org, https://sources.debian.org, https://git.alpinelinux.org/aports,
https://archive.ubuntu.com) and, on written request, from vitali.wottschel@outlook.com for three years from
delivery.
