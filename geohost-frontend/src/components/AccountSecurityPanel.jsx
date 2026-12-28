import React, { useState, useEffect } from 'react'
import ConfirmModal from './ConfirmModal'

export default function AccountSecurityPanel({ onToast }) {
  const [totp, setTotp] = useState({ enabled: false, recovery_codes_remaining: 0, email_verified: false })
  const [setupData, setSetupData] = useState(null)
  const [code, setCode] = useState('')
  const [disableCode, setDisableCode] = useState('')
  const [sessions, setSessions] = useState([])
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [deleteConfirm, setDeleteConfirm] = useState('')

  const load = () => {
    fetch('/api/v1/account/2fa', { credentials: 'include' }).then(r => r.ok ? r.json() : null).then(d => d && setTotp(d))
    fetch('/api/v1/account/sessions', { credentials: 'include' }).then(r => r.ok ? r.json() : null).then(d => d && setSessions(d.sessions || []))
  }

  useEffect(load, [])

  const startSetup = async () => {
    const r = await fetch('/api/v1/account/2fa/setup', { method: 'POST', credentials: 'include' })
    const d = await r.json().catch(() => ({}))
    if (!r.ok) return onToast?.({ type: 'error', message: d.error || 'Could not start 2FA setup' })
    setSetupData(d)
  }

  const enable2FA = async (e) => {
    e.preventDefault()
    const r = await fetch('/api/v1/account/2fa/enable', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ code }),
    })
    const d = await r.json().catch(() => ({}))
    if (!r.ok) return onToast?.({ type: 'error', message: d.error || 'Invalid 2FA code' })
    setSetupData(null)
    setCode('')
    onToast?.({ type: 'success', message: 'Two-factor authentication enabled.' })
    load()
  }

  const disable2FA = async (e) => {
    e.preventDefault()
    const r = await fetch('/api/v1/account/2fa/disable', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ code: disableCode }),
    })
    const d = await r.json().catch(() => ({}))
    if (!r.ok) return onToast?.({ type: 'error', message: d.error || 'Could not disable 2FA' })
    setDisableCode('')
    onToast?.({ type: 'success', message: 'Two-factor authentication disabled.' })
    load()
  }

  const revokeSession = async (id) => {
    const r = await fetch(`/api/v1/account/sessions?id=${encodeURIComponent(id)}`, { method: 'DELETE', credentials: 'include' })
    if (!r.ok) return onToast?.({ type: 'error', message: 'Failed revoking session' })
    onToast?.({ type: 'success', message: 'Session revoked.' })
    load()
  }

  const revokeOthers = async () => {
    const r = await fetch('/api/v1/account/sessions', { method: 'POST', credentials: 'include' })
    const d = await r.json().catch(() => ({}))
    if (!r.ok) return onToast?.({ type: 'error', message: d.error || 'Failed revoking sessions' })
    onToast?.({ type: 'success', message: `Signed out ${d.revoked_count || 0} other session(s).` })
    load()
  }

  const confirmDelete = async () => {
    const r = await fetch('/api/v1/account', {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ confirm: deleteConfirm }),
    })
    const d = await r.json().catch(() => ({}))
    if (!r.ok) return onToast?.({ type: 'error', message: d.error || 'Type DELETE to confirm.' })
    window.location.href = '/'
  }

  return (
    <>
      <div className="inst-panel">
        <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Two-Factor Authentication (TOTP / RFC 6238)</h3>
        <p style={{ margin: '0 0 12px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
          Status: <strong style={{ color: totp.enabled ? 'var(--state-live)' : 'var(--text-tertiary)', fontFamily: 'var(--font-mono)' }}>{totp.enabled ? `ENABLED (${totp.recovery_codes_remaining} recovery codes left)` : 'DISABLED'}</strong>
        </p>

        {!totp.enabled && !setupData && (
          <button type="button" className="btn-primary" onClick={startSetup}>Enable 2FA</button>
        )}

        {setupData && (
          <div className="inst-panel-inset" style={{ display: 'flex', flexDirection: 'column', gap: '10px', fontSize: '12px' }}>
            <div><strong>Secret (enter in Google Authenticator / 1Password / Authy):</strong> <code style={{ wordBreak: 'break-all' }}>{setupData.secret}</code></div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', wordBreak: 'break-all', color: 'var(--text-tertiary)' }}>{setupData.otpauth_uri}</div>
            <div>
              <strong>Save these single-use recovery codes now:</strong>
              <pre style={{ margin: '6px 0 0 0', background: '#0b0b0a', padding: '8px', borderRadius: 'var(--radius-sm)', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                {(setupData.recovery_codes || []).join('\n')}
              </pre>
            </div>
            <form onSubmit={enable2FA} style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
              <input className="form-input" placeholder="6-digit code" value={code} onChange={e => setCode(e.target.value)} required />
              <button type="submit" className="btn-primary">Verify &amp; Activate</button>
              <button type="button" className="btn-secondary" onClick={() => setSetupData(null)}>Cancel</button>
            </form>
          </div>
        )}

        {totp.enabled && (
          <form onSubmit={disable2FA} style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
            <input className="form-input" placeholder="6-digit or recovery code" value={disableCode} onChange={e => setDisableCode(e.target.value)} required />
            <button type="submit" className="btn-danger">Disable 2FA</button>
          </form>
        )}
      </div>

      <div className="inst-panel">
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px', marginBottom: '12px' }}>
          <h3 style={{ margin: 0, fontSize: '15px' }}>Active Sessions</h3>
          <button type="button" className="btn-secondary" onClick={revokeOthers}>Sign out other devices</button>
        </div>
        <div className="inst-table-container">
          <table className="inst-table">
            <thead><tr><th>Session ID</th><th>Created</th><th>Expires</th><th style={{ textAlign: 'right' }}>Action</th></tr></thead>
            <tbody>
              {sessions.length === 0 ? (
                <tr><td colSpan={4} style={{ textAlign: 'center', color: 'var(--text-tertiary)' }}>No active sessions recorded.</td></tr>
              ) : sessions.map(s => (
                <tr key={s.id}>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{s.id}… {s.is_current && <strong style={{ color: 'var(--state-live)' }}>(current)</strong>}</td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{new Date(s.created_at).toLocaleString()}</td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{new Date(s.expires_at).toLocaleString()}</td>
                  <td style={{ textAlign: 'right' }}>
                    {!s.is_current && <button type="button" className="btn-danger" onClick={() => revokeSession(s.id)}>Revoke</button>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <div className="inst-panel" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '12px' }}>
        <div>
          <h3 style={{ margin: '0 0 4px 0', fontSize: '15px' }}>Account Data &amp; Deletion</h3>
          <div style={{ fontSize: '12px', color: 'var(--text-secondary)' }}>Export all your project metadata as JSON or permanently delete your account.</div>
        </div>
        <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
          <a href="/api/v1/account/export" className="btn-secondary">Export My Data (JSON)</a>
          <button type="button" className="btn-danger" onClick={() => { setDeleteConfirm(''); setDeleteOpen(true) }}>Delete Account</button>
        </div>
      </div>

      <ConfirmModal
        isOpen={deleteOpen}
        title="Delete GeoHost Account"
        description="This permanently deletes your account, sessions, API tokens, and owned projects. Type DELETE to confirm."
        confirmLabel="Permanently Delete"
        isDanger
        onConfirm={confirmDelete}
        onCancel={() => setDeleteOpen(false)}
      >
        <input className="form-input" placeholder='Type "DELETE"' value={deleteConfirm} onChange={e => setDeleteConfirm(e.target.value)} style={{ width: '100%' }} />
      </ConfirmModal>
    </>
  )
}
