#!/usr/bin/env bash
# Atomic geohost binary deploy with post-deploy E2E smoke check and automatic rollback.
set -euo pipefail

BIN_DIR="${GEOHOST_BIN_DIR:-/srv/geohost/bin}"
NEW_BIN="${1:-${BIN_DIR}/geohost.new}"
CUR_BIN="${BIN_DIR}/geohost"
PREV_BIN="${BIN_DIR}/geohost.prev"
SMOKE_SCRIPT="${SMOKE_SCRIPT:-$(dirname "$0")/e2e-smoke.sh}"

if [ ! -x "$NEW_BIN" ]; then
  echo "New binary not executable: $NEW_BIN" >&2
  exit 1
fi

cp "$CUR_BIN" "$PREV_BIN"
mv "$NEW_BIN" "$CUR_BIN"
sudo systemctl restart geohost
sleep 3

if ! sudo systemctl is-active --quiet geohost || ! bash "$SMOKE_SCRIPT"; then
  echo "POST-DEPLOY SMOKE FAILED — rolling back to $PREV_BIN" >&2
  cp "$PREV_BIN" "$CUR_BIN"
  sudo systemctl restart geohost
  exit 1
fi

echo "Deploy verified healthy."
