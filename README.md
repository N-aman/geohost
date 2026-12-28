# GeoHost

Self-hosted, zero-lock-in PaaS for static and dynamic web applications with **gVisor (`runsc`) multi-tenant isolation**, hard RPM/egress circuit breakers, `geohost.toml` config-as-code, encrypted env vars (`build` / `runtime` / `both`), Postgres/Redis sidecars with PR database branches, zero-cookie bot/AI-crawler analytics, Ed25519 signed build receipts, and AES-256-GCM off-site backups.

Live instance: **https://geohost.site** · Docs: **https://geohost.site/docs** · Status: **https://geohost.site/platform-status**

## Architecture

| Component | Stack |
| :--- | :--- |
| Control plane & dynamic edge proxy | Go 1.23 (`geohost-app/cmd/server`) |
| Database | SQLite (WAL mode, encrypted secrets via AES-256-GCM) |
| Tenant runtime isolation | Docker + gVisor (`runsc`), non-root UID `10001`, `--cap-drop ALL`, egress `iptables`/`ip6tables` |
| Security scanning | 5-stage pre-flight pipeline + ClamAV (`clamd`) |
| Frontend | React 19 + Vite (`geohost-frontend`) |
| Edge TLS & routing | Nginx (`sendfile` + `X-Accel-Redirect`), Caddy (on-demand TLS for custom domains), Cloudflare Tunnel |
| CLI tools | `geohost-cli`, `geohost-agent`, `geohost-replicate` |

## Quick Start (Local)

```bash
# Backend
cd geohost-app
go test -race ./...
go build ./...

# Frontend
cd geohost-frontend
npm ci
npm test -- --run
npm run build
```

See [docs/runbooks/](docs/runbooks/) for operations, [docs/sla.md](docs/sla.md) for availability targets, and [SECURITY.md](SECURITY.md) for vulnerability reporting.

## License

MIT — see [LICENSE](LICENSE).
