#!/usr/bin/env bash
# seed-onboarding-doc.sh — uploads the shipped default onboarding document
# (backend/onboarding/agent-guide.md, "Agent Guide") as a public document. The
# MCP initialize instructions (backend/internal/mcp/mcp.go) send every
# connecting agent looking for a document with exactly this title — without
# it existing, that guidance leads nowhere. Run once per new deployment, as
# an admin or supervisor.
#
# Usage: KS_PAT=<admin/supervisor PAT> ./scripts/seed-onboarding-doc.sh [base-url]
set -euo pipefail
cd "$(dirname "$0")/.."

: "${KS_PAT:?set KS_PAT to an admin or supervisor PAT (create one in the frontend under Account -> Tokens)}"
base_url="${1:-http://localhost:8080}"
doc="backend/onboarding/agent-guide.md"

if [ ! -f "$doc" ]; then
  echo "missing $doc" >&2
  exit 1
fi

tmp_body=$(mktemp)
trap 'rm -f "$tmp_body"' EXIT

echo "==> uploading $doc to $base_url/api/v1/documents"
status=$(curl -s -o "$tmp_body" -w '%{http_code}' -X POST "$base_url/api/v1/documents" \
  -H "Authorization: Bearer $KS_PAT" \
  -F "title=Agent Guide" \
  -F "file=@$doc;type=text/markdown")

if [ "$status" != "201" ]; then
  echo "failed (HTTP $status):" >&2
  cat "$tmp_body" >&2
  echo >&2
  exit 1
fi

cat "$tmp_body"
echo
echo "==> done — a connecting agent's search_knowledge(\"Agent Guide\") finds it now"
