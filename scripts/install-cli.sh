#!/usr/bin/env bash
# Verified installer for GeoHost CLI binaries (downloads from GitHub Releases and checks SHA-256).
set -euo pipefail

REPO="${GEOHOST_REPO:-N-aman/geohost}"
BIN="${GEOHOST_BIN:-geohost-cli}"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported arch: $ARCH" >&2; exit 1 ;;
esac

VER="${GEOHOST_VERSION:-$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | grep -oE '"tag_name":\s*"[^"]+"' | head -n1 | cut -d'"' -f4)}"
if [ -z "$VER" ]; then
  echo "Could not resolve latest release version for ${REPO}" >&2
  exit 1
fi

ASSET="${BIN}_${VER}_${OS}_${ARCH}"
BASE="https://github.com/${REPO}/releases/download/${VER}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

curl -fsSL "${BASE}/${ASSET}" -o "${TMP}/${ASSET}"
curl -fsSL "${BASE}/checksums.txt" -o "${TMP}/checksums.txt"
(cd "$TMP" && grep " ${ASSET}$" checksums.txt | sha256sum -c -)

chmod +x "${TMP}/${ASSET}"
install -m 0755 "${TMP}/${ASSET}" "${INSTALL_DIR}/${BIN}"
echo "Installed ${BIN} ${VER} -> ${INSTALL_DIR}/${BIN}"
