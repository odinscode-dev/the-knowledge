# Multi-stage build for the knowledge-server Go binary.
# The knowledge-server binary itself is still CGO_ENABLED=0/static; the final
# image moved off distroless/static to distroless/base (glibc + dynamic
# linker, still no shell/package manager) only because Tesseract (below) is
# dynamically linked — see that stage's comment.
#
# Build context is the REPO ROOT, not backend/ (docker-compose.yml: build.context:
# ".", build.dockerfile: "backend/Dockerfile") — the frontend-build stage below
# needs frontend/, which sits next to backend/, not inside it. Every COPY here
# is written relative to that root; see .dockerignore for what's excluded
# (dist/, node_modules/, .git/ — several GB that has no business in the
# build context).
#
# office2pdf (Apache-2.0, github.com/developer0hye/office2pdf) converts
# DOCX/XLSX/PPTX to PDF for inline preview (internal/convert). It ships as a
# single static binary — no LibreOffice/Chromium — so it is fetched, checksum-
# verified and copied straight into the final image rather than run as a
# separate service. Pinned to v0.7.0; bump the version AND the checksum
# together (from the release's musl asset) when upgrading.
FROM alpine:3.22 AS office2pdf
ARG OFFICE2PDF_VERSION=v0.7.0
ARG OFFICE2PDF_SHA256=7161cf86389e06ade6d595e05e0d7e737da3f9dfe5685adba241fd9f3c30a18b
RUN apk add --no-cache curl && \
    curl -fsSL -o /tmp/office2pdf.tar.gz \
      "https://github.com/developer0hye/office2pdf/releases/download/${OFFICE2PDF_VERSION}/office2pdf-${OFFICE2PDF_VERSION}-x86_64-unknown-linux-musl.tar.gz" && \
    echo "${OFFICE2PDF_SHA256}  /tmp/office2pdf.tar.gz" | sha256sum -c - && \
    tar xzf /tmp/office2pdf.tar.gz -C /tmp && \
    mv /tmp/office2pdf-${OFFICE2PDF_VERSION}-x86_64-unknown-linux-musl/office2pdf /office2pdf && \
    chmod +x /office2pdf

# Builds the web frontend (frontend/, an Angular SPA) so the Go binary can embed
# it (internal/webui, go:embed) — a single static binary that serves both the
# API and the UI, no separate frontend container needed at runtime. All front-end
# packages, Carbide NG included, come from the public npm registry.
FROM node:24-alpine AS frontend-build
WORKDIR /src
COPY frontend/ ./
RUN corepack enable && \
    pnpm install --frozen-lockfile && \
    pnpm build

# Tesseract (Apache-2.0)
# OCRs standalone scanned images AND, rasterized page-by-page via Poppler's
# pdftoppm below (GPL
# — accepted exception, pure subprocess use, see THIRD-PARTY-NOTICES.md at the
# repo root for the source-offer this obligates), a fully-scanned PDF with no
# text layer at all (internal/extract/ocr.go, pdf_ocr.go). Both are called as
# CLI subprocesses — same pattern as office2pdf above, no CGO/gosseract
# binding, no linking against Poppler either.
#
# Neither is a single static binary like office2pdf: Debian's tesseract-ocr
# and poppler-utils packages dynamically link against ~50 shared libraries
# combined (Tesseract/Leptonica/Poppler themselves, plus the full TLS/
# Kerberos/LDAP stack libarchive/libcurl pull in transitively — unused by us,
# but still linked at build time; the two tools' dependency sets overlap
# heavily). Collecting them here, computed fresh via ldd rather than
# hardcoded, lets the final image stay distroless (no shell, no package
# manager) instead of switching to a full Debian base just for this. The ldd
# loop is the complete transitive closure (ldd resolves recursively, same as
# the runtime linker would) except the dynamic linker itself, which has no
# "=>" in ldd's output and is copied separately. Language packs: German +
# English, per the OCR decision.
FROM debian:bookworm-slim AS tesseract
RUN apt-get update -qq && apt-get install -y --no-install-recommends \
      tesseract-ocr tesseract-ocr-deu tesseract-ocr-eng poppler-utils && \
    rm -rf /var/lib/apt/lists/*
RUN mkdir -p /out/usr/bin /out/lib64 && \
    cp /usr/bin/tesseract /usr/bin/pdftoppm /out/usr/bin/ && \
    for bin in /usr/bin/tesseract /usr/bin/pdftoppm; do \
      for lib in $(ldd "$bin" | awk '{print $3}' | grep '^/'); do \
        mkdir -p /out$(dirname "$lib") && cp "$lib" /out"$lib"; \
      done; \
    done && \
    cp /lib64/ld-linux-x86-64.so.2 /out/lib64/

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ .
# Overwrites internal/webui/dist's placeholder with the real built assets —
# see internal/webui/webui.go's doc comment for why the placeholder exists.
COPY --from=frontend-build /src/dist/knowledge/browser ./internal/webui/dist
# The commit the image is built from (tk-update and scripts/build-backend.sh pass it), served
# at GET /api/v1/version so a measurement can say which code it measured.
ARG KS_VERSION=unknown
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
      -ldflags "-X github.com/odinscode-dev/the-knowledge/internal/buildinfo.Version=${KS_VERSION}" \
      -o /out/knowledge-server ./cmd/knowledge-server

# base, not static: Tesseract above needs glibc + a dynamic linker. Still
# distroless — no shell, no package manager, same minimal attack surface,
# just not the zero-libc variant.
FROM gcr.io/distroless/base-debian12:nonroot
COPY --from=office2pdf /office2pdf /usr/local/bin/office2pdf
COPY --from=tesseract /out /
COPY --from=tesseract /usr/share/tesseract-ocr/5/tessdata /usr/share/tesseract-ocr/5/tessdata
COPY --from=build /out/knowledge-server /knowledge-server
EXPOSE 8080
ENTRYPOINT ["/knowledge-server"]
