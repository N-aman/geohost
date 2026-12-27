import React, { useState, useEffect } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  GrowthPill,
  TimeSeriesChart,
  HourlyBarChart,
  DonutChart,
  HorizontalBreakdown,
} from '../components/AnalyticsCharts'

function exportProjectCSV(data, range) {
  if (!data) return
  const rows = [['date', 'pageviews', 'unique_visitors']]
  for (const d of data.by_day || []) rows.push([d.date, d.pageviews, d.unique_visitors])
  const csv = rows.map(r => r.join(',')).join('\n')
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `geohost-${data.subdomain || `project-${data.project_id}`}-analytics-${range}.csv`
  a.click()
  URL.revokeObjectURL(url)
}

export default function Analytics() {
  const [searchParams] = useSearchParams()
  const projectId = searchParams.get('project_id')

  const [data, setData] = useState(null)
  const [edgeMetrics, setEdgeMetrics] = useState(null)
  const [loading, setLoading] = useState(true)
  const [range, setRange] = useState('30d')
  const [error, setError] = useState('')

  useEffect(() => {
    if (!projectId) {
      setError('Project identifier missing in telemetry query string.')
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    fetch(`/my/analytics?project_id=${projectId}&range=${range}`, { credentials: 'include' })
      .then(res => {
        if (res.status === 403) throw new Error('Access restricted: Telemetry is strictly accessible to the project owner and platform administrators.')
        if (res.status === 401) throw new Error('Session authentication required to access edge telemetry.')
        if (!res.ok) throw new Error('Failed to retrieve telemetry events from edge cache.')
        return res.json()
      })
      .then(resData => {
        setData(resData)
        setLoading(false)
      })
      .catch(err => {
        setError(err.message)
        setLoading(false)
      })

    fetch(`/api/v1/projects/${projectId}/metrics`, { credentials: 'include' })
      .then(res => (res.ok ? res.json() : null))
      .then(m => setEdgeMetrics(m))
      .catch(() => {})
  }, [projectId, range])

  if (error) {
    return (
      <div className="inst-main" style={{ maxWidth: '640px' }}>
        <div className="inst-panel" style={{ textAlign: 'center', padding: '48px 24px' }}>
          <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--state-danger)', marginBottom: '8px' }}>// ACCESS_RESTRICTED</div>
          <h2 style={{ fontSize: '18px', fontWeight: 600, color: 'var(--text-primary)', margin: '0 0 8px 0' }}>Telemetry Authorization Notice</h2>
          <p style={{ fontSize: '13px', color: 'var(--text-secondary)', marginBottom: '24px', lineHeight: '1.6' }}>{error}</p>
          <Link to="/dashboard" className="btn-secondary">&larr; Back to My Sites</Link>
        </div>
      </div>
    )
  }

  return (
    <div className="inst-main">
      {/* Masthead */}
      <section className="inst-masthead">
        <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', flexWrap: 'wrap', gap: '16px' }}>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '6px' }}>
              <Link to="/dashboard" style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>&larr; MY SITES</Link>
              <span style={{ color: 'var(--border-muted)' }}>/</span>
              <Link to={`/projects/${projectId}`} style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)', fontWeight: 600 }}>
                {data?.subdomain || `PROJECT #${projectId}`}
              </Link>
              {data?.project_type && (
                <span style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-tertiary)', border: '1px solid var(--border-subtle)', padding: '1px 6px', borderRadius: '3px', textTransform: 'uppercase' }}>
                  {data.project_type}
                </span>
              )}
            </div>
            <h1 className="inst-title">Detailed Traffic &amp; Edge Analytics</h1>
            <p className="inst-subtitle">
              Cookieless HMAC-SHA256 visitor telemetry with period-over-period growth, hourly UTC distribution, referrers, browsers, OS &amp; live proxy latency.
            </p>
          </div>

          <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', alignItems: 'center' }}>
            {[{ id: '1d', label: '24H' }, { id: '7d', label: '7D' }, { id: '30d', label: '30D' }, { id: '90d', label: '90D' }].map(r => (
              <button
                key={r.id}
                onClick={() => setRange(r.id)}
                style={{
                  background: range === r.id ? 'var(--bg-surface-2)' : 'var(--bg-surface-0)',
                  color: range === r.id ? 'var(--accent-primary)' : 'var(--text-secondary)',
                  border: '1px solid',
                  borderColor: range === r.id ? 'var(--accent-primary)' : 'var(--border-subtle)',
                  borderRadius: 'var(--radius-sm)',
                  padding: '5px 12px',
                  fontSize: '11px',
                  fontFamily: 'var(--font-mono)',
                  fontWeight: 600,
                  cursor: 'pointer',
                }}
              >
                {r.label}
              </button>
            ))}
            <button onClick={() => exportProjectCSV(data, range)} disabled={!data} className="btn-secondary" style={{ padding: '5px 10px', fontSize: '11px', fontFamily: 'var(--font-mono)' }}>
              ↓ CSV
            </button>
          </div>
        </div>

        {/* Rich 6-Card KPI Strip */}
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: '12px', marginTop: '22px' }}>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PAGEVIEWS</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>
              {data ? data.total_pageviews : '0'}
              <GrowthPill pct={data?.views_growth_pct} />
            </div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>prev: {data?.prev_pageviews ?? 0}</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>UNIQUE VISITORS</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, color: 'var(--state-live)', marginTop: '4px' }}>
              {data ? data.unique_visitors : '0'}
              <GrowthPill pct={data?.visitors_growth_pct} />
            </div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>prev: {data?.prev_visitors ?? 0}</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PAGES / VISITOR</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>{data ? data.pages_per_visitor : '0'}</div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>engagement depth</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>AVG / DAY</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>{data ? data.avg_daily_views : '0'}</div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>over {data?.days || 30}d window</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PEAK DAY</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '16px', fontWeight: 700, color: 'var(--accent-primary)', marginTop: '6px' }}>{data?.peak_day || '—'}</div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>{data?.peak_day_views ?? 0} views</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PEAK HOUR (UTC)</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, color: 'var(--accent-primary)', marginTop: '4px' }}>{String(data?.peak_hour ?? 0).padStart(2, '0')}:00</div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>busiest hour</div>
          </div>
        </div>
      </section>

      {/* Live Edge Proxy Latency Pulse (for dynamic apps) */}
      {edgeMetrics && edgeMetrics.total_requests > 0 && (
        <section style={{ marginBottom: '20px' }}>
          <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px' }}>
            <div><strong style={{ color: 'var(--accent-primary)' }}>LIVE EDGE PULSE</strong> (last {edgeMetrics.total_requests} reqs)</div>
            <div>Latency: p50 <strong>{edgeMetrics.p50_ms}ms</strong> · p95 <strong>{edgeMetrics.p95_ms}ms</strong> · p99 <strong>{edgeMetrics.p99_ms}ms</strong></div>
            <div>Status: <span style={{ color: 'var(--state-live)' }}>2xx:{edgeMetrics.status_2xx}</span> · 3xx:{edgeMetrics.status_3xx} · <span style={{ color: 'var(--accent-primary)' }}>4xx:{edgeMetrics.status_4xx}</span> · <span style={{ color: 'var(--state-danger)' }}>5xx:{edgeMetrics.status_5xx}</span></div>
            <div>Cache Hit: <strong>{((edgeMetrics.cache_hit_ratio || 0) * 100).toFixed(1)}%</strong> · Egress: <strong>{((edgeMetrics.bytes_out || 0) / 1024).toFixed(1)} KB</strong></div>
          </div>
        </section>
      )}

      {/* Main SVG Area/Line Time-Series */}
      <section style={{ marginBottom: '18px' }}>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '10px', fontWeight: 600 }}>
            TRAFFIC TREND — PAGEVIEWS &amp; UNIQUE VISITORS ({range.toUpperCase()})
          </div>
          {loading ? (
            <div style={{ height: '220px', display: 'flex', alignItems: 'center', justifyContent: 'center', color: 'var(--text-tertiary)', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>Compiling telemetry series...</div>
          ) : (
            <TimeSeriesChart data={data?.by_day || []} />
          )}
        </div>
      </section>

      {/* Hourly Heatmap + Device Donut */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(320px, 1fr))', gap: '16px', marginBottom: '18px' }}>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '6px', fontWeight: 600 }}>
            HOURLY TRAFFIC DISTRIBUTION (00–23 UTC)
          </div>
          <HourlyBarChart data={data?.by_hour || []} peakHour={data?.peak_hour ?? 0} />
        </div>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '10px', fontWeight: 600 }}>
            DEVICE BREAKDOWN
          </div>
          <DonutChart items={data?.by_device || []} />
        </div>
      </section>

      {/* Detailed Breakdown Grid */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(290px, 1fr))', gap: '16px' }}>
        <HorizontalBreakdown title="Top Request Paths" items={data?.by_path || []} />
        <HorizontalBreakdown title="Top Referrers / Sources" items={data?.by_referrer || []} />
        <HorizontalBreakdown title="Top Countries" items={data?.by_country || []} />
        <HorizontalBreakdown title="Browsers" items={data?.by_browser || []} mono={false} />
        <HorizontalBreakdown title="Operating Systems" items={data?.by_os || []} mono={false} />
      </section>
    </div>
  )
}
