import React, { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import SandboxLaunchPanel from '../components/SandboxLaunchPanel'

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

export default function Docs() {
  const nav = useNavigate()
  const [templates, setTemplates] = useState([])
  const [deployingId, setDeployingId] = useState('')
  const [msg, setMsg] = useState('')

  useEffect(() => {
    fetch('/api/v1/templates')
      .then(r => (r.ok ? r.json() : { templates: [] }))
      .then(d => setTemplates(d.templates || []))
      .catch(() => {})
  }, [])

  const deployTemplate = async (tpl) => {
    setMsg('')
    setDeployingId(tpl.id)
    try {
      const sub = `${tpl.id}-${Math.random().toString(36).slice(2, 6)}`
      const r = await fetch('/api/v1/deploy/files', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ subdomain: sub, files: tpl.files }),
      })
      const data = await r.json().catch(() => ({}))
      if (r.status === 401) {
        nav('/login')
        return
      }
      if (!r.ok) {
        setMsg(data.error || 'Could not deploy template.')
        return
      }
      setMsg(`Deployed ${tpl.name} → ${data.url || sub}`)
      if (data.project_id) nav(`/projects/${data.project_id}`)
    } catch {
      setMsg('Network error deploying template.')
    } finally {
      setDeployingId('')
    }
  }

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
        <SandboxLaunchPanel />
        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>1. One-Click Starter Templates</h3>
          {msg && (
            <div className="inst-panel-inset" style={{ marginBottom: '10px', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
              {msg}
            </div>
          )}
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '10px' }}>
            {templates.map(s => (
              <div key={s.id} className="inst-panel-inset" style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                <strong style={{ fontSize: '13px' }}>{s.name}</strong>
                <span style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--accent-primary)' }}>{s.stack}</span>
                <span style={{ fontSize: '12px', color: 'var(--text-secondary)', lineHeight: 1.4 }}>{s.description}</span>
                <button
                  type="button"
                  className="btn-secondary"
                  disabled={deployingId === s.id}
                  onClick={() => deployTemplate(s)}
                  style={{ marginTop: 'auto' }}
                >
                  {deployingId === s.id ? 'Deploying...' : '1-Click Deploy →'}
                </button>
              </div>
            ))}
          </div>
        </div>

        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>2. CLI, GitHub Action &amp; MCP Server</h3>
          <pre style={codeStyle}>{`# Install GeoHost CLI (SemVer release channel + SHA-256 verification)
curl -fsSL https://raw.githubusercontent.com/N-aman/geohost/main/scripts/install-cli.sh | bash

# Deploy from GitHub Actions in 4 lines (action.yml)
- uses: N-aman/geohost@main
  with:
    token: \${{ secrets.GEOHOST_TOKEN }}
    subdomain: my-app

# Run GeoHost MCP server for Cursor / Claude Code / Antigravity
GEOHOST_TOKEN=gh_live_... geohost-mcp`}</pre>
        </div>

        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>3. Config-as-Code (<code>geohost.toml</code>)</h3>
          <p style={{ margin: '0 0 10px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
            Drop <code>geohost.toml</code> in your repo root or edit it live in <strong>Project → Settings</strong>. Changes hot-reload immediately with zero Nginx reload (<code>X-Accel-Redirect</code> for static sites, in-memory for dynamic containers).
          </p>
          <pre style={codeStyle}>{TOML_EXAMPLE}</pre>
        </div>

        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>4. Build-Time vs. Runtime Env Vars</h3>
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
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>5. Troubleshooting &amp; Verification</h3>
          <ul style={{ margin: 0, paddingLeft: '18px', fontSize: '12px', color: 'var(--text-secondary)', lineHeight: 1.7 }}>
            <li><strong>Container won&apos;t start / 502:</strong> Check <strong>Deployments → Auto-Heal Diagnose</strong> or ensure your app listens on <code>0.0.0.0:$PORT</code>.</li>
            <li><strong>Custom Domain pending:</strong> Point a DNS-only (grey-cloud) <code>A</code> record to <code>140.245.15.139</code> and add the TXT ownership record.</li>
            <li><strong>Signed Build Receipts &amp; SLSA v1.2:</strong> Verify any project at <code>GET /api/v1/receipt/&lt;subdomain&gt;</code>.</li>
            <li><strong>Exit Hatch:</strong> Download a portable <code>docker-compose.yml</code> + <code>Dockerfile</code> + <code>.env.example</code> bundle anytime from <strong>Project → Settings</strong>.</li>
          </ul>
        </div>

        <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
          <Link to="/upload" className="btn-primary">Deploy a Project →</Link>
          <Link to="/platform-status" className="btn-secondary">Live Platform Status</Link>
          <a href="https://github.com/N-aman/geohost/blob/main/openapi.yaml" className="btn-secondary" target="_blank" rel="noreferrer">OpenAPI 3.1 Spec</a>
          <a href="https://github.com/N-aman/geohost/blob/main/CHANGELOG.md" className="btn-secondary" target="_blank" rel="noreferrer">Changelog</a>
          <a href="https://github.com/N-aman/geohost/tree/main/docs/runbooks" className="btn-secondary" target="_blank" rel="noreferrer">Ops Runbooks</a>
        </div>
      </div>
    </div>
  )
}
