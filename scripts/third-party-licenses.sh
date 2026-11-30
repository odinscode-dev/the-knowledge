#!/usr/bin/env bash
# third-party-licenses.sh — write THIRD-PARTY-LICENSES.txt: the license text of every
# third-party Go module linked into the backend binaries and every production npm
# package bundled into the web interface, plus the notices that travel with Carbide
# (Apache-2.0 NOTICE, font licenses). MIT, BSD and Apache-2.0 require the copyright and
# license text to accompany every copy of the product, and the delivered images contain
# these libraries compiled in.
#
# Usage: ./scripts/third-party-licenses.sh [output file]   (default: THIRD-PARTY-LICENSES.txt)
# Needs: go, pnpm, jq and an installed frontend (pnpm --dir frontend install). Run by
# scripts/package.sh. Fails when a package has neither a license file nor a declared
# license, or when something outside the permissive families (MIT, ISC, BSD, Apache-2.0,
# 0BSD, BlueOak) turns up: that needs a decision, not a footnote.
set -euo pipefail
cd "$(dirname "$0")/.."
out=$(realpath -m "${1:-THIRD-PARTY-LICENSES.txt}")
: > "$out"

license_file() { # print the first license-like file in a directory, nothing when there is none
  local f
  f=$(find "$1" -maxdepth 1 -type f \( -iname 'licen[sc]e*' -o -iname 'copying*' \) | sort | head -1)
  [ -n "$f" ] || return 1
  cat "$f"
}

section() { printf '\n\n================================================================================\n%s\n================================================================================\n\n' "$1" >> "$out"; }

printf 'Third-party licenses of The Knowledge\n\nThe backend binaries and the web interface contain the libraries listed below.\nEach is used under the license shown with it. Components that run as separate programs\nare listed in THIRD-PARTY-NOTICES.md.\n' >> "$out"

# --- Go modules linked into the two binaries (test-only modules are not part of the build)
section "Go modules (backend)"
(cd backend && go list -deps -f '{{if and .Module (not .Module.Main) (not .Standard)}}{{.Module.Path}}	{{.Module.Version}}	{{.Module.Dir}}{{end}}' ./cmd/knowledge-server ./cmd/ks-backup) | sort -u |
while IFS=$'\t' read -r path version dir; do
  printf '%s %s\n\n' "$path" "$version" >> "$out"
  if ! license_file "$dir" >> "$out"; then
    echo "no license file for Go module $path $version in $dir" >&2
    exit 1
  fi
  printf '\n--------------------------------------------------------------------------------\n\n' >> "$out"
done

# --- npm packages in the production tree of the frontend
section "npm packages (web interface)"
json=$(cd frontend && pnpm licenses list --prod --json)  # from inside frontend/, so its pinned pnpm applies
bad=$(jq -r 'to_entries[] | select(.key | test("^(MIT|ISC|0BSD|BSD-[23]-Clause|Apache-2\\.0|BlueOak-1\\.0\\.0|MIT AND ISC|Apache-2\\.0 AND MIT|Apache-2\\.0 AND OFL-1\\.1)$") | not) | .key as $l | .value[] | "\($l)\t\(.name)"' <<<"$json")
if [ -n "$bad" ]; then
  echo "npm packages outside the permissive licenses (decide before shipping):" >&2
  echo "$bad" >&2
  exit 1
fi
jq -r 'to_entries[] | .key as $l | .value[] | .name as $n | .versions[0] as $v | .paths[0] as $p | [$n, $v, $l, $p] | @tsv' <<<"$json" | sort -u |
while IFS=$'\t' read -r name version lic dir; do
  printf '%s %s (%s)\n\n' "$name" "$version" "$lic" >> "$out"
  if ! license_file "$dir" >> "$out"; then
    # No license at the package root: bundled sub-libraries (victory-vendor ships d3) carry their own.
    nested=$(find "$dir" -mindepth 2 -maxdepth 3 -type f \( -iname 'licen[sc]e*' -o -iname 'copying*' \) | sort)
    if [ -n "$nested" ]; then
      while IFS= read -r f; do printf -- '--- %s ---\n\n' "${f#"$dir"/}" >> "$out"; cat "$f" >> "$out"; printf '\n' >> "$out"; done <<<"$nested"
    else
      printf 'No license file in the package; license declared in its package.json: %s\n' "$lic" >> "$out"
    fi
  fi
  printf '\n--------------------------------------------------------------------------------\n\n' >> "$out"
done

# --- What travels with Carbide itself (our own, Apache-2.0, plus the notices it must carry)
section "Carbide: notices and font licenses"
token_dir=$(jq -r '[.[][] | select(.name == "@odinscode/carbide-ng-token")][0].paths[0]' <<<"$json")
[ -d "$token_dir" ] || { echo "@odinscode/carbide-ng-token not found in the production tree" >&2; exit 1; }
for f in NOTICE fonts/OFL.txt fonts/OFL-JetBrainsMono.txt; do
  [ -s "$token_dir/$f" ] || { echo "missing $f in @odinscode/carbide-ng-token" >&2; exit 1; }
  printf '%s\n\n' "--- $f ---" >> "$out"
  cat "$token_dir/$f" >> "$out"
  printf '\n\n' >> "$out"
done

echo "==> $(grep -c '^--------------------------------------------------------------------------------$' "$out") license texts written to $out ($(wc -c < "$out") bytes)" >&2
