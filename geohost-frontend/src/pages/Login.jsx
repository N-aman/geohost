import React, { useState, useEffect } from 'react'
import { Link, useNavigate, useLocation } from 'react-router-dom'

export default function Login() {
  const [mode, setMode] = useState('login') // 'login' | 'register'
  const [displayName, setDisplayName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [totpCode, setTotpCode] = useState('')
  const [needs2FA, setNeeds2FA] = useState(false)
  const [error, setError] = useState('')
  const [ready, setReady] = useState(false)
  const [clientId, setClientId] = useState(import.meta.env.VITE_GOOGLE_CLIENT_ID || '')
  const [showGoogleNotice, setShowGoogleNotice] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  const navigate = useNavigate()
  const location = useLocation()
  const from = location.state?.from?.pathname || '/dashboard'

  useEffect(() => {
    fetch('/auth/google/client-id')
      .then(res => res.ok ? res.json() : null)
      .then(data => {
        if (data && data.client_id) {
          setClientId(data.client_id)
        }
      })
      .catch(() => {})
  }, [])

  useEffect(() => {
    if (!clientId) return
    const initGoogle = () => {
      if (window.google?.accounts?.id) {
        window.google.accounts.id.initialize({
          client_id: clientId,
          callback: handleGoogleCredentialResponse,
        })
        const btnContainer = document.getElementById('google-btn-container')
        if (btnContainer) {
          window.google.accounts.id.renderButton(btnContainer, {
            theme: 'filled_black',
            size: 'large',
            width: '100%',
            text: 'continue_with',
          })
        }
      }
    }
    if (window.google?.accounts?.id) {
      initGoogle()
    } else {
      const timer = setInterval(() => {
        if (window.google?.accounts?.id) {
          clearInterval(timer)
          initGoogle()
        }
      }, 100)
      return () => clearInterval(timer)
    }
  }, [clientId])

  const handleGoogleCredentialResponse = async (response) => {
    setError('')
    try {
      const res = await fetch('/auth/google', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify({ credential: response.credential }),
      })
      const data = await res.json()
      if (!res.ok) throw new Error(data.error || 'Google authentication failed')
      navigate(from, { replace: true })
    } catch (err) {
      setError(err.message)
    }
  }

  useEffect(() => {
    fetch('/me', { credentials: 'include' })
      .then(res => {
        if (res.ok) {
          navigate(from, { replace: true })
        } else {
          setReady(true)
        }
      })
      .catch(() => setReady(true))
  }, [])

  const handleSubmit = async (e) => {
    e.preventDefault()
    setError('')
    setSubmitting(true)

    try {
      const endpoint = mode === 'register' ? '/register' : '/login'
      const payload = mode === 'register'
        ? { email: email.trim(), password, display_name: displayName.trim() }
        : { email: email.trim(), password, ...(totpCode.trim() ? { totp_code: totpCode.trim() } : {}) }

      const res = await fetch(endpoint, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify(payload),
      })

      const raw = await res.text()
      let data = null
      try {
        data = raw ? JSON.parse(raw) : null
      } catch {
        data = null
      }
      if (!res.ok) {
        if (data?.requires_2fa) {
          setNeeds2FA(true)
        }
        throw new Error(data?.error || raw.trim() || (mode === 'register' ? 'Could not create account' : 'Invalid email or password'))
      }
      navigate(from, { replace: true })
    } catch (err) {
      setError(err.message)
      setSubmitting(false)
    }
  }

  return (
    <div style={{
      minHeight: 'calc(100vh - 120px)',
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'center',
      padding: '24px',
    }}>
      <div className="inst-panel" style={{
        width: '100%',
        maxWidth: '420px',
        padding: '32px 28px',
      }}>
        {/* Brand Header */}
        <div style={{ textAlign: 'center', marginBottom: '24px' }}>
          <div style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', marginBottom: '8px' }}>
            <svg width="22" height="22" viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg" style={{ color: 'var(--accent-primary)' }}>
              <circle cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
              <path d="M 12 2 C 7.5 7.6 7.5 16.4 12 22 C 16.5 16.4 16.5 7.6 12 2" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
              <line x1="2" y1="12" x2="22" y2="12" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
            <span style={{ fontFamily: 'var(--font-sans)', fontSize: '18px', fontWeight: 700, letterSpacing: '-0.02em', color: 'var(--text-primary)' }}>
              GeoHost
            </span>
          </div>
          <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)', textTransform: 'uppercase', letterSpacing: '0.05em' }}>
            AUTHENTICATION // EDGE CONTROL
          </div>
        </div>

        {/* Error Banner */}
        {error && (
          <div style={{
            background: 'var(--state-danger-bg)',
            border: '1px solid var(--state-danger-border)',
            color: 'var(--state-danger)',
            padding: '10px 12px',
            borderRadius: 'var(--radius-sm)',
            fontSize: '12px',
            fontFamily: 'var(--font-mono)',
            marginBottom: '16px',
          }}>
            {error}
          </div>
        )}

        {/* Google Authentication */}
        <div>
          {clientId ? (
            <div id="google-btn-container" style={{ minHeight: '44px', display: 'flex', justifyContent: 'center' }} />
          ) : (
            <button
              type="button"
              onClick={() => setShowGoogleNotice(!showGoogleNotice)}
              style={{
                width: '100%',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
                gap: '10px',
                padding: '9px 16px',
                background: 'var(--bg-surface-1)',
                border: '1px solid var(--border-muted)',
                borderRadius: 'var(--radius-sm)',
                color: 'var(--text-primary)',
                fontFamily: 'var(--font-sans)',
                fontSize: '13px',
                fontWeight: 500,
                cursor: 'pointer',
                transition: 'background 0.12s ease',
              }}
            >
              <svg width="16" height="16" viewBox="0 0 24 24">
                <path fill="#4285F4" d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92c-.26 1.37-1.04 2.53-2.21 3.31v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.09z" />
                <path fill="#34A853" d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z" />
                <path fill="#FBBC05" d="M5.84 14.09c-.22-.66-.35-1.36-.35-2.09s.13-1.43.35-2.09V7.06H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.94l2.85-2.22.81-.63z" />
                <path fill="#EA4335" d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.06l3.66 2.84c.87-2.6 3.3-4.52 6.16-4.52z" />
              </svg>
              <span>Continue with Google</span>
            </button>
          )}

          {showGoogleNotice && (
            <div style={{
              marginTop: '10px',
              padding: '10px 12px',
              background: 'var(--bg-surface-subtle)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-sm)',
              fontSize: '11px',
              fontFamily: 'var(--font-mono)',
              color: 'var(--text-secondary)',
              lineHeight: 1.5,
            }}>
              <strong style={{ color: 'var(--accent-primary)' }}>OAUTH CONFIGURATION NOTE:</strong><br />
              Google verification backend is ready. To connect credentials:<br />
              1. Add <code style={{ color: 'var(--text-primary)' }}>https://geohost.site</code> to Authorized Origins in GCP Console.<br />
              2. Provide <code style={{ color: 'var(--text-primary)' }}>VITE_GOOGLE_CLIENT_ID</code> in .env.
            </div>
          )}

          {/* GitHub OAuth */}
          <a
            href="/auth/github?mode=login"
            style={{
              marginTop: '10px',
              width: '100%',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              gap: '10px',
              padding: '9px 16px',
              background: 'var(--bg-surface-1)',
              border: '1px solid var(--border-muted)',
              borderRadius: 'var(--radius-sm)',
              color: 'var(--text-primary)',
              fontFamily: 'var(--font-sans)',
              fontSize: '13px',
              fontWeight: 500,
              textDecoration: 'none',
            }}
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor">
              <path d="M12 .5C5.65.5.5 5.65.5 12c0 5.08 3.29 9.39 7.86 10.91.58.11.79-.25.79-.56 0-.28-.01-1.02-.02-2-3.2.7-3.88-1.54-3.88-1.54-.52-1.33-1.28-1.69-1.28-1.69-1.05-.72.08-.7.08-.7 1.16.08 1.77 1.19 1.77 1.19 1.03 1.76 2.7 1.25 3.36.96.1-.75.4-1.25.73-1.54-2.56-.29-5.25-1.28-5.25-5.69 0-1.26.45-2.29 1.19-3.09-.12-.29-.52-1.46.11-3.05 0 0 .97-.31 3.17 1.18a10.97 10.97 0 0 1 5.78 0c2.2-1.49 3.17-1.18 3.17-1.18.63 1.59.23 2.76.11 3.05.74.8 1.19 1.83 1.19 3.09 0 4.42-2.7 5.39-5.27 5.68.41.36.78 1.06.78 2.13 0 1.54-.01 2.78-.01 3.16 0 .31.21.67.8.56A11.51 11.51 0 0 0 23.5 12C23.5 5.65 18.35.5 12 .5Z" />
            </svg>
            <span>Continue with GitHub</span>
          </a>
        </div>

        {/* Divider */}
        <div style={{
          display: 'flex',
          alignItems: 'center',
          gap: '12px',
          margin: '20px 0',
        }}>
          <div style={{ flex: 1, height: '1px', background: 'var(--border-subtle)' }} />
          <span style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase' }}>
            {mode === 'register' ? 'OR CREATE ACCOUNT WITH EMAIL' : 'OR SIGN IN WITH EMAIL'}
          </span>
          <div style={{ flex: 1, height: '1px', background: 'var(--border-subtle)' }} />
        </div>

        {/* Mode Toggle */}
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '4px', marginBottom: '14px', background: 'var(--bg-surface-subtle)', padding: '3px', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)' }}>
          {[{ id: 'login', label: 'Sign In' }, { id: 'register', label: 'Create Account' }].map(opt => (
            <button
              key={opt.id}
              type="button"
              onClick={() => { setMode(opt.id); setError('') }}
              style={{
                padding: '6px',
                borderRadius: 'var(--radius-sm)',
                border: 'none',
                fontFamily: 'var(--font-mono)',
                fontSize: '11px',
                fontWeight: 600,
                cursor: 'pointer',
                background: mode === opt.id ? 'var(--bg-surface-2)' : 'transparent',
                color: mode === opt.id ? 'var(--accent-primary)' : 'var(--text-secondary)',
              }}
            >
              {opt.label}
            </button>
          ))}
        </div>

        {/* Form */}
        <form onSubmit={handleSubmit} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          {mode === 'register' && (
            <div>
              <label style={{ display: 'block', fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)', marginBottom: '4px' }}>
                DISPLAY NAME (OPTIONAL)
              </label>
              <input
                type="text"
                className="form-input"
                placeholder="Your name"
                value={displayName}
                onChange={e => setDisplayName(e.target.value)}
              />
            </div>
          )}
          <div>
            <label style={{ display: 'block', fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)', marginBottom: '4px' }}>
              EMAIL IDENTIFIER
            </label>
            <input
              type="email"
              className="form-input"
              placeholder="developer@example.com"
              value={email}
              onChange={e => setEmail(e.target.value)}
              required
            />
          </div>

          <div>
            <label style={{ display: 'block', fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)', marginBottom: '4px' }}>
              {mode === 'register' ? 'PASSWORD (MIN 8 CHARACTERS)' : 'PASSWORD'}
            </label>
            <input
              type="password"
              className="form-input"
              placeholder=""
              value={password}
              onChange={e => setPassword(e.target.value)}
              minLength={mode === 'register' ? 8 : undefined}
              required
            />
          </div>

          {needs2FA && mode === 'login' && (
            <div>
              <label style={{ display: 'block', fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)', marginBottom: '4px' }}>
                2FA CODE (OR RECOVERY CODE)
              </label>
              <input
                type="text"
                className="form-input"
                placeholder="123456"
                value={totpCode}
                onChange={e => setTotpCode(e.target.value)}
                required
              />
            </div>
          )}

          <button
            type="submit"
            disabled={!ready || submitting}
            className="btn-primary"
            style={{ width: '100%', padding: '9px 16px', marginTop: '6px' }}
          >
            {submitting ? 'Verifying...' : mode === 'register' ? 'Create Account →' : 'Sign In →'}
          </button>
        </form>

        <div style={{ textAlign: 'center', marginTop: '20px', paddingTop: '16px', borderTop: '1px solid var(--border-subtle)' }}>
          <Link
            to="/admin/login"
            style={{
              fontFamily: 'var(--font-mono)',
              fontSize: '11px',
              color: 'var(--text-tertiary)',
              textDecoration: 'none',
            }}
          >
            [ Administrative Console Access ]
          </Link>
        </div>
      </div>
    </div>
  )
}
