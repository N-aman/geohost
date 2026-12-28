# Runbook: Safe Disk Cleanup

> **WARNING:** Never run raw `docker container prune` without `--filter label!=geohost.project_id` — sleeping GeoHost containers live in Docker `Exited` state!

1. Check disk usage first:
   ```bash
   df -h /
   sudo du -sh /var/lib/docker /srv/geohost/* /var/log/journal 2>/dev/null
   ```
2. Safe cleanups (zero-risk):
   ```bash
   # Only prune non-GeoHost exited containers
   sudo docker container prune -f --filter until=24h --filter label!=geohost.project_id
   sudo docker image prune -f
   sudo docker builder prune -f --filter until=72h
   sudo journalctl --vacuum-time=14d
   ```
3. Or use **Admin → System Health → Docker Prune** (already protected with `label!=geohost.project_id`).
4. Leave Ollama/unrelated host services untouched unless explicitly requested.
