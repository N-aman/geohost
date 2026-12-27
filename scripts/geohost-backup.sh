#!/usr/bin/env bash
# GeoHost WAL-safe SQLite backup with mandatory PRAGMA integrity_check & SHA-256 verification.
set -euo pipefail

BACKUP_DIR="/srv/geohost/backups"
SRC_DB="/srv/geohost/data/geohost.db"
RETENTION_DAYS="${GEOHOST_BACKUP_RETENTION_DAYS:-14}"

mkdir -p "${BACKUP_DIR}"
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
OUT="${BACKUP_DIR}/geohost-${STAMP}.db"

sqlite3 "${SRC_DB}" ".backup '${OUT}'"
chmod 600 "${OUT}"

CHECK=$(sqlite3 "${OUT}" "PRAGMA integrity_check;" | head -n 1 | tr -d '[:space:]')
if [[ "${CHECK}" != "ok" ]]; then
  echo "ERROR: SQLite integrity_check failed for ${OUT}: ${CHECK}" >&2
  rm -f "${OUT}"
  exit 1
fi

gzip -f "${OUT}"
sha256sum "${OUT}.gz" > "${OUT}.gz.sha256"
chmod 600 "${OUT}.gz" "${OUT}.gz.sha256"

find "${BACKUP_DIR}" -name 'geohost-*.db.gz' -mtime +"${RETENTION_DAYS}" -delete
find "${BACKUP_DIR}" -name 'geohost-*.db.gz.sha256' -mtime +"${RETENTION_DAYS}" -delete

echo "Backup verified OK (integrity_check=ok): ${OUT}.gz ($(du -h "${OUT}.gz" | cut -f1))"
