#!/usr/bin/env bash
# trust-ca.sh — make this machine trust the local CA that scripts/install.sh
# exported to certs/knowledge-root-ca.crt, so browsers, curl and Node (MCP
# clients) accept https://<KS_HOSTNAMES> without warnings.
#
# Usage: ./scripts/trust-ca.sh [path/to/knowledge-root-ca.crt]
#
# Exit codes (an agent can act on them):
#   0  trusted and verified
#   2  needs root and no passwordless sudo — the exact command to run as root is printed
#   3  unsupported system — the certificate path and manual steps are printed
#   4  installed, but the verification request still failed
set -euo pipefail
cd "$(dirname "$0")/.."

ca=${1:-certs/knowledge-root-ca.crt}
if [ ! -s "$ca" ]; then
  echo "no CA certificate at $ca — run ./scripts/install.sh first" >&2
  exit 1
fi
ca=$(realpath "$ca")
name=knowledge-local-root-ca

env_get() { { grep -E "^$1=" .env 2>/dev/null || true; } | tail -1 | cut -d= -f2-; }
host=$(env_get KS_HOSTNAMES); host=${host:-localhost}; host=${host%%,*}; host=${host// /}
port=$(env_get KS_HTTPS_PORT); port=${port:-443}

# Run a command as root: directly, via passwordless sudo, or hand the command to a human.
as_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    sudo "$@"
  else
    echo "installing into the system store needs root and there is no passwordless sudo." >&2
    echo "Run, as root:   $PWD/scripts/trust-ca.sh" >&2
    echo "then run ./scripts/trust-ca.sh once more as the normal user (browser stores, verification)." >&2
    exit 2
  fi
}

url="https://${host}$([ "$port" = 443 ] || echo ":${port}")"
trusted() { curl -sf --resolve "${host}:${port}:127.0.0.1" "${url}/healthz" >/dev/null 2>&1; }

system=unsupported
if trusted; then
  echo "==> the system store already trusts the CA"
  system=$([ "$(uname -s)" = Darwin ] && echo macos || echo linux)
else
case "$(uname -s)" in
  Darwin)
    echo "==> macOS: adding the root to the System keychain"
    as_root security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain "$ca"
    system=macos
    ;;
  Linux)
    if command -v update-ca-certificates >/dev/null 2>&1; then
      echo "==> Debian/Ubuntu style: /usr/local/share/ca-certificates"
      as_root install -m 0644 "$ca" "/usr/local/share/ca-certificates/${name}.crt"
      as_root update-ca-certificates
      system=linux
    elif command -v trust >/dev/null 2>&1; then
      echo "==> p11-kit (Arch, Fedora, openSUSE): trust anchor"
      as_root trust anchor --store "$ca"
      system=linux
    elif command -v update-ca-trust >/dev/null 2>&1; then
      echo "==> RHEL style: update-ca-trust"
      as_root install -m 0644 "$ca" "/etc/pki/ca-trust/source/anchors/${name}.crt"
      as_root update-ca-trust
      system=linux
    fi
    ;;
esac
fi

if [ "$system" = unsupported ]; then
  echo "unsupported system. Certificate: $ca" >&2
  echo "Windows (PowerShell as administrator): certutil -addstore -f Root <path to the .crt>" >&2
  echo "Otherwise import it as a trusted root into the system certificate store." >&2
  exit 3
fi

# Chrome/Chromium and Firefox keep their own stores (NSS) on Linux and ignore the system
# store. Best effort, no root needed.
if [ "$system" = linux ] && command -v certutil >/dev/null 2>&1; then
  # Chromium-based browsers read ~/.pki/nssdb, which exists only after one of them created
  # it; create it so the import has a target.
  if [ "$(id -u)" -ne 0 ] && [ ! -d "$HOME/.pki/nssdb" ]; then
    mkdir -p "$HOME/.pki/nssdb" && certutil -N -d "sql:$HOME/.pki/nssdb" --empty-password
  fi
  nss_dbs=("$HOME/.pki/nssdb")
  for profile in "$HOME"/.mozilla/firefox/*.default* "$HOME"/snap/firefox/common/.mozilla/firefox/*.default*; do
    [ -d "$profile" ] && nss_dbs+=("$profile")
  done
  for db in "${nss_dbs[@]}"; do
    [ -d "$db" ] || continue
    certutil -d "sql:$db" -D -n "$name" >/dev/null 2>&1 || true
    if certutil -d "sql:$db" -A -t "C,," -n "$name" -i "$ca" 2>/dev/null; then
      echo "==> browser store updated: $db"
    fi
  done
elif [ "$system" = linux ]; then
  for browser in google-chrome chromium chromium-browser firefox; do
    if command -v "$browser" >/dev/null 2>&1; then
      echo "note: $browser keeps its own certificate store and will warn about the certificate." >&2
      echo "      Install certutil (package libnss3-tools or nss-tools) and run this script again." >&2
      break
    fi
  done
fi

echo "==> verifying: ${url}/healthz against the system store"
if trusted; then
  echo "==> trusted. curl and browsers on this machine accept the certificate."
else
  echo "the certificate is installed, but the request still failed — check: curl -v ${url}/healthz" >&2
  exit 4
fi

cat <<EOF

Node-based clients (Claude Code and other MCP clients) do not read the system
store. Start them with this variable set (add it to the shell profile or the
client's own environment settings):

  NODE_EXTRA_CA_CERTS=$ca
EOF
