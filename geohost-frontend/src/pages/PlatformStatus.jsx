import React, { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'

export default function PlatformStatus() {
  const [data, setData] = useState(null)
  const [days, setDays] = useState(90)
  const [err, setErr] = useState('')

  const load = (windowDays = days) => {
    setErr('')
    fetch(`/api/v1/status?days=${windowDays}`)
      .then(r => {
        if (!r.ok) throw new Error('Unable to reach status endpoint')
        return r.json()
      })
      .then(setData)
      .catch(e => setErr(e.message))
  }

  useEffect(() => {
    load(days)
    const t = setInterval(() => load(days), 30000)
    return () => clearInterval(t)
  }, [days])

  const daily = data?.daily_uptime || []
  const incidents = data?.incidents || []
  const overallUptime = daily.length
    ? (daily.reduce((s, d) => s + (d.uptime_pct || 0), 0) / daily.length).toFixed(2)
    : null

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
            <button type="button" className="btn-secondary" onClick={() => load(days)}>Refresh</button>
          </div>

          <div className="inst-panel" style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
            {Object.entries(data.components || {}).map(([name, state]) => (
              <div key={name} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                <span>{name}</span>
                <strong style={{ color: state === 'operational' ? 'var(--state-live)' : 'var(--state-warning)' }}>● {state}</strong>
              </div>
            ))}
          </div>

          <div className="inst-panel">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px', marginBottom: '10px' }}>
              <strong style={{ fontSize: '13px', fontFamily: 'var(--font-mono)' }}>
                {days}-DAY UPTIME HISTORY {overallUptime ? `· ${overallUptime}%` : ''}
              </strong>
              <div style={{ display: 'flex', gap: '6px' }}>
                {[30, 90].map(w => (
                  <button key={w} type="button" className={days === w ? 'btn-primary' : 'btn-secondary'} onClick={() => setDays(w)}>
                    {w}d
                  </button>
                ))}
              </div>
            </div>
            {daily.length === 0 ? (
              <div style={{ fontSize: '12px', color: 'var(--text-tertiary)', fontFamily: 'var(--font-mono)' }}>
                Collecting 5-minute health samples — daily bars populate automatically.
              </div>
            ) : (
              <div style={{ display: 'flex', gap: '2px', alignItems: 'flex-end', height: '28px' }} aria-label={`${days}-day uptime bars`}>
                {daily.map(d => (
                  <div
                    key={d.date}
                    title={`${d.date}: ${d.uptime_pct.toFixed(1)}% (${d.ok}/${d.total} checks OK)`}
                    style={{
                      flex: 1,
                      minWidth: '3px',
                      height: '100%',
                      borderRadius: '2px',
                      background: d.degraded === 0 ? 'var(--state-live)' : d.uptime_pct >= 95 ? 'var(--state-warning)' : 'var(--state-danger)',
                    }}
                  />
                ))}
              </div>
            )}
          </div>

          <div className="inst-panel">
            <strong style={{ fontSize: '13px', fontFamily: 'var(--font-mono)', display: 'block', marginBottom: '8px' }}>
              INCIDENTS &amp; MAINTENANCE LOG
            </strong>
            {incidents.length === 0 ? (
              <div style={{ fontSize: '12px', color: 'var(--text-secondary)', fontFamily: 'var(--font-mono)' }}>
                No incidents reported.
              </div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                {incidents.map(inc => (
                  <div key={inc.id} className="inst-panel-inset">
                    <div style={{ display: 'flex', justifyContent: 'space-between', gap: '8px', fontSize: '12px', fontFamily: 'var(--font-mono)' }}>
                      <strong>{inc.title}</strong>
                      <span style={{ color: inc.status === 'resolved' ? 'var(--state-live)' : 'var(--state-warning)' }}>{inc.status}</span>
                    </div>
                    {inc.body && <p style={{ margin: '6px 0 0 0', fontSize: '12px', color: 'var(--text-secondary)' }}>{inc.body}</p>}
                  </div>
                ))}
              </div>
            )}
          </div>

          <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
            <Link to="/docs" className="btn-secondary">Documentation</Link>
            <Link to="/status" className="btn-secondary">Check a Specific Site</Link>
            <a href="/api/v1/status" className="btn-secondary" target="_blank" rel="noreferrer">JSON Feed</a>
            <a href="/api/v1/status.xml" className="btn-secondary" target="_blank" rel="noreferrer">RSS Feed</a>
            <a href="https://github.com/N-aman/geohost/blob/main/docs/sla.md" className="btn-secondary" target="_blank" rel="noreferrer">SLO / SLA Targets</a>
          </div>
        </div>
      )}
    </div>
  )
}
