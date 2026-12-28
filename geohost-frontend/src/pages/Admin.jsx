import React, { useState, useEffect } from 'react'
import { useNavigate, Link } from 'react-router-dom'
import StatusBadge from '../components/StatusBadge'
import ConfirmModal from '../components/ConfirmModal'
import AdminDiagnosticsPanel from '../components/AdminDiagnosticsPanel'
import Toast from '../components/Toast'
import {
  GrowthPill,
  TimeSeriesChart,
  HourlyBarChart,
  StackedDeployChart,
  DonutChart,
  HorizontalBreakdown,
  DayHourHeatmap,
  FormatDuration,
} from '../components/AnalyticsCharts'

export default function Admin() {
  const [tab, setTab] = useState('pending')
  const [projects, setProjects] = useState([])
  const [auditLogs, setAuditLogs] = useState([])
  const [sysHealth, setSysHealth] = useState(null)
  const [clusterInfo, setClusterInfo] = useState(null)
  const [alertsInfo, setAlertsInfo] = useState(null)
  const [backupsInfo, setBackupsInfo] = useState(null)
  const [promText, setPromText] = useState('')
  const [opsBusy, setOpsBusy] = useState(false)
  const [platStats, setPlatStats] = useState(null)
  const [statsRange, setStatsRange] = useState('30d')
  const [statsHumansOnly, setStatsHumansOnly] = useState(true)
  const [dynInspect, setDynInspect] = useState(null)
  const [rejectReason, setRejectReason] = useState('policy violation')
  const [dynLoading, setDynLoading] = useState(false)
  const [selectedProject, setSelectedProject] = useState(null)
  const [fileList, setFileList] = useState([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [modal, setModal] = useState(null)
  const [toast, setToast] = useState(null)

  const navigate = useNavigate()

  useEffect(() => {
    if (tab === 'audit') {
      loadAuditLogs()
    } else if (tab === 'health') {
      loadSystemHealth()
    } else if (tab === 'analytics') {
      loadPlatformAnalytics(statsRange, statsHumansOnly)
    } else {
      loadProjects(tab)
    }
  }, [tab])

  useEffect(() => {
    if (tab === 'analytics') loadPlatformAnalytics(statsRange, statsHumansOnly)
  }, [statsRange, statsHumansOnly])

  const loadPlatformAnalytics = (rangeVal = statsRange, humansVal = statsHumansOnly) => {
    setLoading(true)
    setError('')
    fetch(`/admin/analytics?range=${rangeVal}&humans_only=${humansVal ? '1' : '0'}`, { credentials: 'include' })
      .then(res => {
        if (res.status === 401 || res.status === 403) {
          navigate('/admin/login?expired=1')
          throw new Error('Authentication required')
        }
        if (!res.ok) throw new Error('Failed to load platform analytics')
        return res.json()
      })
      .then(d => {
        setPlatStats(d)
        setLoading(false)
      })
      .catch(err => {
        setError(err.message)
        setLoading(false)
      })
  }

  const loadSystemHealth = () => {
    setLoading(true)
    setError('')
    fetch('/admin/cluster', { credentials: 'include' })
      .then(r => (r.ok ? r.json() : null))
      .then(d => d && setClusterInfo(d))
      .catch(() => {})
    fetch('/admin/alerts', { credentials: 'include' })
      .then(r => (r.ok ? r.json() : null))
      .then(d => d && setAlertsInfo(d))
      .catch(() => {})
    fetch('/admin/backups', { credentials: 'include' })
      .then(r => (r.ok ? r.json() : null))
      .then(d => d && setBackupsInfo(d))
      .catch(() => {})
    fetch('/admin/system-health', { credentials: 'include' })
      .then(res => {
        if (res.status === 401 || res.status === 403) {
          navigate('/admin/login?expired=1')
          throw new Error('Authentication required')
        }
        if (!res.ok) throw new Error('Failed to fetch system health')
        return res.json()
      })
      .then(data => {
        setSysHealth(data)
        setLoading(false)
      })
      .catch(err => {
        setError(err.message)
        setLoading(false)
      })
  }

  const loadAuditLogs = () => {
    setLoading(true)
    setError('')
    fetch('/admin/audit-logs?limit=150', { credentials: 'include' })
      .then(res => {
        if (res.status === 401 || res.status === 403) {
          navigate('/admin/login?expired=1')
          throw new Error('Authentication required')
        }
        if (!res.ok) throw new Error('Failed to fetch audit logs')
        return res.json()
      })
      .then(data => {
        setAuditLogs(Array.isArray(data) ? data : [])
        setLoading(false)
      })
      .catch(err => {
        setError(err.message)
        setLoading(false)
      })
  }

  const loadProjects = (status) => {
    setLoading(true)
    setError('')
    fetch(`/admin/projects?status=${status}`, { credentials: 'include' })
      .then(res => {
        if (res.status === 401 || res.status === 403) {
          navigate('/admin/login?expired=1')
          throw new Error('Authentication required')
        }
        if (!res.ok) throw new Error('Failed to fetch projects')
        return res.json()
      })
      .then(data => {
        const list = Array.isArray(data) ? data : []
        setProjects(list)
        setLoading(false)
        if (list.length > 0) {
          selectProject(list[0])
        } else {
          setSelectedProject(null)
          setFileList([])
        }
      })
      .catch(err => {
        setError(err.message)
        setLoading(false)
      })
  }

  const loadDynamicInspect = (id, live = false) => {
    setDynLoading(true)
    fetch(`/admin/dynamic-inspect?project_id=${id}${live ? '&live=1' : ''}`, { credentials: 'include' })
      .then(res => (res.ok ? res.json() : null))
      .then(data => {
        setDynInspect(data)
        setDynLoading(false)
      })
      .catch(() => {
        setDynInspect(null)
        setDynLoading(false)
      })
  }

  const selectProject = (p) => {
    setSelectedProject(p)
    loadFiles(p.id)
    if (p.project_type === 'dynamic') {
      loadDynamicInspect(p.id, false)
    } else {
      setDynInspect(null)
    }
  }

  const loadFiles = (id) => {
    fetch(`/admin/files?project_id=${id}`, { credentials: 'include' })
      .then(res => res.ok ? res.json() : [])
      .then(files => setFileList(Array.isArray(files) ? files : []))
      .catch(() => setFileList([]))
  }

  const executeAction = async (action, projectId, extra = {}) => {
    try {
      const res = await fetch(`/admin/${action}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify({ project_id: projectId, ...extra }),
      })
      const text = await res.text()
      let errMsg = 'Action failed'
      let successMsg = `Action '${action}' executed successfully.`
      try {
        const data = JSON.parse(text)
        if (data.error) errMsg = data.error
        if (data.message) successMsg = data.message
      } catch {
        if (text && text.trim()) {
          errMsg = text.trim()
          successMsg = text.trim()
        }
      }
      if (!res.ok) throw new Error(errMsg)

      setToast({ type: 'success', message: successMsg })
      setModal(null)
      loadProjects(tab)
    } catch (err) {
      setToast({ type: 'error', message: err.message })
      setModal(null)
    }
  }

  const promptApprove = (p) => {
    setModal({
      title: `Approve ${p.subdomain}.geohost.site?`,
      message: 'This will propagate the site to the Anycast edge cache and make it accessible globally.',
      confirmLabel: 'Approve & Propagate',
      isDanger: false,
      onConfirm: () => executeAction('approve', p.id),
    })
  }

  const promptReject = (p) => {
    setRejectReason('policy violation')
    setModal({
      title: `Reject ${p.subdomain}.geohost.site?`,
      message: 'This will quarantine the project and remove its edge routing entry.',
      confirmLabel: 'Reject Submission',
      isDanger: true,
      hasReasonInput: true,
      projectId: p.id,
    })
  }

  const promptSuspend = (p) => {
    setModal({
      title: `Suspend ${p.subdomain}.geohost.site?`,
      message: 'Temporarily freeze routing to this site while keeping files intact.',
      confirmLabel: 'Suspend Site',
      isDanger: true,
      onConfirm: () => executeAction('suspend', p.id),
    })
  }

  const promptUnsuspend = (p) => {
    setModal({
      title: `Unsuspend ${p.subdomain}.geohost.site?`,
      message: 'Restore active edge routing for this project.',
      confirmLabel: 'Restore Routing',
      isDanger: false,
      onConfirm: () => executeAction('unsuspend', p.id),
    })
  }

  const promptDelete = (p) => {
    setModal({
      title: `Permanently Delete ${p.subdomain}?`,
      message: 'Irreversible action: purges all files from disk and removes the record from SQLite.',
      confirmLabel: 'Purge Permanently',
      isDanger: true,
      onConfirm: () => executeAction('delete', p.id),
    })
  }

  // Parse Pre-flight scan report
  let scanReportObj = null
  if (selectedProject?.scan_report) {
    try {
      scanReportObj = typeof selectedProject.scan_report === 'string'
        ? JSON.parse(selectedProject.scan_report)
        : selectedProject.scan_report
    } catch (e) {
      console.warn('Could not parse scan_report', e)
    }
  }

  const tabs = [
    { key: 'pending', label: 'PENDING' },
    { key: 'approved', label: 'APPROVED' },
    { key: 'suspended', label: 'SUSPENDED' },
    { key: 'rejected', label: 'REJECTED' },
    { key: 'audit', label: 'AUDIT LOG' },
    { key: 'analytics', label: 'PLATFORM ANALYTICS' },
    { key: 'health', label: 'SYSTEM HEALTH' },
  ]

  return (
    <div className="inst-main-fluid" style={{ maxWidth: '1600px', margin: '0 auto' }}>
      {toast && (
        <Toast
          type={toast.type}
          message={toast.message}
          onClose={() => setToast(null)}
        />
      )}

      {modal && (
        <ConfirmModal
          title={modal.title}
          message={modal.message}
          confirmLabel={modal.confirmLabel}
          isDanger={modal.isDanger}
          onConfirm={() => {
            if (modal.hasReasonInput) {
              const reason = rejectReason.trim()
              return executeAction('reject', modal.projectId, reason ? { reason } : {})
            }
            return modal.onConfirm()
          }}
          onCancel={() => setModal(null)}
        >
          {modal.hasReasonInput && (
            <label style={{ display: 'block', fontSize: '12px', color: 'var(--text-secondary)' }}>
              Rejection reason (optional)
              <input
                className="form-input"
                type="text"
                value={rejectReason}
                onChange={e => setRejectReason(e.target.value)}
                placeholder="policy violation"
                style={{ marginTop: '6px', width: '100%' }}
                autoFocus
              />
            </label>
          )}
        </ConfirmModal>
      )}

      {/* Admin Masthead */}
      <div style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        paddingBottom: '16px',
        borderBottom: '1px solid var(--border-subtle)',
        marginBottom: '20px',
        flexWrap: 'wrap',
        gap: '12px',
      }}>
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '4px' }}>
            <span style={{
              fontFamily: 'var(--font-mono)',
              fontSize: '11px',
              color: 'var(--accent-primary)',
              letterSpacing: '0.06em',
              textTransform: 'uppercase',
              fontWeight: 600,
            }}>
              ROOT CONSOLE // MODERATION & LIFECYCLE TRIAGE
            </span>
          </div>
          <h1 className="inst-title" style={{ margin: 0, fontSize: '20px' }}>
            Admin Review & Control Console
          </h1>
        </div>

        {/* Triage Queue Tabs */}
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '4px', background: 'var(--bg-surface-0)', padding: '4px', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)' }}>
          {tabs.map(t => (
            <button
              key={t.key}
              onClick={() => setTab(t.key)}
              style={{
                background: tab === t.key ? 'var(--bg-surface-2)' : 'transparent',
                color: tab === t.key ? 'var(--accent-primary)' : 'var(--text-secondary)',
                border: '1px solid',
                borderColor: tab === t.key ? 'var(--accent-primary)' : 'transparent',
                borderRadius: 'var(--radius-sm)',
                padding: '4px 12px',
                fontSize: '11px',
                fontFamily: 'var(--font-mono)',
                fontWeight: 600,
                cursor: 'pointer',
                transition: 'all 0.12s ease',
              }}
            >
              {t.label}
            </button>
          ))}
        </div>
      </div>

      {/* Platform Analytics View */}
      {tab === 'analytics' ? (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
            <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>
              GEOHOST PLATFORM-WIDE ANALYTICS ({statsRange.toUpperCase()})
            </span>
            <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap' }}>
              <button
                onClick={() => setStatsHumansOnly(v => !v)}
                style={{
                  background: statsHumansOnly ? 'rgba(34,197,94,0.12)' : 'var(--bg-surface-0)',
                  color: statsHumansOnly ? 'var(--state-live)' : 'var(--accent-primary)',
                  border: `1px solid ${statsHumansOnly ? 'var(--state-live)' : 'var(--accent-primary)'}`,
                  borderRadius: 'var(--radius-sm)',
                  padding: '4px 10px',
                  fontSize: '11px',
                  fontFamily: 'var(--font-mono)',
                  fontWeight: 700,
                  cursor: 'pointer',
                }}
              >
                {statsHumansOnly ? '● REAL HUMANS ONLY' : '● ALL TRAFFIC (INC. BOTS)'}
              </button>
              {[{ id: '1d', label: '24H' }, { id: '7d', label: '7D' }, { id: '30d', label: '30D' }, { id: '90d', label: '90D' }].map(r => (
                <button
                  key={r.id}
                  onClick={() => setStatsRange(r.id)}
                  style={{
                    background: statsRange === r.id ? 'var(--bg-surface-2)' : 'var(--bg-surface-0)',
                    color: statsRange === r.id ? 'var(--accent-primary)' : 'var(--text-secondary)',
                    border: '1px solid',
                    borderColor: statsRange === r.id ? 'var(--accent-primary)' : 'var(--border-subtle)',
                    borderRadius: 'var(--radius-sm)',
                    padding: '4px 10px',
                    fontSize: '11px',
                    fontFamily: 'var(--font-mono)',
                    fontWeight: 600,
                    cursor: 'pointer',
                  }}
                >
                  {r.label}
                </button>
              ))}
              <button
                onClick={() => {
                  if (!platStats) return
                  const rows = [['date', 'pageviews', 'unique_visitors']]
                  for (const d of platStats.by_day || []) rows.push([d.date, d.pageviews, d.unique_visitors])
                  const blob = new Blob([rows.map(r => r.join(',')).join('\n')], { type: 'text/csv;charset=utf-8;' })
                  const url = URL.createObjectURL(blob)
                  const a = document.createElement('a')
                  a.href = url
                  a.download = `geohost-platform-analytics-${statsRange}.csv`
                  a.click()
                  URL.revokeObjectURL(url)
                }}
                disabled={!platStats}
                className="btn-secondary"
                style={{ padding: '4px 10px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}
              >
                ↓ CSV
              </button>
              <button onClick={() => loadPlatformAnalytics(statsRange)} className="btn-secondary" style={{ padding: '4px 10px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>↻ Refresh</button>
            </div>
          </div>

          {loading && !platStats ? (
            <div className="inst-panel" style={{ padding: '32px', textAlign: 'center', fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-tertiary)' }}>Aggregating platform metrics...</div>
          ) : platStats && (
            <>
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(170px, 1fr))', gap: '12px' }}>
                <div className="inst-panel" style={{ padding: '14px' }}>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PLATFORM PAGEVIEWS</div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>
                    {platStats.total_pageviews}<GrowthPill pct={platStats.views_growth_pct} />
                  </div>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>prev: {platStats.prev_pageviews} · avg {platStats.avg_daily_views}/day</div>
                </div>
                <div className="inst-panel" style={{ padding: '14px' }}>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>UNIQUE VISITORS</div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, color: 'var(--state-live)', marginTop: '4px' }}>
                    {platStats.unique_visitors}<GrowthPill pct={platStats.visitors_growth_pct} />
                  </div>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>{platStats.pages_per_visitor} pages/visitor</div>
                </div>
                <div className="inst-panel" style={{ padding: '14px' }}>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>USERS</div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>{platStats.total_users}</div>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--state-live)' }}>+{platStats.new_users_period} new in period</div>
                </div>
                <div className="inst-panel" style={{ padding: '14px' }}>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PROJECTS &amp; SECURITY</div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>{platStats.total_projects}</div>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--accent-primary)' }}>avg scan score: {platStats.avg_scan_score}/100</div>
                </div>
                <div className="inst-panel" style={{ padding: '14px' }}>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>DEPLOY SUCCESS RATE</div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, color: platStats.success_rate_pct >= 80 ? 'var(--state-live)' : 'var(--accent-primary)', marginTop: '4px' }}>{platStats.success_rate_pct}%</div>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>{platStats.succeeded_deploys}/{platStats.total_deployments} OK · avg {Math.round((platStats.avg_build_ms || 0) / 1000)}s</div>
                </div>
                <div className="inst-panel" style={{ padding: '14px' }}>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PEAK TRAFFIC</div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '16px', fontWeight: 700, color: 'var(--accent-primary)', marginTop: '6px' }}>{platStats.peak_day || '—'}</div>
                  <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>{platStats.peak_day_views} views · peak {String(platStats.peak_hour ?? 0).padStart(2, '0')}:00 UTC</div>
                </div>
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(360px, 1fr))', gap: '16px' }}>
                <div className="inst-panel">
                  <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>PLATFORM TRAFFIC TREND</div>
                  <TimeSeriesChart data={platStats.by_day || []} />
                </div>
                <div className="inst-panel">
                  <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>DAILY DEPLOYMENTS (OK vs FAILED)</div>
                  <StackedDeployChart data={platStats.deploys_by_day || []} />
                </div>
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: '16px' }}>
                <div className="inst-panel">
                  <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>PROJECTS BY STATUS</div>
                  <DonutChart items={platStats.projects_by_status || []} />
                </div>
                <div className="inst-panel">
                  <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>PROJECTS BY RUNTIME</div>
                  <DonutChart items={platStats.projects_by_type || []} />
                </div>
                <div className="inst-panel">
                  <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>GLOBAL DEVICES</div>
                  <DonutChart items={platStats.by_device || []} />
                </div>
              </div>

              <div className="inst-panel">
                <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '6px' }}>HOURLY PLATFORM TRAFFIC (00–23 UTC)</div>
                <HourlyBarChart data={platStats.by_hour || []} peakHour={platStats.peak_hour ?? 0} />
              </div>

              <div className="inst-table-container">
                <div style={{ padding: '12px 14px', borderBottom: '1px solid var(--border-subtle)', fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>
                  TOP PROJECTS LEADERBOARD ({platStats.top_projects?.length || 0})
                </div>
                <table className="inst-table">
                  <thead>
                    <tr><th>Subdomain</th><th>Type</th><th>Status</th><th>Score</th><th>Pageviews</th><th>Unique Visitors</th><th>Links</th></tr>
                  </thead>
                  <tbody>
                    {(platStats.top_projects || []).length === 0 ? (
                      <tr><td colSpan={7} style={{ textAlign: 'center', color: 'var(--text-tertiary)', padding: '20px', fontFamily: 'var(--font-mono)' }}>No projects found.</td></tr>
                    ) : (platStats.top_projects || []).map(p => (
                      <tr key={p.project_id}>
                        <td style={{ fontFamily: 'var(--font-mono)', fontWeight: 700 }}>{p.subdomain}</td>
                        <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', textTransform: 'uppercase' }}>{p.project_type}</td>
                        <td><StatusBadge status={p.status} /></td>
                        <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{p.scan_score}/100</td>
                        <td style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--accent-primary)', fontWeight: 700 }}>{p.pageviews}</td>
                        <td style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--state-live)' }}>{p.unique_visitors}</td>
                        <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                          <Link to={`/analytics?project_id=${p.project_id}`} style={{ color: 'var(--accent-primary)', marginRight: '10px' }}>Analytics →</Link>
                          <a href={`https://${p.subdomain}.geohost.site/`} target="_blank" rel="noreferrer" style={{ color: 'var(--text-secondary)' }}>Live ↗</a>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: '16px' }}>
                <div className="inst-panel">
                  <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>REAL HUMANS VS BOTS ({platStats.real_human_pct}% HUMAN)</div>
                  <DonutChart items={platStats.by_traffic_class || []} />
                </div>
                <HorizontalBreakdown title="Top Bots & AI Crawlers" items={platStats.top_bots || []} emptyText="No bots or AI crawlers detected yet." />
                <div className="inst-panel">
                  <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>BEHAVIORAL ENGAGEMENT</div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', flexDirection: 'column', gap: '6px' }}>
                    <div>Bounce Rate: <strong>{platStats.bounce_rate_pct}%</strong></div>
                    <div>Engaged Sessions: <strong style={{ color: 'var(--state-live)' }}>{platStats.engagement_rate_pct}%</strong></div>
                    <div>Avg Session Dwell: <strong>{FormatDuration(platStats.avg_session_sec)}</strong></div>
                    <div>Avg Scroll Depth: <strong style={{ color: 'var(--accent-primary)' }}>{platStats.avg_scroll_pct}%</strong> ({platStats.js_verified_count} JS-verified)</div>
                    <div>AI Crawler Hits: <strong style={{ color: '#a78bfa' }}>{platStats.ai_crawler_hits}</strong></div>
                  </div>
                </div>
              </div>

              <div className="inst-panel">
                <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', fontWeight: 600, marginBottom: '10px' }}>GLOBAL AUDIENCE COHORT (DAY × HOUR UTC)</div>
                <DayHourHeatmap cells={platStats.day_hour_heatmap || []} />
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: '16px' }}>
                <HorizontalBreakdown title="Acquisition Channels" items={platStats.by_channel || []} mono={false} />
                <HorizontalBreakdown title="UTM Sources" items={platStats.top_utm_sources || []} emptyText="No UTM-tagged traffic yet." />
                <HorizontalBreakdown title="Languages / Locales" items={platStats.by_locale || []} />
                <HorizontalBreakdown title="Global Countries" items={platStats.by_country || []} />
                <HorizontalBreakdown title="Global Referrers" items={platStats.by_referrer || []} />
                <HorizontalBreakdown title="Browsers" items={platStats.by_browser || []} mono={false} />
                <HorizontalBreakdown title="Operating Systems" items={platStats.by_os || []} mono={false} />
                <HorizontalBreakdown title="Top Security & Audit Events" items={platStats.top_audit_actions || []} />
              </div>
            </>
          )}
        </div>
      ) : tab === 'health' ? (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
            <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>
              LIVE INFRASTRUCTURE &amp; RUNTIME TELEMETRY
            </span>
            <div style={{ display: 'flex', gap: '8px' }}>
              <button
                onClick={async () => {
                  const res = await fetch('/admin/docker-prune', { method: 'POST', credentials: 'include' })
                  const data = await res.json().catch(() => ({}))
                  if (res.ok) {
                    setToast({ type: 'success', message: `Pruned ${data.removed_tags || 0} old release image(s) + dangling layers.` })
                    loadSystemHealth()
                  } else {
                    setToast({ type: 'error', message: data.error || 'Prune failed' })
                  }
                }}
                className="btn-secondary"
                style={{ padding: '4px 10px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}
              >
                Reclaim Old Images
              </button>
              <button onClick={loadSystemHealth} className="btn-secondary" style={{ padding: '4px 10px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
                ↻ Refresh
              </button>
            </div>
          </div>
          {loading || !sysHealth ? (
            <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-tertiary)' }}>
              {error || 'Loading telemetry...'}
            </div>
          ) : (() => {
            const fmtGB = (b) => `${((b || 0) / (1024 ** 3)).toFixed(2)} GB`
            const fmtMB = (b) => `${((b || 0) / (1024 ** 2)).toFixed(1)} MB`
            const pct = (u, t) => (t > 0 ? Math.min(100, Math.round((u / t) * 100)) : 0)
            const memPct = pct(sysHealth.memory?.used_bytes, sysHealth.memory?.total_bytes)
            const swapPct = pct(sysHealth.memory?.swap_used_bytes, sysHealth.memory?.swap_total_bytes)
            const diskPct = pct(sysHealth.disk?.used_bytes, sysHealth.disk?.total_bytes)
            const caps = sysHealth.docker?.capabilities || {}
            return (
              <>
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '12px' }}>
                  {[
                    { label: 'MEMORY (RAM)', val: `${memPct}%`, sub: `${fmtGB(sysHealth.memory?.used_bytes)} / ${fmtGB(sysHealth.memory?.total_bytes)}`, p: memPct },
                    { label: 'SWAP', val: `${swapPct}%`, sub: `${fmtGB(sysHealth.memory?.swap_used_bytes)} / ${fmtGB(sysHealth.memory?.swap_total_bytes)}`, p: swapPct },
                    { label: 'DISK (/)', val: `${diskPct}%`, sub: `${fmtGB(sysHealth.disk?.used_bytes)} / ${fmtGB(sysHealth.disk?.total_bytes)}`, p: diskPct },
                    { label: 'LOAD AVG (1/5/15m)', val: sysHealth.load_avg || 'n/a', sub: `${sysHealth.go?.num_cpu || 1} vCPU · ${sysHealth.go?.goroutines || 0} goroutines`, p: null },
                  ].map(card => (
                    <div key={card.label} className="inst-panel">
                      <div style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-tertiary)', fontWeight: 600 }}>{card.label}</div>
                      <div style={{ fontFamily: 'var(--font-mono)', fontSize: '20px', fontWeight: 700, marginTop: '4px' }}>{card.val}</div>
                      <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', marginTop: '4px' }}>{card.sub}</div>
                      {card.p !== null && (
                        <div style={{ height: '5px', background: 'var(--bg-surface-2)', borderRadius: '3px', overflow: 'hidden', marginTop: '8px' }}>
                          <div style={{ width: `${card.p}%`, height: '100%', background: card.p > 85 ? 'var(--state-danger)' : card.p > 65 ? 'var(--accent-primary)' : 'var(--state-live)' }} />
                        </div>
                      )}
                    </div>
                  ))}
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(300px, 1fr))', gap: '12px' }}>
                  <div className="inst-panel">
                    <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600, marginBottom: '10px' }}>SYSTEMD SERVICES</div>
                    <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '8px' }}>
                      {Object.entries(sysHealth.services || {}).map(([name, state]) => (
                        <div key={name} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                          <span>{name}</span>
                          <span style={{ color: state === 'active' ? 'var(--state-live)' : 'var(--state-danger)', fontWeight: 700 }}>
                            ● {state}
                          </span>
                        </div>
                      ))}
                    </div>
                  </div>

                  <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', flexDirection: 'column', gap: '6px' }}>
                    <div style={{ fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600, marginBottom: '4px' }}>RUNTIME, DOCKER &amp; BACKUPS</div>
                    <div>Sandbox: <strong>{caps.active_runtime || 'none'}</strong> · gVisor: <strong>{caps.gvisor_available ? 'ON' : 'OFF'}</strong> · BuildKit: <strong>{caps.buildkit_available ? 'ON' : 'OFF'}</strong></div>
                    <div>Containers running: <strong>{sysHealth.docker?.running_containers ?? 0}</strong> · Images: <strong>{sysHealth.docker?.image_count ?? 0}</strong></div>
                    <div>SQLite DB: <strong>{fmtMB(sysHealth.database?.db_bytes)}</strong> · WAL: <strong>{fmtMB(sysHealth.database?.wal_bytes)}</strong></div>
                    <div>Latest backup: <strong>{sysHealth.database?.latest_backup || 'none'}</strong>{sysHealth.database?.latest_backup_age_hrs >= 0 ? ` (${sysHealth.database.latest_backup_age_hrs.toFixed(1)}h ago)` : ''}</div>
                    <div>Go: <strong>{sysHealth.go?.version}</strong> · Heap: <strong>{fmtMB(sysHealth.go?.heap_alloc)}</strong> · Uptime: <strong>{Math.floor((sysHealth.uptime_seconds || 0) / 60)}m</strong></div>
                  </div>
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(300px, 1fr))', gap: '12px' }}>
                  <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', flexDirection: 'column', gap: '6px' }}>
                    <div style={{ fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600, marginBottom: '4px' }}>BLAST-RADIUS PSI ADMISSION CONTROL</div>
                    <div>
                      Builds:{' '}
                      <strong style={{ color: sysHealth.pressure?.admit_builds ? 'var(--state-live)' : 'var(--state-danger)' }}>
                        {sysHealth.pressure?.admit_builds ? 'ADMITTING' : 'SHEDDING'}
                      </strong>
                      {' '}· Disk free: <strong>{sysHealth.pressure?.disk_free_mb ?? 0} MB</strong>
                    </div>
                    <div>Memory stall: some <strong>{Number(sysHealth.pressure?.mem_some_avg10 ?? 0).toFixed(2)}%</strong> · full <strong>{Number(sysHealth.pressure?.mem_full_avg10 ?? 0).toFixed(2)}%</strong></div>
                    <div>CPU stall (avg10): <strong>{Number(sysHealth.pressure?.cpu_some_avg10 ?? 0).toFixed(2)}%</strong></div>
                    <div style={{ fontSize: '11px', color: 'var(--text-tertiary)' }}>{sysHealth.pressure?.admission_reason}</div>
                  </div>

                  {sysHealth.runsc_checkpoint_probe && (
                    <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', flexDirection: 'column', gap: '6px' }}>
                      <div style={{ fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600, marginBottom: '4px' }}>gVisor CHECKPOINT SPIKE (ARM64)</div>
                      <div>runsc: <strong>{sysHealth.runsc_checkpoint_probe.version}</strong></div>
                      <div>Cold boot: <strong>{sysHealth.runsc_checkpoint_probe.cold_boot_ms}ms</strong> · Checkpoint: <strong>{sysHealth.runsc_checkpoint_probe.checkpoint_ms}ms</strong> ({sysHealth.runsc_checkpoint_probe.checkpoint_size_mb} MB)</div>
                      <div style={{ fontSize: '11px', color: 'var(--text-tertiary)' }}>{sysHealth.runsc_checkpoint_probe.note}</div>
                    </div>
                  )}
                </div>

                {clusterInfo && (
                  <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                    <div style={{ fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600, marginBottom: '8px' }}>
                      MULTI-REGION CLUSTER NODES ({clusterInfo.nodes?.length || 0}) · Worker Join Token:{' '}
                      <strong style={{ color: clusterInfo.token_configured ? 'var(--state-live)' : 'var(--accent-primary)' }}>
                        {clusterInfo.token_configured ? 'CONFIGURED' : 'SET GEOHOST_AGENT_TOKEN IN .env'}
                      </strong>
                    </div>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '6px', marginBottom: '8px' }}>
                      {(clusterInfo.nodes || []).map(n => (
                        <div key={n.node_id} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: '8px' }}>
                          <span><strong>{n.node_id}</strong> ({n.region} · {n.role} · {n.arch}) · gVisor: <strong>{n.gvisor_available ? 'ON' : 'OFF'}</strong></span>
                          <span style={{ color: n.status === 'healthy' ? 'var(--state-live)' : 'var(--state-danger)', fontWeight: 700 }}>● {n.status}</span>
                        </div>
                      ))}
                    </div>
                    <pre style={{ margin: 0, padding: '8px', background: '#0b0b0a', borderRadius: 'var(--radius-sm)', fontSize: '10px', overflowX: 'auto' }}>{clusterInfo.join_command}</pre>
                  </div>
                )}

                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(300px, 1fr))', gap: '12px' }}>
                  <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                      <span style={{ fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>
                        LIVE ALERTING ENGINE ·{' '}
                        <strong style={{ color: alertsInfo?.webhook_configured ? 'var(--state-live)' : 'var(--text-tertiary)' }}>
                          {alertsInfo?.webhook_configured ? 'WEBHOOK ON' : 'NOT SET'}
                        </strong>
                      </span>
                      <button
                        className="btn-secondary"
                        disabled={opsBusy}
                        style={{ padding: '4px 10px', fontSize: '11px' }}
                        onClick={async () => {
                          setOpsBusy(true)
                          try {
                            const r = await fetch('/admin/alerts/test', { method: 'POST', credentials: 'include' })
                            const d = await r.json().catch(() => ({}))
                            if (!r.ok || !d.delivered) throw new Error(d.last_error || d.error || 'Webhook test failed')
                            setToast({ type: 'success', message: 'Test alert delivered to webhook.' })
                            loadSystemHealth()
                          } catch (err) {
                            setToast({ type: 'error', message: err.message })
                          } finally {
                            setOpsBusy(false)
                          }
                        }}
                      >
                        Send Test Alert
                      </button>
                    </div>
                    <div>Active alerts: <strong style={{ color: (alertsInfo?.active?.length || 0) > 0 ? 'var(--state-danger)' : 'var(--state-live)' }}>{alertsInfo?.active?.length ?? 0}</strong> · History: <strong>{alertsInfo?.history?.length ?? 0}</strong></div>
                    {(alertsInfo?.active || []).map(a => (
                      <div key={a.key} className="inst-panel-inset" style={{ fontSize: '11px' }}>
                        <strong style={{ color: a.severity === 'critical' ? 'var(--state-danger)' : 'var(--state-warning)' }}>[{a.severity.toUpperCase()}] {a.title}</strong>
                        <div style={{ color: 'var(--text-secondary)' }}>{a.detail}</div>
                      </div>
                    ))}
                  </div>

                  <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                      <span style={{ fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>
                        OFF-SITE ENCRYPTED BACKUPS ·{' '}
                        <strong style={{ color: backupsInfo?.s3_replication_configured ? 'var(--state-live)' : 'var(--text-tertiary)' }}>
                          {backupsInfo?.s3_replication_configured ? 'B2/S3 ON' : 'LOCAL ONLY'}
                        </strong>
                      </span>
                      <div style={{ display: 'flex', gap: '6px' }}>
                        <a href="/admin/backups/download?name=latest" className="btn-secondary" style={{ padding: '4px 10px', fontSize: '11px', textDecoration: 'none' }}>↓ .enc</a>
                        <button
                          className="btn-primary"
                          disabled={opsBusy || !backupsInfo?.s3_replication_configured}
                          style={{ padding: '4px 10px', fontSize: '11px' }}
                          onClick={async () => {
                            setOpsBusy(true)
                            try {
                              const r = await fetch('/admin/backups/replicate', { method: 'POST', credentials: 'include' })
                              const d = await r.json().catch(() => ({}))
                              if (!r.ok) throw new Error(d.error || 'Replication failed')
                              setToast({ type: 'success', message: `Uploaded ${d.object_key} (${d.encrypted_bytes} bytes)` })
                            } catch (err) {
                              setToast({ type: 'error', message: err.message })
                            } finally {
                              setOpsBusy(false)
                            }
                          }}
                        >
                          ↑ Replicate Now
                        </button>
                      </div>
                    </div>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
                      {(backupsInfo?.backups || []).slice(0, 4).map(b => (
                        <div key={b.name} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', fontSize: '11px', gap: '8px' }}>
                          <span>{b.name}</span>
                          <span style={{ color: 'var(--text-secondary)' }}>{(b.size_bytes / 1024).toFixed(1)} KB {b.has_checksum ? '· SHA256 ✓' : ''}</span>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>

                <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: promText ? '8px' : 0 }}>
                    <span style={{ fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>PROMETHEUS METRICS SNAPSHOT (/admin/metrics)</span>
                    <button
                      className="btn-secondary"
                      style={{ padding: '4px 10px', fontSize: '11px' }}
                      onClick={async () => {
                        if (promText) { setPromText(''); return }
                        const r = await fetch('/admin/metrics', { credentials: 'include' })
                        if (r.ok) setPromText(await r.text())
                        else setToast({ type: 'error', message: 'Failed to load Prometheus metrics' })
                      }}
                    >
                      {promText ? 'Hide Metrics' : 'Load Live Metrics'}
                    </button>
                  </div>
                  {promText && (
                    <pre style={{ margin: 0, padding: '10px', background: '#0b0b0a', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)', fontSize: '10px', maxHeight: '260px', overflow: 'auto' }}>{promText}</pre>
                  )}
                </div>
              </>
            )
          })()}
        </div>
      ) : tab === 'audit' ? (
        <div className="inst-table-container">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', padding: '12px 14px', borderBottom: '1px solid var(--border-subtle)', background: 'var(--bg-surface-1)' }}>
            <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>
              SECURITY &amp; LIFECYCLE AUDIT LOG ({auditLogs.length} EVENTS)
            </span>
            <button onClick={loadAuditLogs} className="btn-secondary" style={{ padding: '4px 10px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
              ↻ Refresh
            </button>
          </div>
          <table className="inst-table">
            <thead>
              <tr>
                <th>Timestamp</th>
                <th>Action</th>
                <th>Project ID</th>
                <th>Actor ID</th>
                <th>Metadata</th>
              </tr>
            </thead>
            <tbody>
              {loading ? (
                <tr><td colSpan={5} style={{ textAlign: 'center', color: 'var(--text-tertiary)', padding: '24px', fontFamily: 'var(--font-mono)' }}>Loading audit events...</td></tr>
              ) : auditLogs.length === 0 ? (
                <tr><td colSpan={5} style={{ textAlign: 'center', color: 'var(--text-tertiary)', padding: '24px', fontFamily: 'var(--font-mono)' }}>No audit events recorded yet.</td></tr>
              ) : auditLogs.map(entry => (
                <tr key={entry.id}>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)', whiteSpace: 'nowrap' }}>
                    {new Date(entry.created_at).toLocaleString()}
                  </td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', fontWeight: 600, color: entry.action.includes('reject') || entry.action.includes('delete') || entry.action.includes('fail') ? 'var(--state-danger)' : entry.action.includes('live') || entry.action.includes('approve') || entry.action.includes('verified') ? 'var(--state-live)' : 'var(--accent-primary)' }}>
                    {entry.action}
                  </td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{entry.project_id ? `#${entry.project_id}` : '—'}</td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{entry.actor_id ? `user:${entry.actor_id}` : 'system'}</td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', wordBreak: 'break-word' }}>{entry.metadata || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
      /* Dual Pane Layout */
      <div style={{
        display: 'grid',
        gridTemplateColumns: '320px 1fr',
        gap: '16px',
        minHeight: 'calc(100vh - 180px)',
      }}>
        {/* Left Pane: Triage Queue */}
        <div style={{
          background: 'var(--bg-surface-0)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-md)',
          display: 'flex',
          flexDirection: 'column',
          overflow: 'hidden',
        }}>
          <div style={{
            padding: '12px 14px',
            borderBottom: '1px solid var(--border-subtle)',
            fontSize: '11px',
            fontFamily: 'var(--font-mono)',
            color: 'var(--text-tertiary)',
            textTransform: 'uppercase',
            fontWeight: 600,
          }}>
            QUEUE // {tab.toUpperCase()} ({projects.length})
          </div>

          <div style={{ flex: 1, overflowY: 'auto' }}>
            {loading ? (
              <div style={{ padding: '24px', textAlign: 'center', color: 'var(--text-tertiary)', fontSize: '12px', fontFamily: 'var(--font-mono)' }}>
                Polling queue...
              </div>
            ) : projects.length === 0 ? (
              <div style={{ padding: '24px', textAlign: 'center', color: 'var(--text-tertiary)', fontSize: '12px', fontFamily: 'var(--font-mono)' }}>
                No {tab} projects in queue.
              </div>
            ) : (
              projects.map(p => {
                const isSelected = selectedProject?.id === p.id
                return (
                  <div
                    key={p.id}
                    onClick={() => selectProject(p)}
                    style={{
                      padding: '12px 14px',
                      borderBottom: '1px solid var(--border-subtle)',
                      cursor: 'pointer',
                      background: isSelected ? 'var(--bg-surface-2)' : 'transparent',
                      borderLeft: isSelected ? '3px solid var(--accent-primary)' : '3px solid transparent',
                      transition: 'background 0.12s ease',
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '4px' }}>
                      <span style={{
                        fontFamily: 'var(--font-mono)',
                        fontWeight: 600,
                        fontSize: '13px',
                        color: 'var(--text-primary)',
                      }}>
                        {p.subdomain}
                      </span>
                      <span style={{
                        fontFamily: 'var(--font-mono)',
                        fontSize: '10px',
                        color: 'var(--text-tertiary)',
                      }}>
                        #{p.id}
                      </span>
                    </div>

                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
                      <span style={{
                        color: p.scan_score >= 85 ? 'var(--state-live)' : 'var(--state-warning)',
                        fontWeight: 600,
                      }}>
                        Score: {p.scan_score !== undefined ? `${p.scan_score}/100` : '100/100'}
                      </span>
                      <span style={{ color: 'var(--text-tertiary)' }}>
                        {p.created_at ? new Date(p.created_at).toLocaleDateString() : ''}
                      </span>
                    </div>
                  </div>
                )
              })
            )}
          </div>
        </div>

        {/* Right Pane: Diagnostic Inspection Console */}
        <div style={{
          background: 'var(--bg-surface-0)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-md)',
          padding: '20px',
          display: 'flex',
          flexDirection: 'column',
          gap: '16px',
          overflowY: 'auto',
        }}>
          {selectedProject ? (
            <>
              {/* Inspection Header */}
              <div style={{
                display: 'flex',
                alignItems: 'flex-start',
                justifyContent: 'space-between',
                paddingBottom: '16px',
                borderBottom: '1px solid var(--border-subtle)',
                flexWrap: 'wrap',
                gap: '12px',
              }}>
                <div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '10px', marginBottom: '4px' }}>
                    <h2 style={{ fontFamily: 'var(--font-mono)', fontSize: '20px', fontWeight: 600, margin: 0, color: 'var(--text-primary)' }}>
                      {selectedProject.subdomain}.geohost.site
                    </h2>
                    <StatusBadge status={selectedProject.status} />
                  </div>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>
                    Project ID: #{selectedProject.id} · Submitted: {selectedProject.created_at ? new Date(selectedProject.created_at).toLocaleString() : 'N/A'}
                  </div>
                  {selectedProject.status === 'rejected' && selectedProject.rejection_reason && (
                    <div style={{
                      marginTop: '6px',
                      fontFamily: 'var(--font-mono)',
                      fontSize: '11px',
                      color: 'var(--state-danger)',
                      background: 'rgba(239, 68, 68, 0.08)',
                      padding: '4px 8px',
                      borderRadius: 'var(--radius-sm)',
                      display: 'inline-block',
                      border: '1px solid rgba(239, 68, 68, 0.2)',
                    }}>
                      REJECTION REASON: {selectedProject.rejection_reason}
                    </div>
                  )}
                </div>

                {/* Direct Action Buttons */}
                <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                  {selectedProject.status === 'pending' && (
                    <>
                      <button onClick={() => promptApprove(selectedProject)} className="btn-success">
                        Approve
                      </button>
                      <button onClick={() => promptReject(selectedProject)} className="btn-danger">
                        Reject
                      </button>
                    </>
                  )}

                  {selectedProject.status === 'approved' && (
                    <>
                      <a
                        href={`https://${selectedProject.subdomain}.geohost.site`}
                        target="_blank"
                        rel="noreferrer"
                        className="btn-primary"
                        style={{ padding: '6px 14px', fontSize: '12px' }}
                      >
                        Open Live ↗
                      </a>
                      <button onClick={() => promptSuspend(selectedProject)} className="btn-secondary" style={{ color: 'var(--state-warning)' }}>
                        Suspend
                      </button>
                      <button onClick={() => promptReject(selectedProject)} className="btn-danger">
                        ✕ Revoke / Reject
                      </button>
                    </>
                  )}

                  {selectedProject.status === 'suspended' && (
                    <>
                      <button onClick={() => promptUnsuspend(selectedProject)} className="btn-success">
                        Unsuspend
                      </button>
                      <button onClick={() => promptReject(selectedProject)} className="btn-danger">
                        Reject
                      </button>
                    </>
                  )}

                  {selectedProject.status === 'rejected' && (
                    <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                      <span style={{
                        fontFamily: 'var(--font-mono)',
                        fontSize: '11px',
                        color: 'var(--text-tertiary)',
                        background: 'var(--bg-surface-2)',
                        padding: '6px 10px',
                        borderRadius: 'var(--radius-sm)',
                        border: '1px solid var(--border-subtle)',
                        letterSpacing: '0.04em',
                      }}>
                        FILES PURGED · REQUIRES RE-DEPLOYMENT
                      </span>
                      <button onClick={() => promptDelete(selectedProject)} className="btn-danger">
                        Purge Record
                      </button>
                    </div>
                  )}
                </div>
              </div>

              {/* Sentry-Style Security Diagnostic Panel */}
              <div style={{
                background: 'var(--bg-surface-1)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-sm)',
                padding: '14px 16px',
              }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '10px' }}>
                  <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', fontWeight: 600, color: 'var(--text-secondary)' }}>
                    SECURITY AUDIT FINDINGS & HEURISTICS
                  </span>
                  <span style={{
                    fontFamily: 'var(--font-mono)',
                    fontSize: '11px',
                    fontWeight: 600,
                    color: selectedProject.scan_score >= 85 ? 'var(--state-live)' : 'var(--state-warning)',
                  }}>
                    SCORE: {selectedProject.scan_score !== undefined ? `${selectedProject.scan_score}/100` : '100/100'}
                  </span>
                </div>

                {scanReportObj?.findings && scanReportObj.findings.length > 0 ? (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                    {scanReportObj.findings.map((f, i) => (
                      <div key={i} style={{
                        background: 'var(--bg-surface-0)',
                        border: '1px solid var(--border-subtle)',
                        borderRadius: 'var(--radius-sm)',
                        padding: '8px 12px',
                        fontSize: '12px',
                        fontFamily: 'var(--font-mono)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                      }}>
                        <span style={{
                          color: f.severity === 'critical' ? 'var(--state-danger)' : 'var(--state-warning)',
                          fontWeight: 600,
                        }}>
                          [{f.severity?.toUpperCase() || 'INFO'}] {f.rule_name || f.message}
                        </span>
                        <span style={{ color: 'var(--text-tertiary)', fontSize: '11px' }}>
                          {f.file_path || 'payload'}
                        </span>
                      </div>
                    ))}
                  </div>
                ) : (
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--state-live)' }}>
                    0 security vulnerabilities or suspicious heuristics flagged.
                  </div>
                )}
              </div>

              {/* Manifest & Sandboxed Preview Split */}
              <div style={{
                display: 'grid',
                gridTemplateColumns: '260px 1fr',
                gap: '16px',
                flex: 1,
              }}>
                {/* File Tree Manifest */}
                <div style={{
                  background: 'var(--bg-surface-1)',
                  border: '1px solid var(--border-subtle)',
                  borderRadius: 'var(--radius-sm)',
                  padding: '12px',
                  display: 'flex',
                  flexDirection: 'column',
                }}>
                  <div style={{
                    fontFamily: 'var(--font-mono)',
                    fontSize: '11px',
                    fontWeight: 600,
                    color: 'var(--text-secondary)',
                    marginBottom: '8px',
                    textTransform: 'uppercase',
                  }}>
                    Archive Manifest ({fileList.length} files)
                  </div>
                  <div style={{ flex: 1, overflowY: 'auto' }}>
                    {selectedProject.project_type === 'dynamic' ? (
                      <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', display: 'flex', flexDirection: 'column', gap: '8px', padding: '4px 0' }}>
                        <div style={{ color: 'var(--accent-primary)', fontWeight: 600 }}>DYNAMIC CONTAINER IMAGE</div>
                        <div>Image: <code>{selectedProject.storage_path || 'building...'}</code></div>
                        <div>Container: <code>{selectedProject.runtime_container_id || 'stopped'}</code></div>
                        <div>Port: <code>{selectedProject.runtime_port || 0}</code> → <code>{selectedProject.container_port || 3000}</code></div>
                        <div>Status: <strong>{selectedProject.runtime_status || 'unknown'}</strong></div>
                      </div>
                    ) : fileList.length > 0 ? (
                      fileList.map((file, idx) => (
                        <div key={idx} style={{
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          padding: '4px 0',
                          borderBottom: '1px solid var(--border-subtle)',
                          fontFamily: 'var(--font-mono)',
                          fontSize: '11px',
                          color: 'var(--text-secondary)',
                        }}>
                          <span style={{ wordBreak: 'break-all' }}>{file.name || file.path}</span>
                          <span style={{ color: 'var(--text-tertiary)', marginLeft: '8px', flexShrink: 0 }}>
                            {(file.size / 1024).toFixed(1)} KB
                          </span>
                        </div>
                      ))
                    ) : (
                      <div style={{ fontSize: '11px', color: 'var(--text-tertiary)', fontFamily: 'var(--font-mono)', padding: '8px 0' }}>
                        No files in archive.
                      </div>
                    )}
                  </div>
                </div>

                {/* Sandboxed Live Preview */}
                <div style={{
                  background: 'var(--bg-surface-1)',
                  border: '1px solid var(--border-subtle)',
                  borderRadius: 'var(--radius-sm)',
                  display: 'flex',
                  flexDirection: 'column',
                  overflow: 'hidden',
                }}>
                  <div style={{
                    padding: '8px 12px',
                    background: 'var(--bg-surface-2)',
                    borderBottom: '1px solid var(--border-subtle)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    fontFamily: 'var(--font-mono)',
                    fontSize: '11px',
                    color: 'var(--text-tertiary)',
                  }}>
                    <span>{selectedProject.project_type === 'dynamic' ? '[ LIVE CONTAINER LOGS & SYNTHETIC PROBE ]' : '[ SANDBOXED PREVIEW // ISOLATED CONTEXT ]'}</span>
                    <span style={{ color: 'var(--accent-primary)' }}>{selectedProject.project_type === 'dynamic' ? 'zero untrusted JS in /admin' : 'sandbox="allow-scripts"'}</span>
                  </div>
                  <div style={{ flex: 1, minHeight: '340px', background: '#000' }}>
                    {selectedProject.status === 'rejected' ? (
                      <div style={{
                        display: 'flex',
                        flexDirection: 'column',
                        alignItems: 'center',
                        justifyContent: 'center',
                        height: '100%',
                        minHeight: '340px',
                        color: 'var(--text-tertiary)',
                        fontFamily: 'var(--font-mono)',
                        fontSize: '12px',
                        gap: '8px',
                        padding: '20px',
                        textAlign: 'center',
                      }}>
                        <span style={{ color: 'var(--state-danger)', fontWeight: 600, letterSpacing: '0.04em' }}>
                          [ ASSETS PERMANENTLY PURGED ]
                        </span>
                        <span style={{ color: 'var(--text-secondary)', maxWidth: '360px' }}>
                          Deployment files were wiped from storage upon rejection. A new zip package must be submitted to undergo pre-flight security inspection.
                        </span>
                      </div>
                    ) : selectedProject.project_type === 'dynamic' ? (
                      <div style={{
                        display: 'flex',
                        flexDirection: 'column',
                        height: '100%',
                        minHeight: '340px',
                        padding: '14px',
                        gap: '12px',
                        background: '#0b0b0a',
                        fontFamily: 'var(--font-mono)',
                        fontSize: '12px',
                      }}>
                        <div style={{
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          flexWrap: 'wrap',
                          gap: '8px',
                          padding: '10px 12px',
                          background: 'var(--bg-surface-1)',
                          border: `1px solid ${dynInspect?.probe?.ok ? 'var(--state-live)' : dynInspect?.probe?.checked_at ? 'var(--accent-primary)' : 'var(--border-subtle)'}`,
                          borderRadius: 'var(--radius-sm)',
                        }}>
                          <div>
                            <div style={{ fontWeight: 700, fontSize: '11px', color: dynInspect?.probe?.ok ? 'var(--state-live)' : dynInspect?.probe?.checked_at ? 'var(--accent-primary)' : 'var(--text-tertiary)' }}>
                              {dynInspect?.probe?.ok ? '● SYNTHETIC PROBE HEALTHY' : dynInspect?.probe?.checked_at ? '● SYNTHETIC PROBE DEGRADED' : '○ CLICK "RUN LIVE PROBE" TO CHECK ROUTES & ASSETS'}
                            </div>
                            <div style={{ color: 'var(--text-secondary)', fontSize: '11px', marginTop: '3px' }}>
                              {dynInspect?.probe?.summary || `Image ${selectedProject.storage_path || 'pending'} · ${selectedProject.runtime_status || 'stopped'}`}
                            </div>
                            {Array.isArray(dynInspect?.probe?.routes) && dynInspect.probe.routes.length > 0 && (
                              <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', marginTop: '6px' }}>
                                {dynInspect.probe.routes.map(rt => (
                                  <span key={rt.path} style={{
                                    fontSize: '10px',
                                    padding: '2px 6px',
                                    borderRadius: '3px',
                                    background: 'var(--bg-surface-2)',
                                    border: `1px solid ${rt.ok ? 'var(--state-live)' : 'var(--state-danger)'}`,
                                    color: rt.ok ? 'var(--state-live)' : 'var(--state-danger)',
                                  }}>
                                    {rt.path} → {rt.status || 'ERR'} ({rt.latency_ms}ms)
                                  </span>
                                ))}
                                {dynInspect.probe.assets_checked > 0 && (
                                  <span style={{
                                    fontSize: '10px',
                                    padding: '2px 6px',
                                    borderRadius: '3px',
                                    background: 'var(--bg-surface-2)',
                                    border: `1px solid ${dynInspect.probe.assets_failed > 0 ? 'var(--state-danger)' : 'var(--state-live)'}`,
                                    color: dynInspect.probe.assets_failed > 0 ? 'var(--state-danger)' : 'var(--state-live)',
                                  }}>
                                    assets: {dynInspect.probe.assets_checked - dynInspect.probe.assets_failed}/{dynInspect.probe.assets_checked} OK
                                  </span>
                                )}
                              </div>
                            )}
                          </div>
                          <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap' }}>
                            <button
                              onClick={() => loadDynamicInspect(selectedProject.id, true)}
                              disabled={dynLoading}
                              className="btn-secondary"
                              style={{ fontSize: '11px', padding: '5px 10px' }}
                            >
                              {dynLoading ? 'Probing...' : '↻ Run Live Probe'}
                            </button>
                            {selectedProject.status === 'approved' && (
                              <a href={`https://${selectedProject.subdomain}.geohost.site/`} target="_blank" rel="noreferrer" className="btn-primary" style={{ fontSize: '11px', padding: '5px 10px' }}>
                                Open Live ↗
                              </a>
                            )}
                          </div>
                        </div>

                        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: '220px' }}>
                          <div style={{ fontSize: '10px', color: 'var(--text-tertiary)', marginBottom: '4px', fontWeight: 600 }}>
                            CONTAINER STDOUT / STDERR (LAST 80 LINES)
                          </div>
                          <pre style={{
                            flex: 1,
                            margin: 0,
                            padding: '10px 12px',
                            background: '#050505',
                            border: '1px solid var(--border-subtle)',
                            borderRadius: 'var(--radius-sm)',
                            color: '#cbd5e1',
                            fontSize: '11px',
                            lineHeight: 1.45,
                            overflow: 'auto',
                            maxHeight: '300px',
                            whiteSpace: 'pre-wrap',
                            wordBreak: 'break-word',
                          }}>
                            {dynInspect?.logs || (dynLoading ? 'Loading container logs...' : 'No logs captured yet (container may be stopped).')}
                          </pre>
                        </div>
                      </div>
                    ) : (
                      <iframe
                        title="Sandboxed Deployment Preview"
                        src={`/admin/preview?project_id=${selectedProject.id}&path=index.html`}
                        sandbox="allow-scripts"
                        style={{
                          width: '100%',
                          height: '100%',
                          minHeight: '340px',
                          border: 'none',
                          display: 'block',
                        }}
                      />
                    )}
                  </div>
                </div>
              </div>
            </>
          ) : (
            <div style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              height: '100%',
              color: 'var(--text-tertiary)',
              fontFamily: 'var(--font-mono)',
              fontSize: '13px',
            }}>
              Select a project from the left queue to inspect.
            </div>
          )}
        </div>
      </div>
      )}
      <AdminDiagnosticsPanel onToast={setToast} />
    </div>
  )
}
