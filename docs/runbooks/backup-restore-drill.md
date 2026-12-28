# Runbook: Encrypted Backup Restore Drill

Backups are created nightly, compressed, encrypted with **AES-256-GCM**, and replicated to Backblaze B2 (`geohost-backups`).

## Monthly Restore Verification Drill
1. List latest backup locally or from B2:
   ```bash
   ls -lht /srv/geohost/backups/ | head -n 10
   ```
2. Decrypt into a **temporary** path (never overwrite the live DB during a drill!):
   ```bash
   # Use geohost-replicate / Admin Backup download + decrypt helper
   gunzip -c /tmp/geohost-drill.db.gz > /tmp/geohost-drill.db
   sqlite3 /tmp/geohost-drill.db "PRAGMA integrity_check;"
   sqlite3 /tmp/geohost-drill.db "SELECT COUNT(*) FROM projects; SELECT COUNT(*) FROM users;"
   rm -f /tmp/geohost-drill.db /tmp/geohost-drill.db.gz
   ```
3. Confirm `integrity_check` outputs `ok`.

## Disaster Recovery (Full Restore)
1. Stop `geohost`: `sudo systemctl stop geohost`.
2. Copy live DB aside: `cp /srv/geohost/data/geohost.db /srv/geohost/data/geohost.db.bak`.
3. Place verified restored DB at `/srv/geohost/data/geohost.db` (owned by `ubuntu:ubuntu`, mode `0600`).
4. Remove stale `-wal` / `-shm` files before restart.
5. Start `geohost`: `sudo systemctl start geohost` and run `scripts/e2e-smoke.sh`.
