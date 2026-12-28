import React, { useState, useEffect } from 'react'

export default function AdminDiagnosticsPanel({ onToast }) {
  const [doctor, setDoctor] = useState(null)
  const [logLevel, setLogLevel] = useState('info')
  const [alertHist, setAlertHist] = useState([])
  const [opsEvents, setOpsEvents] = useState([])
  const [incTitle, setIncTitle] = useState('')
  const [incBody, setIncBody] = useState('')
  const [incSev, setIncSev] = useState('minor')

  const load = () => {
    fetch('/admin/doctor', { credentials: 'include' }).then(r => r.ok ? r.json() : null).then(d => d && setDoctor(d))
    fetch('/admin/log-level', { credentials: 'include' }).then(r => r.ok ? r.json() : null).then(d => d?.level && setLogLevel(d.level.toLowerCase()))
    fetch('/admin/alerts/history?limit=15', { credentials: 'include' }).then(r => r.ok ? r.json() : null).then(d => d && setAlertHist(d.history || []))
    fetch('/admin/ops-events?limit=15', { credentials: 'include' }).then(r => r.ok ? r.json() : null).then(d => d && setOpsEvents(d.events || []))
  }

  useEffect(load, [])

  const applyLogLevel = async (level) => {
    const r = await fetch('/admin/log-level', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ level }),
    })
    if (r.ok) {
      setLogLevel(level)
      onToast?.({ type: 'success', message: `Log level set to ${level}` })
    }
  }

  const postIncident = async (e) => {
    e.preventDefault()
    const r = await fetch('/admin/incidents', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ title: incTitle, body: incBody, severity: incSev, status: 'investigating' }),
    })
    if (r.ok) {
      setIncTitle('')
      setIncBody('')
      onToast?.({ type: 'success', message: 'Public status incident published.' })
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '16px', marginTop: '18px' }}>
      <div className="inst-panel">
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '10px', marginBottom: '12px' }}>
          <h3 style={{ margin: 0, fontSize: '15px' }}>Diagnostics (geohost doctor) &amp; Live Logging</h3>
          <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
            <select className="form-input" value={logLevel} onChange={e => applyLogLevel(e.target.value)} aria-label="Runtime log level">
              <option value="debug">slog: debug</option>
              <option value="info">slog: info</option>
              <option value="warn">slog: warn</option>
              <option value="error">slog: error</option>
            </select>
            <button type="button" className="btn-secondary" onClick={load}>Re-run Doctor</button>
            <a href="/admin/incident-bundle" className="btn-primary">Download Incident Bundle (.zip)</a>
          </div>
        </div>
        {doctor && (
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(190px, 1fr))', gap: '8px', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
            {(doctor.checks || []).map(c => (
              <div key={c.name} className="inst-panel-inset">
                <div>{c.name}</div>
                <strong style={{ color: c.status === 'ok' ? 'var(--state-live)' : 'var(--state-warning)' }}>● {c.status}</strong>
                {c.detail && <div style={{ color: 'var(--text-tertiary)', marginTop: '2px' }}>{c.detail}</div>}
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="inst-panel">
        <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>Publish Status Page Incident / Maintenance</h3>
        <form onSubmit={postIncident} style={{ display: 'grid', gridTemplateColumns: '1.5fr 1fr auto', gap: '8px', marginBottom: '8px' }}>
          <input className="form-input" placeholder="Incident title" value={incTitle} onChange={e => setIncTitle(e.target.value)} required />
          <select className="form-input" value={incSev} onChange={e => setIncSev(e.target.value)}>
            <option value="minor">minor</option>
            <option value="major">major</option>
            <option value="maintenance">maintenance</option>
          </select>
          <button type="submit" className="btn-primary">Publish</button>
        </form>
        <input className="form-input" placeholder="Optional details / update note" value={incBody} onChange={e => setIncBody(e.target.value)} style={{ width: '100%' }} />
      </div>

      <div className="inst-panel">
        <h3 style={{ margin: '0 0 8px 0', fontSize: '15px' }}>Persisted Alert History ({alertHist.length}) &amp; Ops Events ({opsEvents.length})</h3>
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: '10px', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
          <div className="inst-panel-inset">
            <strong style={{ display: 'block', marginBottom: '6px' }}>Alerts</strong>
            {alertHist.length === 0 ? <span style={{ color: 'var(--text-tertiary)' }}>No alerts persisted yet.</span> : alertHist.slice(0, 6).map(a => (
              <div key={a.id} style={{ padding: '4px 0', borderBottom: '1px solid var(--border-subtle)' }}>
                [{a.severity}] {a.title}
              </div>
            ))}
          </div>
          <div className="inst-panel-inset">
            <strong style={{ display: 'block', marginBottom: '6px' }}>Flight Recorder / Drift</strong>
            {opsEvents.length === 0 ? <span style={{ color: 'var(--text-tertiary)' }}>No ops events persisted yet.</span> : opsEvents.slice(0, 6).map(ev => (
              <div key={ev.id} style={{ padding: '4px 0', borderBottom: '1px solid var(--border-subtle)' }}>
                [{ev.category}] {ev.summary}
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  )
}
