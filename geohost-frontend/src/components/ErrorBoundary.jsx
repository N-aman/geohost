import React from 'react'
import { Link } from 'react-router-dom'

export default class ErrorBoundary extends React.Component {
  constructor(props) {
    super(props)
    this.state = { hasError: false, errorMsg: '' }
  }

  static getDerivedStateFromError(error) {
    return {
      hasError: true,
      errorMsg: error?.message || 'Unexpected rendering error',
    }
  }

  componentDidCatch(error, info) {
    try {
      const payload = {
        message: String(error?.message || error).slice(0, 300),
        stack: String(error?.stack || '').slice(0, 1200),
        component: String(info?.componentStack || '').slice(0, 600),
        path: window.location?.pathname || '/',
      }
      fetch('/api/v1/client-errors', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
        keepalive: true,
      }).catch(() => {})
    } catch {
      // Never throw inside ErrorBoundary reporting
    }
  }

  render() {
    if (!this.state.hasError) return this.props.children
    return (
      <div className="inst-main" style={{ maxWidth: '640px', marginTop: '80px' }}>
        <div className="inst-panel" style={{ borderColor: 'var(--state-danger-border)' }}>
          <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--state-danger)', letterSpacing: '0.06em', textTransform: 'uppercase', fontWeight: 600 }}>
            UI ERROR // CAUGHT SAFELY
          </span>
          <h2 style={{ margin: '8px 0', fontSize: '20px' }}>Something went wrong rendering this view</h2>
          <p style={{ margin: '0 0 16px 0', fontSize: '13px', color: 'var(--text-secondary)', fontFamily: 'var(--font-mono)' }}>
            {this.state.errorMsg}
          </p>
          <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
            <button type="button" className="btn-primary" onClick={() => window.location.reload()}>
              Reload Page
            </button>
            <Link to="/" className="btn-secondary" onClick={() => this.setState({ hasError: false, errorMsg: '' })}>
              Back to Overview
            </Link>
          </div>
        </div>
      </div>
    )
  }
}
