import React, { useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'

export default function Receipt() {
  const { subdomain } = useParams()
  const [data, setData] = useState(null)
  const [err, setErr] = useState('')
  const [showRaw, setShowRaw] = useState(false)

  useEffect(() => {
    setErr('')
    setData(null)
    fetch(`/api/v1/receipt/${encodeURIComponent(subdomain || '')}`)
      .then(async r => {
        const d = await r.json().catch(() => ({}))
        if (!r.ok) throw new Error(d.error || 'Build receipt not available yet')
        return d
      })
      .then(setData)
      .catch(e => setErr(e.message))
  }, [subdomain])

  const rec = data?.receipt

  return (
    <div className="inst-main" style={{ maxWidth: '820px' }}>
      <section className="inst-masthead">
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)', letterSpacing: '0.06em', textTransform: 'uppercase', fontWeight: 600 }}>
          TRUST // CRYPTOGRAPHIC BUILD RECEIPT &amp; SLSA v1.2
        </span>
        <h1 className="inst-title" style={{ marginTop: '6px' }}>{subdomain}</h1>
        <p className="inst-subtitle">Ed25519-signed attestation pinning the running container image digest, scan score, and runtime isolation.</p>
      </section>

      {err && (
        <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--state-warning)' }}>
          {err}
        </div>
      )}

      {data && rec && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="inst-panel" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '12px' }}>
            <div>
              <strong style={{ color: data.verified ? 'var(--state-live)' : 'var(--state-danger)', fontFamily: 'var(--font-mono)', fontSize: '14px' }}>
                ● {data.verified ? 'ED25519 RECEIPT VERIFIED' : 'SIGNATURE CHECK FAILED'}
              </strong>
              {typeof data.slsa_verified === 'boolean' && (
                <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: data.slsa_verified ? 'var(--state-live)' : 'var(--state-warning)', marginTop: '4px' }}>
                  SLSA v1.2 in-toto Provenance: {data.slsa_verified ? 'VERIFIED' : 'UNVERIFIED'}
                </div>
              )}
            </div>
            <img src={`/api/v1/badge/${subdomain}.svg`} alt="GeoHost trust badge" />
          </div>

          <div className="inst-panel" style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '10px', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
            <div className="inst-panel-inset">Deployment<br /><strong>#{rec.deployment_id}</strong></div>
            <div className="inst-panel-inset">Runtime Sandbox<br /><strong>{rec.runtime || 'runsc'}</strong></div>
            <div className="inst-panel-inset">Security Score<br /><strong style={{ color: 'var(--state-live)' }}>{rec.scan_score}/100</strong></div>
            <div className="inst-panel-inset">Signer Key ID<br /><strong>{rec.signer_key_id}</strong></div>
            <div className="inst-panel-inset" style={{ gridColumn: '1 / -1', wordBreak: 'break-all' }}>
              Image Digest<br /><strong>{rec.image_digest || rec.image_tag}</strong>
            </div>
            <div className="inst-panel-inset" style={{ gridColumn: '1 / -1', wordBreak: 'break-all' }}>
              Built At<br /><strong>{rec.built_at ? new Date(rec.built_at).toLocaleString() : '—'}</strong>
            </div>
          </div>

          <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
            <button type="button" className="btn-secondary" onClick={() => setShowRaw(v => !v)}>
              {showRaw ? 'Hide Signed JSON' : 'Inspect Signed JSON'}
            </button>
            <a href={`/api/v1/receipt/${subdomain}`} target="_blank" rel="noreferrer" className="btn-secondary">Raw API JSON</a>
            <Link to="/docs" className="btn-secondary">Self-Host This Stack →</Link>
          </div>

          {showRaw && (
            <pre style={{ background: '#0b0b0a', padding: '12px', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)', fontFamily: 'var(--font-mono)', fontSize: '11px', overflowX: 'auto', margin: 0 }}>
              {JSON.stringify(data, null, 2)}
            </pre>
          )}
        </div>
      )}
    </div>
  )
}
