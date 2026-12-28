import React, { useState, useEffect } from 'react'

export default function ProjectToolsPanel({ project, onToast }) {
  const [cost, setCost] = useState(null)
  const [audit, setAudit] = useState(null)
  const [cd, setCd] = useState({ alert_webhook_configured: false, pre_deploy_command: '', wait_for_ci: false, runtime_version: '' })
  const [webhookInput, setWebhookInput] = useState('')
  const [shareUrl, setShareUrl] = useState('')
  const [redeploying, setRedeploying] = useState(false)

  useEffect(() => {
    if (!project?.id) return
    fetch('/api/v1/cost-receipt', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ requests: 250000, egress_mb: 1200, active_hours: 48 }),
    }).then(r => r.ok ? r.json() : null).then(d => d && setCost(d)).catch(() => {})

    fetch(`/api/v1/projects/${project.id}/cd-settings`, { credentials: 'include' })
      .then(r => r.ok ? r.json() : null)
      .then(d => d && setCd(d))
      .catch(() => {})
  }, [project?.id])

  const saveCD = async (e) => {
    e.preventDefault()
    const payload = {
      pre_deploy_command: cd.pre_deploy_command,
      wait_for_ci: cd.wait_for_ci,
      runtime_version: cd.runtime_version,
    }
    if (webhookInput.trim() !== '') payload.alert_webhook_url = webhookInput.trim()
    const r = await fetch(`/api/v1/projects/${project.id}/cd-settings`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify(payload),
    })
    if (r.ok) {
      const updated = await r.json()
      setCd(updated)
      setWebhookInput('')
      onToast?.({ type: 'success', message: 'CD hooks & alert routing saved.' })
    } else {
      onToast?.({ type: 'error', message: 'Could not save CD settings.' })
    }
  }

  const runVibeAudit = async () => {
    const r = await fetch('/api/v1/vibe-audit', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        files: {
          'project-meta.json': JSON.stringify({ subdomain: project.subdomain, type: project.project_type, scan_score: project.scan_score }),
        },
      }),
    })
    if (r.ok) setAudit(await r.json())
  }

  const redeployNoCache = async () => {
    setRedeploying(true)
    const r = await fetch(`/api/v1/projects/${project.id}/redeploy`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ no_cache: true }),
    })
    setRedeploying(false)
    if (r.ok) onToast?.({ type: 'success', message: 'Cache-bust redeploy queued.' })
    else onToast?.({ type: 'error', message: 'Cache-bust redeploy requires a Git-connected project.' })
  }

  const createBugShare = async () => {
    const r = await fetch(`/api/v1/projects/${project.id}/bug-share`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({
        ttl_hours: 24,
        summary: `Diagnostic snapshot for ${project.subdomain}`,
        payload: { status: project.status, runtime_status: project.runtime_status, scan_score: project.scan_score },
      }),
    })
    const d = await r.json().catch(() => ({}))
    if (r.ok && d.url) {
      setShareUrl(d.url)
      onToast?.({ type: 'success', message: 'Encrypted redacted 24h bug-share link created.' })
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '14px', marginTop: '16px' }}>
      {cost && (
        <div className="inst-panel">
          <h3 style={{ margin: '0 0 8px 0', fontSize: '14px' }}>Hard-Cap Cost Receipt (Illustrative Monthly Savings)</h3>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: '8px', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
            <div className="inst-panel-inset">GeoHost Est.<br /><strong style={{ color: 'var(--state-live)' }}>${Number(cost.geohost_usd ?? 0).toFixed(2)}/mo</strong></div>
            <div className="inst-panel-inset">Typical PaaS<br /><strong>${Number(cost.typical_paas_usd ?? cost.competitor_usd ?? 0).toFixed(2)}/mo</strong></div>
            <div className="inst-panel-inset">Est. Saved<br /><strong style={{ color: 'var(--accent-primary)' }}>${Number(cost.savings_usd ?? 0).toFixed(2)}/mo</strong></div>
          </div>
        </div>
      )}

      <div className="inst-panel">
        <h3 style={{ margin: '0 0 8px 0', fontSize: '14px' }}>CD Hooks, Per-Project Alert Routing &amp; Runtime Pin</h3>
        <form onSubmit={saveCD} style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(200px, 1fr))', gap: '8px', alignItems: 'end' }}>
          <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
            pre_deploy Hook
            <input className="form-input" placeholder="npm run db:migrate" value={cd.pre_deploy_command} onChange={e => setCd({ ...cd, pre_deploy_command: e.target.value })} style={{ width: '100%', marginTop: '4px' }} />
          </label>
          <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
            Pinned Runtime Version
            <input className="form-input" placeholder="node:20-alpine" value={cd.runtime_version} onChange={e => setCd({ ...cd, runtime_version: e.target.value })} style={{ width: '100%', marginTop: '4px' }} />
          </label>
          <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
            Alert Webhook {cd.alert_webhook_configured ? '(configured)' : ''}
            <input className="form-input" placeholder="https://discord.com/api/webhooks/..." value={webhookInput} onChange={e => setWebhookInput(e.target.value)} style={{ width: '100%', marginTop: '4px' }} />
          </label>
          <label style={{ display: 'flex', alignItems: 'center', gap: '6px', fontSize: '12px', paddingBottom: '8px' }}>
            <input type="checkbox" checked={!!cd.wait_for_ci} onChange={e => setCd({ ...cd, wait_for_ci: e.target.checked })} />
            Wait for GitHub CI
          </label>
          <button type="submit" className="btn-primary">Save CD Settings</button>
        </form>
      </div>

      <div className="inst-panel" style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
        <button type="button" className="btn-secondary" onClick={runVibeAudit}>Run Vibe-Code Audit</button>
        <button type="button" className="btn-secondary" onClick={redeployNoCache} disabled={redeploying}>{redeploying ? 'Queuing...' : 'Redeploy (No Cache)'}</button>
        <button type="button" className="btn-secondary" onClick={createBugShare}>Create Bug-Share Link (24h)</button>
        <a href={`/api/v1/receipt/${project.subdomain}`} target="_blank" rel="noreferrer" className="btn-secondary">Signed Build Receipt / SLSA v1.2</a>
        {shareUrl && <code style={{ fontSize: '11px', wordBreak: 'break-all', width: '100%', marginTop: '6px' }}>{shareUrl}</code>}
        {audit && (
          <div className="inst-panel-inset" style={{ width: '100%', marginTop: '8px', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
            Vibe-Code Score: <strong>{audit.score}/100</strong> · Grade: <strong>{audit.grade || 'A'}</strong> · Findings: {(audit.findings || []).length}
          </div>
        )}
      </div>
    </div>
  )
}
