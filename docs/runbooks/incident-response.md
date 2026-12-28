# Runbook: Incident Response

1. **Check live status & host health:**
   ```bash
   curl -sS https://geohost.site/api/v1/status | jq .
   sudo systemctl status geohost nginx caddy cloudflared clamav-daemon --no-pager
   free -h && df -h /
   ```
2. **Inspect recent alerts & logs:**
   ```bash
   sudo journalctl -u geohost --since "30 minutes ago" --no-pager | tail -n 100
   sudo docker ps -a
   ```
3. **Check for DB-vs-Docker drift** (e.g., deleted sleeping containers):
   ```bash
   sudo sqlite3 /srv/geohost/data/geohost.db \
     "SELECT id, subdomain, runtime_status, runtime_container_id, storage_path FROM projects WHERE project_type='dynamic';"
   ```
4. **Rollback `geohost` binary if a recent deploy broke control plane:**
   ```bash
   cp /srv/geohost/bin/geohost.prev /srv/geohost/bin/geohost
   sudo systemctl restart geohost
   ```
5. **Rollback frontend if needed:** swap `/srv/geohost/frontend` ↔ `/srv/geohost/frontend.prev`.
6. **Verify recovery:** re-run `scripts/e2e-smoke.sh` and confirm Discord emits a `(cleared)` / `resolved` alert.
