#!/usr/bin/env bash
# Verifies the latest local SQLite backup archive passes gzip + PRAGMA integrity_check.
# Sends optional Discord/webhook failure alert if GEOHOST_ALERT_WEBHOOK_URL is set.
set -euo pipefail

BACKUP_DIR="${GEOHOST_BACKUP_DIR:-/srv/geohost/backups}"
LATEST="$(ls -t "${BACKUP_DIR}"/geohost-*.db.gz 2>/dev/null | head -n1 || true)"

alert_fail() {
  local msg="$1"
  echo "RESTORE DRILL FAILED: $msg" >&2
  if [ -n "${GEOHOST_ALERT_WEBHOOK_URL:-}" ]; then
    curl -fsS -X POST -H "Content-Type: application/json" \
      -d "{\"content\":\"[GeoHost CRITICAL] Backup restore drill failed — ${msg}\"}" \
      "$GEOHOST_ALERT_WEBHOOK_URL" >/dev/null || true
  fi
  exit 1
}

[ -n "$LATEST" ] || alert_fail "no geohost-*.db.gz found in ${BACKUP_DIR}"

TMP="$(mktemp --suffix=.db)"
trap 'rm -f "$TMP"' EXIT
gunzip -c "$LATEST" > "$TMP" || alert_fail "gunzip failed on ${LATEST}"
CHECK="$(sqlite3 "$TMP" 'PRAGMA integrity_check;')" || alert_fail "sqlite3 integrity_check errored"
[ "$CHECK" = "ok" ] || alert_fail "integrity_check returned: ${CHECK}"

echo "RESTORE DRILL OK: ${LATEST} (integrity_check=ok)"
