import React, { useState, useEffect } from 'react'
import { Link } from 'react-router-dom'
import StatusBadge from '../components/StatusBadge'
import Toast from '../components/Toast'

export default function Dashboard() {
  const [projects, setProjects] = useState([])
  const [loading, setLoading] = useState(true)
  const [loadErr, setLoadErr] = useState('')
  const [toast, setToast] = useState(null)
  const [statusFilter, setStatusFilter] = useState('all')
  const [typeFilter, setTypeFilter] = useState('all')
  const [search, setSearch] = useState('')

  const loadProjects = () => {
    setLoading(true)
    setLoadErr('')
    fetch('/api/v1/projects', { credentials: 'include' })
      .then(async res => {
        if (res.ok) return res.json()
        const fb = await fetch('/my/projects', { credentials: 'include' })
        if (!fb.ok) throw new Error('Unable to load your projects right now.')
        return fb.json()
      })
      .then(data => {
        setProjects(Array.isArray(data) ? data : [])
        setLoading(false)
      })
      .catch(err => {
        setLoadErr(err.message || 'Network error loading projects.')
        setLoading(false)
      })
  }

  useEffect(() => { loadProjects() }, [])

  const toggleVisibility = async (project) => {
    const newVisibility = !project.is_public
    try {
      const res = await fetch('/my/projects/visibility', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify({ project_id: project.id, is_public: newVisibility }),
      })
      if (!res.ok) throw new Error('Failed to update visibility')
      setProjects(prev => prev.map(p => (p.id === project.id ? { ...p, is_public: newVisibility } : p)))
      setToast({
        type: 'success',
        message: newVisibility
          ? `${project.subdomain} marked public in Explore network.`
          : `${project.subdomain} set to private (direct link only).`,
      })
    } catch (err) {
      setToast({ type: 'error', message: err.message })
    }
  }

  const filteredProjects = projects.filter(p => {
    const pType = p.project_type || 'static'
    const matchesStatus = statusFilter === 'all' || p.status === statusFilter
    const matchesType = typeFilter === 'all' || pType === typeFilter
    const matchesSearch =
      !search ||
      p.subdomain.toLowerCase().includes(search.toLowerCase()) ||
      (p.repo_full_name || '').toLowerCase().includes(search.toLowerCase())
    return matchesStatus && matchesType && matchesSearch
  })

  const totalCount = projects.length
  const liveCount = projects.filter(p => p.status === 'approved').length
  const dynamicCount = projects.filter(p => p.project_type === 'dynamic').length
  const githubCount = projects.filter(p => p.source_type === 'github' || p.repo_full_name).length

  return (
    <div className="inst-main">
      {toast && <Toast type={toast.type} message={toast.message} onClose={() => setToast(null)} />}

      <section className="inst-masthead">
        <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', flexWrap: 'wrap', gap: '16px' }}>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '8px' }}>
              <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)', letterSpacing: '0.06em', textTransform: 'uppercase', fontWeight: 600 }}>
                CONTROL SURFACE // USER WORKSPACE
              </span>
            </div>
            <h1 className="inst-title">My Deployed Sites</h1>
            <p className="inst-subtitle">
              Manage static edge releases, dynamic containerized apps, GitHub auto-deploys, custom domains, and encrypted secrets.
            </p>
          </div>
          <div style={{ display: 'flex', gap: '8px' }}>
            <Link to="/settings" className="btn-secondary">Integrations & Tokens</Link>
            <Link to="/upload" className="btn-primary">+ Deploy New Site</Link>
          </div>
        </div>

        <div style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fit, minmax(160px, 1fr))',
          gap: '12px',
          marginTop: '24px',
          background: 'var(--bg-surface-0)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-md)',
          padding: '12px 16px',
        }}>
          <div>
            <span style={{ display: 'block', fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>TOTAL PROJECTS</span>
            <strong style={{ fontFamily: 'var(--font-mono)', fontSize: '16px', color: 'var(--text-primary)' }}>{totalCount}</strong>
          </div>
          <div>
            <span style={{ display: 'block', fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>LIVE & ACTIVE</span>
            <strong style={{ fontFamily: 'var(--font-mono)', fontSize: '16px', color: 'var(--state-live)' }}>{liveCount}</strong>
          </div>
          <div>
            <span style={{ display: 'block', fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>DYNAMIC CONTAINERS</span>
            <strong style={{ fontFamily: 'var(--font-mono)', fontSize: '16px', color: 'var(--accent-primary)' }}>{dynamicCount}</strong>
          </div>
          <div>
            <span style={{ display: 'block', fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>GIT / GITHUB LINKED</span>
            <strong style={{ fontFamily: 'var(--font-mono)', fontSize: '16px', color: 'var(--text-primary)' }}>{githubCount}</strong>
          </div>
        </div>
      </section>

      {loadErr && (
        <div className="inst-panel" style={{ marginBottom: '16px', borderColor: 'var(--state-danger-border)', display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '12px', flexWrap: 'wrap' }}>
          <span style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--state-danger)' }}>{loadErr}</span>
          <button type="button" className="btn-secondary" onClick={loadProjects}>Retry</button>
        </div>
      )}

      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px', marginBottom: '16px' }}>
        <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
          <div style={{ display: 'flex', gap: '4px' }}>
            {['all', 'approved', 'pending', 'suspended', 'rejected'].map(st => (
              <button
                key={st}
                onClick={() => setStatusFilter(st)}
                style={{
                  background: statusFilter === st ? 'var(--bg-surface-2)' : 'var(--bg-surface-0)',
                  color: statusFilter === st ? 'var(--accent-primary)' : 'var(--text-secondary)',
                  border: '1px solid',
                  borderColor: statusFilter === st ? 'var(--accent-primary)' : 'var(--border-subtle)',
                  borderRadius: 'var(--radius-sm)',
                  padding: '4px 10px',
                  fontSize: '11px',
                  fontFamily: 'var(--font-mono)',
                  textTransform: 'uppercase',
                  fontWeight: 600,
                  cursor: 'pointer',
                }}
              >
                {st}
              </button>
            ))}
          </div>
          <div style={{ display: 'flex', gap: '4px' }}>
            {['all', 'static', 'dynamic'].map(tp => (
              <button
                key={tp}
                onClick={() => setTypeFilter(tp)}
                style={{
                  background: typeFilter === tp ? 'var(--accent-subtle)' : 'var(--bg-surface-0)',
                  color: typeFilter === tp ? 'var(--accent-primary)' : 'var(--text-tertiary)',
                  border: '1px solid',
                  borderColor: typeFilter === tp ? 'var(--accent-border)' : 'var(--border-subtle)',
                  borderRadius: 'var(--radius-sm)',
                  padding: '4px 10px',
                  fontSize: '11px',
                  fontFamily: 'var(--font-mono)',
                  textTransform: 'uppercase',
                  fontWeight: 600,
                  cursor: 'pointer',
                }}
              >
                {tp}
              </button>
            ))}
          </div>
        </div>
        <div style={{ minWidth: '220px' }}>
          <input type="text" className="form-input" placeholder="Search subdomain or repo..." value={search} onChange={e => setSearch(e.target.value)} style={{ fontSize: '12px', padding: '6px 10px' }} />
        </div>
      </div>

      {loading ? (
        <div style={{ padding: '48px', textAlign: 'center', color: 'var(--text-tertiary)', fontFamily: 'var(--font-mono)' }}>
          Reading deployment records from edge control plane...
        </div>
      ) : projects.length === 0 ? (
        <div className="inst-panel" style={{ textAlign: 'center', padding: '56px 24px' }}>
          <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-tertiary)', marginBottom: '8px' }}>// WORKSPACE_EMPTY</div>
          <h3 style={{ fontSize: '18px', fontWeight: 600, margin: '0 0 8px 0', color: 'var(--text-primary)' }}>No Active Deployments Found</h3>
          <p style={{ fontSize: '13px', color: 'var(--text-secondary)', maxWidth: '460px', margin: '0 auto 20px auto', lineHeight: 1.5 }}>
            Deploy via ZIP/TAR.GZ archive, drag-and-drop folder, inline code editor, Git URL, GitHub repository, or the GeoHost CLI.
          </p>
          <Link to="/upload" className="btn-primary">Deploy First Project →</Link>
        </div>
      ) : (
        <div className="inst-table-container">
          <table className="inst-table">
            <thead>
              <tr>
                <th>Project</th>
                <th>Runtime & Source</th>
                <th>Status</th>
                <th>Audit</th>
                <th>Visibility</th>
                <th style={{ textAlign: 'right' }}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {filteredProjects.length > 0 ? filteredProjects.map(p => {
                const isApproved = p.status === 'approved'
                const url = `https://${p.subdomain}.geohost.site`
                const isDynamic = p.project_type === 'dynamic'

                return (
                  <tr key={p.id}>
                    <td>
                      <Link to={`/projects/${p.id}`} style={{ fontFamily: 'var(--font-mono)', fontWeight: 600, fontSize: '13px', color: 'var(--text-primary)' }}>
                        {p.subdomain}
                      </Link>
                      <div style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-tertiary)' }}>
                        #{p.id} · {p.repo_full_name || `${p.subdomain}.geohost.site`}
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                        <span className="badge" style={{
                          background: isDynamic ? 'var(--accent-subtle)' : 'var(--bg-surface-2)',
                          color: isDynamic ? 'var(--accent-primary)' : 'var(--text-secondary)',
                          border: `1px solid ${isDynamic ? 'var(--accent-border)' : 'var(--border-muted)'}`,
                        }}>
                          {isDynamic ? 'DYNAMIC' : 'STATIC'}
                        </span>
                        <span style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-tertiary)', textTransform: 'uppercase' }}>
                          {p.source_type || 'zip'}
                        </span>
                      </div>
                    </td>
                    <td><StatusBadge status={p.status} /></td>
                    <td>
                      <span style={{
                        fontFamily: 'var(--font-mono)',
                        fontSize: '11px',
                        color: p.status === 'rejected' ? 'var(--state-danger)' : (p.scan_score ?? 100) >= 85 ? 'var(--state-live)' : 'var(--state-warning)',
                        fontWeight: 600,
                      }}>
                        {p.status === 'rejected' ? 'BLOCKED' : `${p.scan_score ?? 100}/100`}
                      </span>
                    </td>
                    <td>
                      <button
                        onClick={() => toggleVisibility(p)}
                        style={{
                          background: p.is_public ? 'var(--accent-subtle)' : 'var(--bg-surface-subtle)',
                          border: '1px solid',
                          borderColor: p.is_public ? 'var(--accent-primary)' : 'var(--border-muted)',
                          color: p.is_public ? 'var(--accent-primary)' : 'var(--text-tertiary)',
                          borderRadius: 'var(--radius-sm)',
                          padding: '3px 8px',
                          fontSize: '10px',
                          fontFamily: 'var(--font-mono)',
                          fontWeight: 600,
                          cursor: 'pointer',
                        }}
                      >
                        {p.is_public ? 'PUBLIC' : 'PRIVATE'}
                      </button>
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      <div style={{ display: 'inline-flex', gap: '6px' }}>
                        {isApproved && (
                          <a href={url} target="_blank" rel="noreferrer" className="btn-secondary" style={{ padding: '4px 9px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
                            Live ↗
                          </a>
                        )}
                        <Link to={`/analytics?project_id=${p.id}`} className="btn-secondary" style={{ padding: '4px 9px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
                          Stats
                        </Link>
                        <Link to={`/projects/${p.id}`} className="btn-primary" style={{ padding: '4px 10px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
                          Manage →
                        </Link>
                      </div>
                    </td>
                  </tr>
                )
              }) : (
                <tr>
                  <td colSpan={6} style={{ textAlign: 'center', color: 'var(--text-tertiary)', padding: '24px' }}>
                    No projects matching criteria.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
