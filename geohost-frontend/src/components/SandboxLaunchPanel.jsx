import React, { useState } from 'react'

const SAMPLE_HTML = `<!doctype html><html><body style="font-family:system-ui;background:#0f1110;color:#f3f4f6;padding:3rem;text-align:center"><h1>Live in 10 seconds!</h1><p>Zero-signup ephemeral GeoHost sandbox (2h TTL).</p></body></html>`

export default function SandboxLaunchPanel() {
  const [html, setHtml] = useState(SAMPLE_HTML)
  const [res, setRes] = useState(null)
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)

  const launch = async () => {
    setBusy(true)
    setMsg('')
    try {
      const r = await fetch('/api/v1/sandbox', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ html }),
      })
      const d = await r.json().catch(() => ({}))
      if (!r.ok) setMsg(d.error || 'Could not launch sandbox.')
      else setRes(d)
    } catch {
      setMsg('Network error launching sandbox.')
    } finally {
      setBusy(false)
    }
  }

  const claim = async () => {
    if (!res?.claim_token) return
    const r = await fetch('/api/v1/sandbox/claim', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ claim_token: res.claim_token }),
    })
    const d = await r.json().catch(() => ({}))
    if (r.status === 401) setMsg('Sign in first, then click Claim & Keep Live.')
    else if (!r.ok) setMsg(d.error || 'Could not claim sandbox.')
    else setMsg(`Claimed ${d.subdomain} into your account permanently!`)
  }

  return (
    <div className="inst-panel">
      <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Zero-Signup 10-Second Live Sandbox</h3>
      <p style={{ margin: '0 0 10px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
        Test GeoHost immediately with no account required. HTML is safety-scanned and deployed to an ephemeral 2-hour live URL that you can claim anytime.
      </p>
      <textarea
        className="form-input"
        rows={4}
        value={html}
        onChange={e => setHtml(e.target.value)}
        style={{ width: '100%', fontFamily: 'var(--font-mono)', fontSize: '11px', marginBottom: '8px' }}
      />
      <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
        <button type="button" className="btn-primary" onClick={launch} disabled={busy || !html.trim()}>
          {busy ? 'Launching...' : 'Launch 2h Live Sandbox →'}
        </button>
        {res?.claim_token && (
          <button type="button" className="btn-secondary" onClick={claim}>Claim &amp; Keep Live</button>
        )}
      </div>
      {msg && <div style={{ marginTop: '8px', fontSize: '12px', fontFamily: 'var(--font-mono)', color: 'var(--state-warning)' }}>{msg}</div>}
      {res?.url && (
        <div className="inst-panel-inset" style={{ marginTop: '10px', fontSize: '12px', fontFamily: 'var(--font-mono)' }}>
          LIVE: <a href={res.url} target="_blank" rel="noreferrer" style={{ color: 'var(--state-live)' }}>{res.url}</a>
          <div style={{ color: 'var(--text-tertiary)', marginTop: '4px' }}>Expires {new Date(res.expires_at).toLocaleString()}</div>
        </div>
      )}
    </div>
  )
}
