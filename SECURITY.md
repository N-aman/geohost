# Security Policy

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities.

Email or open a private GitHub Security Advisory on `N-aman/geohost` with:
- Affected component/endpoint
- Steps to reproduce or proof-of-concept
- Expected vs actual security impact

We aim to acknowledge reports within **48 hours** and provide a remediation timeline within **7 days**.

## Security Architecture Highlights

- Multi-tenant dynamic apps run under **gVisor (`runsc`)** with `--cap-drop ALL`, `no-new-privileges`, non-root UID `10001`, memory/CPU/PID limits, and egress `iptables` + `ip6tables` rules.
- Secrets and backups are encrypted at rest with **AES-256-GCM** and automatically redacted from streamed logs.
- Git clones enforce SSRF and hook defenses; archives pass a 5-stage pre-flight scanner + ClamAV.
- API tokens are scoped (`read`, `deploy,read`) and hashed in SQLite.
- See `/.well-known/security.txt` for machine-readable contact metadata.
