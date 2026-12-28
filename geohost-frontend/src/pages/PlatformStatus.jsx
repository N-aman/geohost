import React, { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'

export default function PlatformStatus() {
  const [data, setData] = useState(null)
  const [err, setErr] = useState('')

  const load = () => {
    setErr('')
    fetch('/api/v1/status')
      .then(r => {
        if (!r.ok) throw new Error('Unable to reach status endpoint')
        return r.json()
      })
      .then(setData)
      .catch(e => setErr(e.message))
  }

  useEffect(() => {
    load()
    const t = setInterval(load, 30000)
    return () => clearInterval(t)
  }, [])

  return (
    <div className="inst-main" style={{ maxWidth: '820px' }}>
      <section className="inst-masthead">
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)', letterSpacing: '0.06em', textTransform: 'uppercase', fontWeight: 600 }}>
          STATUS // LIVE PLATFORM AVAILABILITY
        </span>
        <h1 className="inst-title" style={{ marginTop: '6px' }}>GeoHost Platform Status</h1>
        <p className="inst-subtitle">Real-time control plane, runtime sandbox, and edge health (refreshes every 30s).</p>
      </section>

      {err && (
        <div className="inst-panel" style={{ borderColor: 'var(--state-danger-border)', color: 'var(--state-danger)', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
          ● DEGRADED — {err}
        </div>
      )}

      {data && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="inst-panel" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '12px' }}>
            <div>
              <strong style={{ color: data.status === 'operational' ? 'var(--state-live)' : 'var(--state-warning)', fontFamily: 'var(--font-mono)', fontSize: '14px' }}>
                ● {data.status === 'operational' ? 'ALL SYSTEMS OPERATIONAL' : 'PARTIAL DEGRADATION'}
              </strong>
              <div style={{ fontSize: '11px', color: 'var(--text-tertiary)', fontFamily: 'var(--font-mono)', marginTop: '4px' }}>
                v{data.version} · Uptime {Math.floor((data.uptime_seconds || 0) / 60)}m · Updated {new Date(data.checked_at).toLocaleTimeString()}
              </div>
            </div>
            <button type="button" className="btn-secondary" onClick={load}>Refresh</button>
          </div>

          <div className="inst-panel" style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
            {Object.entries(data.components || {}).map(([name, state]) => (
              <div key={name} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                <span>{name}</span>
                <strong style={{ color: state === 'operational' ? 'var(--state-live)' : 'var(--state-warning)' }}>● {state}</strong>
              </div>
            ))}
          </div>

          <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
            <Link to="/docs" className="btn-secondary">Documentation</Link>
            <Link to="/status" className="btn-secondary">Check a Specific Site</Link>
            <a href="/api/v1/status" className="btn-secondary" target="_blank" rel="noreferrer">JSON Feed</a>
            <a href="https://github.com/N-aman/geohost/blob/main/docs/sla.md" className="btn-secondary" target="_blank" rel="noreferrer">SLO / SLA Targets</a>
          </div>
        </div>
      )}
    </div>
  )
}
