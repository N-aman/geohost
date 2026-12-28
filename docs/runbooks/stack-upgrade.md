# Runbook: Upgrading Go, Nginx, Caddy & Docker

1. Always take a fresh SQLite backup before upgrading any runtime component.
2. **GeoHost binary:**
   - Build to `/srv/geohost/bin/geohost.new` first (`go vet ./... && go test -race ... && go build`).
   - Keep rollback copy: `cp /srv/geohost/bin/geohost /srv/geohost/bin/geohost.prev`.
   - Swap atomically: `mv /srv/geohost/bin/geohost.new /srv/geohost/bin/geohost && sudo systemctl restart geohost`.
3. **Nginx / Caddy:**
   - Always test syntax before reloading: `sudo nginx -t && sudo systemctl reload nginx` and `sudo caddy validate --config /etc/caddy/Caddyfile.custom-domains`.
4. **Docker / gVisor (`runsc`):**
   - Check active runtime post-upgrade: `sudo docker info | grep -i runsc`.
   - Confirm `geohost` logs `docker=true runtime=runsc` on boot.
5. Run `scripts/e2e-smoke.sh` after every upgrade.
