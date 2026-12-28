# Changelog

All notable changes to GeoHost are documented here.

## Unreleased
- **Diagnostics & Reliability:** Protected sleeping GeoHost containers from `docker container prune` (`label!=geohost.project_id`); fixed singleflight wake failure fan-out; captured Docker stderr in `StartContainer`; added `openTTL` (30m) expiry, alert repeat backoff (`15m → 1h → 4h`), project/error detail, and `resolved` notifications.
- **UX & Hygiene:** Added `/docs` & `/platform-status` links to Navbar; added React `ErrorBoundary` with `/api/v1/client-errors` reporting; replaced native `confirm`/`window.prompt` dialogs with `ConfirmModal`; added inline env var editing & scope helper text; added `README.md`, `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`, `docs/sla.md`, and operational runbooks.

## 2026-12-28 (`01264bf`)
- Lifted Go `-race` statement coverage to **90.12%** (`9227 / 10239`) across all 18 packages.
- Fixed real production bugs in `upload/archive.go`, `db/platform.go`, and `runtime/tunnel.go`.

## 2026-12-28 (`6c248a2`)
- Added build-time vs runtime env var scoping (`build` / `runtime` / `both`).
- Added GitHub Actions CI (`.github/workflows/ci.yml`), `/docs`, and `/platform-status` pages.
