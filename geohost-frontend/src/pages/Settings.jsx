import React, { useState, useEffect } from 'react'
import Toast from '../components/Toast'
import AccountSecurityPanel from '../components/AccountSecurityPanel'

export default function Settings() {
  const [gh, setGh] = useState({ configured: false, connected: false, username: '' })
  const [tokens, setTokens] = useState([])
  const [caps, setCaps] = useState(null)
  const [tokenName, setTokenName] = useState('')
  const [tokenScopes, setTokenScopes] = useState('deploy,read')
  const [expiresDays, setExpiresDays] = useState(90)
  const [newPlainToken, setNewPlainToken] = useState('')
  const [toast, setToast] = useState(null)

  const loadAll = () => {
    fetch('/api/v1/github/status', { credentials: 'include' }).then(r => r.ok ? r.json() : null).then(d => d && setGh(d))
    fetch('/api/v1/tokens', { credentials: 'include' }).then(r => r.ok ? r.json() : []).then(d => setTokens(Array.isArray(d) ? d : []))
    fetch('/api/v1/capabilities').then(r => r.ok ? r.json() : null).then(d => d && setCaps(d))
  }

  useEffect(loadAll, [])

  const disconnectGH = async () => {
    const res = await fetch('/api/v1/github/disconnect', { method: 'POST', credentials: 'include' })
    if (!res.ok) {
      setToast({ type: 'error', message: 'Failed disconnecting GitHub account.' })
      return
    }
    setToast({ type: 'success', message: 'GitHub account disconnected.' })
    loadAll()
  }

  const createToken = async (e) => {
    e.preventDefault()
    const res = await fetch('/api/v1/tokens', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ name: tokenName, scopes: tokenScopes, expires_in_days: Number(expiresDays) || 0 }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed creating token' })
    setNewPlainToken(data.token)
    setTokenName('')
    setToast({ type: 'success', message: 'API token created. Copy it now — it will not be shown again!' })
    loadAll()
  }

  const revokeToken = async (id) => {
    const res = await fetch(`/api/v1/tokens/${id}`, { method: 'DELETE', credentials: 'include' })
    if (!res.ok) {
      setToast({ type: 'error', message: 'Failed revoking API token.' })
      return
    }
    setToast({ type: 'success', message: 'API token revoked.' })
    loadAll()
  }

  return (
    <div className="inst-main" style={{ maxWidth: '900px' }}>
      {toast && <Toast type={toast.type} message={toast.message} onClose={() => setToast(null)} />}

      <section className="inst-masthead">
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)', letterSpacing: '0.06em', textTransform: 'uppercase', fontWeight: 600 }}>
          ACCOUNT // INTEGRATIONS &amp; SECURITY
        </span>
        <h1 className="inst-title" style={{ marginTop: '6px' }}>Settings, GitHub &amp; API Tokens</h1>
        <p className="inst-subtitle">Connect GitHub for continuous deployments, manage scoped CLI/CI tokens, and inspect live host capabilities.</p>
      </section>

      <div style={{ display: 'flex', flexDirection: 'column', gap: '18px' }}>
        {/* GitHub Connection */}
        <div className="inst-panel" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '12px' }}>
          <div>
            <h3 style={{ margin: '0 0 4px 0', fontSize: '15px' }}>GitHub Integration</h3>
            <div style={{ fontSize: '12px', color: 'var(--text-secondary)' }}>
              {gh.connected ? (
                <span style={{ color: 'var(--state-live)', fontFamily: 'var(--font-mono)' }}>● Connected as @{gh.username} (token AES-256-GCM encrypted)</span>
              ) : gh.configured ? (
                'Connect to browse private/public repos and auto-deploy on push.'
              ) : (
                'Server ready. Configure GITHUB_CLIENT_ID & GITHUB_CLIENT_SECRET in server environment to activate OAuth.'
              )}
            </div>
          </div>
          {gh.connected ? (
            <button onClick={disconnectGH} className="btn-danger">Disconnect</button>
          ) : (
            <a href="/auth/github?mode=connect" className="btn-primary">Connect GitHub →</a>
          )}
        </div>

        {/* Scoped API Tokens */}
        <div className="inst-panel">
          <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Scoped API Tokens (CLI &amp; CI/CD)</h3>
          <p style={{ margin: '0 0 14px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
            Tokens are stored strictly as SHA-256 hashes. Plaintext values are displayed exactly once on creation.
          </p>

          {newPlainToken && (
            <div style={{ background: 'var(--state-live-bg)', border: '1px solid var(--state-live-border)', padding: '12px', borderRadius: 'var(--radius-sm)', marginBottom: '14px', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '4px' }}>
                <span style={{ color: 'var(--state-live)', fontWeight: 600 }}>COPY YOUR NEW TOKEN NOW:</span>
                <button
                  type="button"
                  className="btn-secondary"
                  style={{ padding: '3px 8px', fontSize: '10px' }}
                  onClick={() => { navigator.clipboard?.writeText(newPlainToken); setToast({ type: 'success', message: 'Token copied to clipboard.' }) }}
                >
                  Copy
                </button>
              </div>
              <code style={{ wordBreak: 'break-all', color: 'var(--text-primary)' }}>{newPlainToken}</code>
            </div>
          )}

          <form onSubmit={createToken} style={{ display: 'grid', gridTemplateColumns: '1.5fr 1fr 0.9fr auto', gap: '8px', marginBottom: '16px' }}>
            <input className="form-input" placeholder="github-actions-prod" value={tokenName} onChange={e => setTokenName(e.target.value)} required />
            <select className="form-input" value={tokenScopes} onChange={e => setTokenScopes(e.target.value)}>
              <option value="deploy,read">deploy + read</option>
              <option value="read">read-only</option>
            </select>
            <input className="form-input" type="number" min="0" placeholder="Days (0=never)" value={expiresDays} onChange={e => setExpiresDays(e.target.value)} title="Expires in days (0 = never)" />
            <button type="submit" className="btn-primary">Create Token</button>
          </form>

          <div className="inst-table-container">
            <table className="inst-table">
              <thead><tr><th>Name</th><th>Prefix</th><th>Scopes</th><th>Last Used</th><th style={{ textAlign: 'right' }}>Action</th></tr></thead>
              <tbody>
                {tokens.length === 0 ? <tr><td colSpan={5} style={{ textAlign: 'center', color: 'var(--text-tertiary)' }}>No active API tokens.</td></tr> : tokens.map(t => (
                  <tr key={t.id}>
                    <td style={{ fontWeight: 600 }}>{t.name}</td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{t.token_prefix}…</td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{t.scopes}</td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>{t.last_used_at ? new Date(t.last_used_at).toLocaleString() : 'Never'}</td>
                    <td style={{ textAlign: 'right' }}><button onClick={() => revokeToken(t.id)} className="btn-danger">Revoke</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>

        {/* Host Capabilities */}
        {caps && (
          <div className="inst-panel">
            <h3 style={{ margin: '0 0 12px 0', fontSize: '15px' }}>Platform Runtime Capabilities</h3>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(170px, 1fr))', gap: '10px', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
              <div className="inst-panel-inset">Docker Engine<br /><strong style={{ color: caps.docker_available ? 'var(--state-live)' : 'var(--text-tertiary)' }}>{caps.docker_available ? 'ONLINE' : 'UNAVAILABLE'}</strong></div>
              <div className="inst-panel-inset">Sandbox Runtime<br /><strong>{caps.active_runtime || 'static-only'}</strong></div>
              <div className="inst-panel-inset">Git Cloner<br /><strong style={{ color: caps.git_available ? 'var(--state-live)' : 'var(--text-tertiary)' }}>{caps.git_available ? 'ONLINE' : 'UNAVAILABLE'}</strong></div>
              <div className="inst-panel-inset">ClamAV Daemon<br /><strong style={{ color: caps.clamav_available ? 'var(--state-live)' : 'var(--state-warning)' }}>{caps.clamav_available ? 'ONLINE' : 'AST FALLBACK'}</strong></div>
              <div className="inst-panel-inset">Container Cap<br /><strong>{caps.container_mem_mb}MB / {caps.container_cpus} CPU</strong></div>
              <div className="inst-panel-inset">Upload Cap<br /><strong>{caps.max_upload_mb} MB / {caps.max_projects} sites</strong></div>
            </div>
          </div>
        )}

        {/* CLI v4 Quick-Start */}
        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>GeoHost CLI v4.0 — Deploy, Secrets, Circuit Breakers &amp; Tunnels</h3>
          <pre style={{ background: '#0b0b0a', padding: '12px', borderRadius: 'var(--radius-sm)', fontFamily: 'var(--font-mono)', fontSize: '11px', overflowX: 'auto', margin: 0, lineHeight: 1.65 }}>{`export GEOHOST_TOKEN="gh_live_your_token"
geohost-cli deploy ./dist --subdomain my-app --type static
geohost-cli env set <project_id> API_KEY=secret_value
geohost-cli breaker status <project_id>
geohost-cli stack list <project_id>
geohost-cli tunnel 3000 --subdomain dev-preview`}</pre>
        </div>

        <AccountSecurityPanel onToast={setToast} />
      </div>
    </div>
  )
}
