# Contributing to GeoHost

## Development Workflow

1. Fork or branch off `main`.
2. Keep changes minimal, focused, and free of unrequested visual/CSS redesigns.
3. Prefer **small, domain-named test files** matching the source file or feature (avoid catch-all bundles like `wave1_test.go`).
4. Run full verification before opening a PR:
   ```bash
   cd geohost-app && go vet ./... && go test -race -count=1 ./... && go build ./...
   cd geohost-frontend && npm ci && npm test -- --run && npm run build
   bash -n scripts/*.sh
   ```
5. Never commit `.env` files, keys (`*.key`, `*.pem`), SQLite databases (`*.db`), or secrets.

## Pull Request Checklist

- [ ] Tests cover new behavior and edge cases (overall Go statement coverage `>= 90%`).
- [ ] No swallowed errors or bare `exec.Command(...).Run()` calls without capturing stderr.
- [ ] All CI jobs pass green (`Go Test (Race), Vet & Build`, `Vitest & Vite`, `Shell Check`).
