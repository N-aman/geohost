# GeoHost Service Level Objectives & Status Commitment

> **Honest scope:** GeoHost currently runs on a single self-hosted Oracle Cloud ARM64 region with automated off-site encrypted Backblaze B2 backups. This document states realistic **targets (SLOs)**, not legally binding enterprise uptime credits.

## Availability Targets

| Component | Target Monthly Uptime | Monitoring |
| :--- | :---: | :--- |
| Static edge serving (`X-Accel-Redirect` / Nginx) | **99.9%** | `/api/v1/status` (30s refresh) |
| Control plane API & dashboard (`geohost.site`) | **99.5%** | Systemd + Discord alerting |
| Dynamic gVisor app containers (`runsc`) | **99.5%** | Per-project synthetic probe + crash-loop guard |
| Automated nightly backups → B2 | **100% daily** | Alert fires if latest backup > 30h old |

## Recovery Objectives
- **RTO (Control plane restore from B2 backup):** < 30 minutes
- **RPO (SQLite state):** ≤ 24 hours (nightly AES-256-GCM snapshot + replication)

## Live Status & History
- Live status page: https://geohost.site/platform-status
- Machine-readable feed: `GET /api/v1/status`
