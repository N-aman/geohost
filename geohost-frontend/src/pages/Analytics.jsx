import React, { useState, useEffect } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  GrowthPill,
  TimeSeriesChart,
  HourlyBarChart,
  DonutChart,
  HorizontalBreakdown,
  DayHourHeatmap,
  FormatDuration,
} from '../components/AnalyticsCharts'

function exportProjectCSV(data, range) {
  if (!data) return
  const rows = [['date', 'pageviews', 'unique_visitors', 'bot_hits']]
  for (const d of data.by_day || []) rows.push([d.date, d.pageviews, d.unique_visitors, d.bot_hits || 0])
  const csv = rows.map(r => r.join(',')).join('\n')
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `geohost-${data.subdomain || `project-${data.project_id}`}-analytics-${range}.csv`
  a.click()
  URL.revokeObjectURL(url)
}

const CLASS_LABEL = {
  human: 'Real Humans',
  ai_search: 'AI Search (Citations)',
  ai_training: 'AI Training Crawlers',
  search_engine: 'Search Engines',
  social_preview: 'Social Previews',
  monitoring: 'Uptime Monitors',
  scraper_cli: 'Scrapers / CLI',
}

export default function Analytics() {
  const [searchParams] = useSearchParams()
  const projectId = searchParams.get('project_id')

  const [data, setData] = useState(null)
  const [edgeMetrics, setEdgeMetrics] = useState(null)
  const [loading, setLoading] = useState(true)
  const [range, setRange] = useState('30d')
  const [humansOnly, setHumansOnly] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!projectId) {
      setError('Project identifier missing in telemetry query string.')
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    fetch(`/my/analytics?project_id=${projectId}&range=${range}&humans_only=${humansOnly ? '1' : '0'}`, { credentials: 'include' })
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
  }, [projectId, range, humansOnly])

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

  const classDonut = (data?.by_traffic_class || []).map(x => ({ name: CLASS_LABEL[x.name] || x.name, count: x.count }))
  const beaconSnippet = `<script defer src="https://geohost.site/beacon.js" data-project="${data?.subdomain || 'your-subdomain'}"></script>`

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
            <h1 className="inst-title">Market Research &amp; Audience Intelligence</h1>
            <p className="inst-subtitle">
              Real-human vs AI-crawler classification, behavioral engagement (bounce, dwell, scroll depth), UTM campaign attribution &amp; cohort heatmaps—100% cookieless.
            </p>
          </div>

          <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', alignItems: 'center' }}>
            <button
              onClick={() => setHumansOnly(v => !v)}
              style={{
                background: humansOnly ? 'rgba(34,197,94,0.12)' : 'var(--bg-surface-0)',
                color: humansOnly ? 'var(--state-live)' : 'var(--accent-primary)',
                border: `1px solid ${humansOnly ? 'var(--state-live)' : 'var(--accent-primary)'}`,
                borderRadius: 'var(--radius-sm)',
                padding: '5px 10px',
                fontSize: '11px',
                fontFamily: 'var(--font-mono)',
                fontWeight: 700,
                cursor: 'pointer',
              }}
            >
              {humansOnly ? '● REAL HUMANS ONLY' : '● ALL TRAFFIC (INC. BOTS)'}
            </button>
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
                  padding: '5px 10px',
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

        {/* Executive KPI Strip */}
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: '12px', marginTop: '22px' }}>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>REAL HUMAN %</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, color: (data?.real_human_pct ?? 100) >= 60 ? 'var(--state-live)' : 'var(--accent-primary)', marginTop: '4px' }}>
              {data ? `${data.real_human_pct}%` : '—'}
            </div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>{data?.human_hits ?? 0} human · {data?.bot_hits ?? 0} bots</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>PAGEVIEWS</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>
              {data ? data.total_pageviews : '0'}<GrowthPill pct={data?.views_growth_pct} />
            </div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>prev: {data?.prev_pageviews ?? 0}</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>UNIQUE VISITORS</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, color: 'var(--state-live)', marginTop: '4px' }}>
              {data ? data.unique_visitors : '0'}<GrowthPill pct={data?.visitors_growth_pct} />
            </div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>{data?.pages_per_visitor ?? 0} pages/visitor</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>BOUNCE / ENGAGED</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>
              {data ? `${data.bounce_rate_pct}%` : '—'}
            </div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--state-live)' }}>{data?.engagement_rate_pct ?? 0}% engaged sessions</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>AVG DWELL / SCROLL</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, marginTop: '4px' }}>{FormatDuration(data?.avg_session_sec)}</div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--accent-primary)' }}>avg scroll: {data?.avg_scroll_pct ?? 0}% ({data?.js_verified_count ?? 0} JS hits)</div>
          </div>
          <div className="inst-panel" style={{ padding: '14px' }}>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>AI CRAWLER HITS</div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '22px', fontWeight: 700, color: '#a78bfa', marginTop: '4px' }}>{data?.ai_crawler_hits ?? 0}</div>
            <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>OpenAI / Claude / Perplexity</div>
          </div>
        </div>
      </section>

      {/* Live Edge Proxy Latency Pulse */}
      {edgeMetrics && edgeMetrics.total_requests > 0 && (
        <section style={{ marginBottom: '18px' }}>
          <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px' }}>
            <div><strong style={{ color: 'var(--accent-primary)' }}>LIVE EDGE PULSE</strong> (last {edgeMetrics.total_requests} reqs)</div>
            <div>Latency: p50 <strong>{edgeMetrics.p50_ms}ms</strong> · p95 <strong>{edgeMetrics.p95_ms}ms</strong> · p99 <strong>{edgeMetrics.p99_ms}ms</strong></div>
            <div>Status: <span style={{ color: 'var(--state-live)' }}>2xx:{edgeMetrics.status_2xx}</span> · 3xx:{edgeMetrics.status_3xx} · <span style={{ color: 'var(--accent-primary)' }}>4xx:{edgeMetrics.status_4xx}</span> · <span style={{ color: 'var(--state-danger)' }}>5xx:{edgeMetrics.status_5xx}</span></div>
            <div>Cache Hit: <strong>{((edgeMetrics.cache_hit_ratio || 0) * 100).toFixed(1)}%</strong> · Egress: <strong>{((edgeMetrics.bytes_out || 0) / 1024).toFixed(1)} KB</strong></div>
          </div>
        </section>
      )}

      {/* Traffic Trend */}
      <section style={{ marginBottom: '18px' }}>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '10px', fontWeight: 600 }}>
            TRAFFIC TREND ({humansOnly ? 'REAL HUMANS' : 'ALL TRAFFIC'}) — {range.toUpperCase()}
          </div>
          {loading ? (
            <div style={{ height: '220px', display: 'flex', alignItems: 'center', justifyContent: 'center', color: 'var(--text-tertiary)', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>Compiling telemetry series...</div>
          ) : (
            <TimeSeriesChart data={data?.by_day || []} />
          )}
        </div>
      </section>

      {/* Bot vs Human Intelligence Row */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(300px, 1fr))', gap: '16px', marginBottom: '18px' }}>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '10px', fontWeight: 600 }}>
            REAL HUMANS VS BOTS &amp; AI CRAWLERS
          </div>
          <DonutChart items={classDonut} />
        </div>
        <HorizontalBreakdown title="Top Bots, AI Crawlers & Scrapers" items={data?.top_bots || []} emptyText="No bots or AI crawlers detected in this window." />
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '10px', fontWeight: 600 }}>
            CLIENT DEVICES
          </div>
          <DonutChart items={data?.by_device || []} />
        </div>
      </section>

      {/* Day x Hour Cohort Heatmap + Hourly Bars */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(340px, 1fr))', gap: '16px', marginBottom: '18px' }}>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '10px', fontWeight: 600 }}>
            AUDIENCE ACTIVITY COHORT (DAY × HOUR UTC)
          </div>
          <DayHourHeatmap cells={data?.day_hour_heatmap || []} />
        </div>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '6px', fontWeight: 600 }}>
            HOURLY TRAFFIC (PEAK {String(data?.peak_hour ?? 0).padStart(2, '0')}:00 UTC)
          </div>
          <HourlyBarChart data={data?.by_hour || []} peakHour={data?.peak_hour ?? 0} />
        </div>
      </section>

      {/* Acquisition, UTM & Market Research Grid */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: '16px', marginBottom: '18px' }}>
        <HorizontalBreakdown title="Acquisition Channels" items={data?.by_channel || []} mono={false} />
        <HorizontalBreakdown title="Top Referrers" items={data?.by_referrer || []} />
        <HorizontalBreakdown title="UTM Sources" items={data?.top_utm_sources || []} emptyText="Add ?utm_source=... to track campaigns." />
        <HorizontalBreakdown title="UTM Campaigns" items={data?.top_utm_campaigns || []} emptyText="Add ?utm_campaign=... to track launches." />
      </section>

      {/* Behavior, Entry/Exit & Scroll Depth Grid */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: '16px', marginBottom: '18px' }}>
        <HorizontalBreakdown title="Entry Pages (First Touch)" items={data?.entry_pages || []} />
        <HorizontalBreakdown title="Exit Pages (Drop-Off)" items={data?.exit_pages || []} />
        <HorizontalBreakdown title="Top Request Paths" items={data?.by_path || []} />
        <HorizontalBreakdown title="Scroll Depth Buckets" items={data?.scroll_buckets || []} emptyText="Embed beacon.js below for scroll depth." />
      </section>

      {/* Demographics & Tech Stack Grid */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))', gap: '16px', marginBottom: '18px' }}>
        <HorizontalBreakdown title="Countries" items={data?.by_country || []} />
        <HorizontalBreakdown title="Languages / Locales" items={data?.by_locale || []} />
        <HorizontalBreakdown title="Browsers" items={data?.by_browser || []} mono={false} />
        <HorizontalBreakdown title="Operating Systems" items={data?.by_os || []} mono={false} />
        <HorizontalBreakdown title="Viewport Classes" items={data?.by_viewport || []} emptyText="Embed beacon.js below for viewport sizes." />
      </section>

      {/* Opt-in Behavioral Beacon Snippet */}
      <section>
        <div className="inst-panel">
          <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--accent-primary)', fontWeight: 700, marginBottom: '6px' }}>
            OPTIONAL: ENABLE SCROLL DEPTH, DWELL TIME &amp; JS-VERIFIED HUMAN PROOF (~1.2 KB, ZERO COOKIES)
          </div>
          <p style={{ fontSize: '12px', color: 'var(--text-secondary)', margin: '0 0 8px' }}>
            Server-side analytics (bots, AI crawlers, channels, UTMs, bounce rate, entry/exit pages) already run automatically with zero setup. Paste this single tag into your site&apos;s <code>&lt;head&gt;</code> to add scroll depth, active dwell time, viewport class, and verified JS execution:
          </p>
          <pre style={{ margin: 0, padding: '10px', background: '#0b0b0a', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)', fontFamily: 'var(--font-mono)', fontSize: '11px', overflowX: 'auto' }}>
            {beaconSnippet}
          </pre>
        </div>
      </section>
    </div>
  )
}
