import React from 'react'
import { Link } from 'react-router-dom'

const TOML_EXAMPLE = `[build]
install = "npm ci"
command = "npm run build"
output_dir = "dist"

[runtime]
start = "node server.js"
port = 3000

[[redirects]]
from = "/old/*"
to = "/new/:splat"
status = 301

[[headers]]
path = "/api/*"
Cache-Control = "no-store"

[[crons]]
schedule = "0 * * * *"
path = "/api/cron"
method = "POST"`

const STARTERS = [
  { name: 'Static HTML / CSS / JS', desc: 'Zero build step — drag-and-drop folder or .zip served straight by Nginx sendfile().', path: '/upload' },
  { name: 'Vite / React / Astro', desc: 'Auto-detected SPA with optional fallback routing and hashed immutable asset caching.', path: '/upload' },
  { name: 'Next.js (SSR & Static Export)', desc: 'Runs inside isolated gVisor (runsc) container with namespaced BuildKit caching.', path: '/upload' },
  { name: 'Python (FastAPI / Flask)', desc: 'Auto-generates non-root UID 10001 Dockerfile from requirements.txt.', path: '/upload' },
  { name: 'Go HTTP Server', desc: 'Multi-stage static binary build onto Alpine 3.20 running as non-root.', path: '/upload' },
]

export default function Docs() {
  const codeStyle = {
    background: '#0b0b0a',
    padding: '12px',
    borderRadius: 'var(--radius-sm)',
    border: '1px solid var(--border-subtle)',
    fontFamily: 'var(--font-mono)',
    fontSize: '11px',
    overflowX: 'auto',
    margin: 0,
  }

  return (
    <div className="inst-main" style={{ maxWidth: '960px' }}>
      <section className="inst-masthead">
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)', letterSpacing: '0.06em', textTransform: 'uppercase', fontWeight: 600 }}>
          DOCUMENTATION // QUICKSTART &amp; REFERENCE
        </span>
        <h1 className="inst-title" style={{ marginTop: '6px' }}>Deploy in 60 Seconds on GeoHost</h1>
        <p className="inst-subtitle">
          Zero lock-in hosting with gVisor multi-tenant isolation, hard spend/egress circuit breakers, instant <code>geohost.toml</code> routing, and Ed25519 signed build receipts.
        </p>
      </section>

      <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>1. Starter Templates</h3>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))', gap: '10px' }}>
            {STARTERS.map(s => (
              <div key={s.name} className="inst-panel-inset" style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                <strong style={{ fontSize: '13px' }}>{s.name}</strong>
                <span style={{ fontSize: '12px', color: 'var(--text-secondary)', lineHeight: 1.4 }}>{s.desc}</span>
                <Link to={s.path} style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)' }}>
                  Deploy now →
                </Link>
              </div>
            ))}
          </div>
        </div>

        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>2. Config-as-Code (<code>geohost.toml</code>)</h3>
          <p style={{ margin: '0 0 10px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
            Drop <code>geohost.toml</code> in your repo root or edit it live in <strong>Project → Settings</strong>. Changes hot-reload immediately with zero Nginx reload (<code>X-Accel-Redirect</code> for static sites, in-memory for dynamic containers).
          </p>
          <pre style={codeStyle}>{TOML_EXAMPLE}</pre>
        </div>

        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>3. Build-Time vs. Runtime Env Vars</h3>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '10px', fontSize: '12px' }}>
            <div className="inst-panel-inset">
              <strong>build</strong>
              <p style={{ margin: '4px 0 0 0', color: 'var(--text-secondary)' }}>Injected during static/frontend builds (e.g., <code>NEXT_PUBLIC_*</code>, <code>VITE_*</code>). Not needed inside live server memory.</p>
            </div>
            <div className="inst-panel-inset">
              <strong>runtime</strong>
              <p style={{ margin: '4px 0 0 0', color: 'var(--text-secondary)' }}>Injected strictly into the live container at startup (e.g., <code>DATABASE_URL</code>, <code>STRIPE_SECRET_KEY</code>). Kept out of build layers.</p>
            </div>
            <div className="inst-panel-inset">
              <strong>both</strong>
              <p style={{ margin: '4px 0 0 0', color: 'var(--text-secondary)' }}>Default for backward compatibility. All scopes are AES-256-GCM encrypted at rest and redacted from streamed logs.</p>
            </div>
          </div>
        </div>

        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>4. Custom Domain DNS Setup</h3>
          <p style={{ margin: '0 0 8px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
            Point a DNS-only (grey-cloud) <code>A</code> record to <code>140.245.15.139</code> and add the TXT ownership record shown in <strong>Project → Custom Domains</strong>. Caddy automatically provisions &amp; renews TLS via Let&apos;s Encrypt.
          </p>
        </div>

        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>5. API Tokens, Security &amp; Exit Hatch</h3>
          <ul style={{ margin: 0, paddingLeft: '18px', fontSize: '12px', color: 'var(--text-secondary)', lineHeight: 1.7 }}>
            <li><strong>Scoped API Tokens:</strong> Create <code>read</code> or <code>deploy,read</code> tokens in <Link to="/settings">Settings</Link>. Read-only tokens are strictly blocked from mutations, env edits, shell/PTY, and captures.</li>
            <li><strong>Idempotent Deploys:</strong> Pass <code>Idempotency-Key</code> header on <code>POST /api/v1/deploy/*</code> so network retries never create duplicate builds.</li>
            <li><strong>Hard Circuit Breakers:</strong> Cap RPM and egress MB in <strong>Systems &amp; Stack</strong> to stop runaway traffic spikes deterministically at the proxy.</li>
            <li><strong>Zero Lock-In Exit Hatch:</strong> Download a portable <code>docker-compose.yml</code> + <code>Dockerfile</code> + <code>.env.example</code> bundle anytime from <strong>Project → Settings</strong>.</li>
            <li><strong>Signed Build Receipts:</strong> Verify any project&apos;s Ed25519 receipt at <code>GET /api/v1/receipt/&lt;subdomain&gt;</code>.</li>
          </ul>
        </div>

        <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
          <Link to="/upload" className="btn-primary">Deploy a Project →</Link>
          <Link to="/platform-status" className="btn-secondary">Live Platform Status</Link>
          <a href="https://github.com/N-aman/geohost/blob/main/openapi.yaml" className="btn-secondary" target="_blank" rel="noreferrer">OpenAPI 3.1 Spec</a>
          <a href="https://github.com/N-aman/geohost/tree/main/docs/runbooks" className="btn-secondary" target="_blank" rel="noreferrer">Ops Runbooks</a>
        </div>
      </div>
    </div>
  )
}
