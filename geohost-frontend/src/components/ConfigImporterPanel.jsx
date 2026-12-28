import React, { useState } from 'react'

export default function ConfigImporterPanel() {
  const [filename, setFilename] = useState('vercel.json')
  const [content, setContent] = useState('')
  const [result, setResult] = useState(null)
  const [err, setErr] = useState('')
  const [loading, setLoading] = useState(false)

  const convert = async (e) => {
    e.preventDefault()
    setErr('')
    setResult(null)
    setLoading(true)
    try {
      const r = await fetch('/api/v1/import-config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ filename, content }),
      })
      const d = await r.json().catch(() => ({}))
      if (!r.ok) {
        setErr(d.error || 'Could not parse config file.')
      } else {
        setResult(d)
      }
    } catch {
      setErr('Network error calling importer.')
    } finally {
      setLoading(false)
    }
  }

  return (
    <div className="inst-panel" style={{ marginTop: '18px' }}>
      <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>1-Click Vercel / Netlify / Railway Importer</h3>
      <p style={{ margin: '0 0 12px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
        Paste your existing <code>vercel.json</code>, <code>netlify.toml</code>, or <code>railway.toml</code> to generate a GeoHost-compatible <code>geohost.toml</code> with migration warnings.
      </p>
      <form onSubmit={convert} style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
        <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
          <select className="form-input" value={filename} onChange={e => setFilename(e.target.value)} aria-label="Source config format">
            <option value="vercel.json">vercel.json</option>
            <option value="netlify.toml">netlify.toml</option>
            <option value="railway.toml">railway.toml</option>
          </select>
          <button type="submit" className="btn-secondary" disabled={loading || !content.trim()}>
            {loading ? 'Converting...' : 'Convert to geohost.toml'}
          </button>
        </div>
        <textarea
          className="form-input"
          rows={5}
          placeholder='Paste config content here (e.g. {"buildCommand":"npm run build","outputDirectory":"dist"})'
          value={content}
          onChange={e => setContent(e.target.value)}
          style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}
        />
      </form>
      {err && <div style={{ color: 'var(--state-danger)', fontSize: '12px', marginTop: '8px', fontFamily: 'var(--font-mono)' }}>{err}</div>}
      {result && (
        <div className="inst-panel-inset" style={{ marginTop: '12px' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '6px', fontSize: '12px', fontFamily: 'var(--font-mono)' }}>
            <span>Detected: <strong>{result.source}</strong> · Compatibility: <strong>{result.score ?? 100}%</strong></span>
            <button type="button" className="btn-secondary" onClick={() => navigator.clipboard?.writeText(result.geohost_toml || '')}>Copy TOML</button>
          </div>
          <pre style={{ margin: 0, background: '#0b0b0a', padding: '10px', borderRadius: 'var(--radius-sm)', fontFamily: 'var(--font-mono)', fontSize: '11px', overflowX: 'auto' }}>
            {result.geohost_toml}
          </pre>
          {(result.warnings || []).length > 0 && (
            <ul style={{ margin: '8px 0 0 0', paddingLeft: '18px', fontSize: '11px', color: 'var(--state-warning)' }}>
              {result.warnings.map((w, i) => <li key={i}>{w}</li>)}
            </ul>
          )}
        </div>
      )}
    </div>
  )
}
