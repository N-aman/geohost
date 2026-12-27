import React, { useState } from 'react'

const PALETTE = ['#f59e0b', '#22c55e', '#38bdf8', '#a78bfa', '#f97316', '#ef4444', '#64748b']

export function GrowthPill({ pct }) {
  const val = Number(pct || 0)
  const color = val > 0 ? 'var(--state-live)' : val < 0 ? 'var(--state-danger)' : 'var(--text-tertiary)'
  const sign = val > 0 ? '+' : ''
  return (
    <span style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', fontWeight: 700, color, marginLeft: '6px' }}>
      {val > 0 ? '▲' : val < 0 ? '▼' : '•'} {sign}{val.toFixed(1)}%
    </span>
  )
}

export function TimeSeriesChart({ data = [], height = 220 }) {
  const [hoverIdx, setHoverIdx] = useState(null)
  if (!data || data.length === 0) {
    return <div style={{ height, display: 'flex', alignItems: 'center', justifyContent: 'center', color: 'var(--text-tertiary)', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>No traffic recorded during this window.</div>
  }

  const w = 800
  const h = height
  const padL = 42
  const padR = 14
  const padT = 18
  const padB = 28
  const innerW = w - padL - padR
  const innerH = h - padT - padB

  const maxY = Math.max(1, ...data.map(d => Math.max(d.pageviews || 0, d.unique_visitors || 0)))
  const xFor = (i) => data.length === 1 ? padL + innerW / 2 : padL + (i / (data.length - 1)) * innerW
  const yFor = (v) => padT + innerH - (v / maxY) * innerH

  const pvPoints = data.map((d, i) => `${xFor(i).toFixed(1)},${yFor(d.pageviews || 0).toFixed(1)}`).join(' ')
  const uvPoints = data.map((d, i) => `${xFor(i).toFixed(1)},${yFor(d.unique_visitors || 0).toFixed(1)}`).join(' ')
  const areaPath = `M ${xFor(0).toFixed(1)},${(padT + innerH).toFixed(1)} L ${pvPoints.replace(/ /g, ' L ')} L ${xFor(data.length - 1).toFixed(1)},${(padT + innerH).toFixed(1)} Z`

  const ticks = [0, 0.5, 1].map(t => ({ val: Math.round(maxY * t), y: padT + innerH - t * innerH }))
  const labelStep = Math.max(1, Math.ceil(data.length / 8))
  const hovered = hoverIdx !== null ? data[hoverIdx] : null

  return (
    <div style={{ position: 'relative', width: '100%' }}>
      <svg viewBox={`0 0 ${w} ${h}`} style={{ width: '100%', height: 'auto', display: 'block' }} onMouseLeave={() => setHoverIdx(null)}>
        <defs>
          <linearGradient id="ghAmberArea" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="#f59e0b" stopOpacity="0.34" />
            <stop offset="100%" stopColor="#f59e0b" stopOpacity="0.02" />
          </linearGradient>
        </defs>
        {ticks.map((tk, i) => (
          <g key={i}>
            <line x1={padL} x2={w - padR} y1={tk.y} y2={tk.y} stroke="#262825" strokeDasharray="3 3" />
            <text x={padL - 8} y={tk.y + 4} textAnchor="end" fill="#737871" fontSize="10" fontFamily="JetBrains Mono, monospace">{tk.val}</text>
          </g>
        ))}
        <path d={areaPath} fill="url(#ghAmberArea)" />
        <polyline points={pvPoints} fill="none" stroke="#f59e0b" strokeWidth="2.2" strokeLinejoin="round" strokeLinecap="round" />
        <polyline points={uvPoints} fill="none" stroke="#22c55e" strokeWidth="1.8" strokeDasharray="4 3" strokeLinejoin="round" />
        {data.map((d, i) => (
          <g key={d.date}>
            {i % labelStep === 0 && (
              <text x={xFor(i)} y={h - 8} textAnchor="middle" fill="#737871" fontSize="9.5" fontFamily="JetBrains Mono, monospace">
                {d.date.length > 10 ? d.date.slice(11, 16) : d.date.slice(5)}
              </text>
            )}
            <rect
              x={xFor(i) - Math.max(4, innerW / Math.max(data.length, 1) / 2)}
              y={padT}
              width={Math.max(8, innerW / Math.max(data.length, 1))}
              height={innerH}
              fill="transparent"
              onMouseEnter={() => setHoverIdx(i)}
            />
          </g>
        ))}
        {hovered && (
          <g>
            <line x1={xFor(hoverIdx)} x2={xFor(hoverIdx)} y1={padT} y2={padT + innerH} stroke="#f59e0b" strokeOpacity="0.45" />
            <circle cx={xFor(hoverIdx)} cy={yFor(hovered.pageviews || 0)} r="4" fill="#f59e0b" />
            <circle cx={xFor(hoverIdx)} cy={yFor(hovered.unique_visitors || 0)} r="3.5" fill="#22c55e" />
          </g>
        )}
      </svg>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: '6px', fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)', flexWrap: 'wrap', gap: '8px' }}>
        <div style={{ display: 'flex', gap: '14px' }}>
          <span><span style={{ color: '#f59e0b' }}>●</span> Pageviews</span>
          <span><span style={{ color: '#22c55e' }}>---</span> Unique Visitors</span>
        </div>
        {hovered ? (
          <div style={{ color: 'var(--text-primary)' }}>
            <strong>{hovered.date}</strong> · <span style={{ color: '#f59e0b' }}>{hovered.pageviews} views</span> · <span style={{ color: '#22c55e' }}>{hovered.unique_visitors} unique</span>
          </div>
        ) : <span>Hover chart to inspect daily counts</span>}
      </div>
    </div>
  )
}

export function HourlyBarChart({ data = [], peakHour = 0 }) {
  const max = Math.max(1, ...data.map(d => d.pageviews || 0))
  return (
    <div style={{ display: 'flex', alignItems: 'flex-end', gap: '3px', height: '120px', paddingTop: '10px' }}>
      {data.map(h => {
        const pct = Math.max(((h.pageviews || 0) / max) * 100, h.pageviews > 0 ? 6 : 2)
        const isPeak = h.pageviews > 0 && h.hour === peakHour
        return (
          <div key={h.hour} style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', height: '100%', justifyContent: 'flex-end' }} title={`${String(h.hour).padStart(2, '0')}:00 UTC — ${h.pageviews} views`}>
            <div style={{ width: '100%', height: `${pct}%`, background: isPeak ? '#f59e0b' : h.pageviews > 0 ? 'rgba(245, 158, 11, 0.45)' : '#232523', borderRadius: '2px 2px 0 0' }} />
            <span style={{ fontSize: '8.5px', fontFamily: 'var(--font-mono)', color: isPeak ? '#f59e0b' : 'var(--text-tertiary)', marginTop: '4px' }}>
              {h.hour % 3 === 0 ? String(h.hour).padStart(2, '0') : ''}
            </span>
          </div>
        )
      })}
    </div>
  )
}

export function StackedDeployChart({ data = [] }) {
  const max = Math.max(1, ...data.map(d => (d.succeeded || 0) + (d.failed || 0)))
  return (
    <div>
      <div style={{ display: 'flex', alignItems: 'flex-end', gap: '3px', height: '130px', paddingTop: '10px' }}>
        {data.map(d => {
          const total = (d.succeeded || 0) + (d.failed || 0)
          const okH = total > 0 ? Math.max((d.succeeded / max) * 100, d.succeeded > 0 ? 6 : 0) : 0
          const failH = total > 0 ? Math.max((d.failed / max) * 100, d.failed > 0 ? 6 : 0) : 0
          return (
            <div key={d.date} title={`${d.date}: ${d.succeeded} OK, ${d.failed} failed`} style={{ flex: 1, display: 'flex', flexDirection: 'column', justifyContent: 'flex-end', height: '100%', gap: '1px' }}>
              {failH > 0 && <div style={{ width: '100%', height: `${failH}%`, background: '#ef4444', borderRadius: '2px 2px 0 0' }} />}
              {okH > 0 && <div style={{ width: '100%', height: `${okH}%`, background: '#22c55e', borderRadius: failH > 0 ? '0' : '2px 2px 0 0' }} />}
              {total === 0 && <div style={{ width: '100%', height: '2px', background: '#232523' }} />}
            </div>
          )
        })}
      </div>
      <div style={{ display: 'flex', gap: '14px', marginTop: '8px', fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-tertiary)' }}>
        <span><span style={{ color: '#22c55e' }}>■</span> Succeeded</span>
        <span><span style={{ color: '#ef4444' }}>■</span> Failed / Rejected</span>
      </div>
    </div>
  )
}

export function DonutChart({ items = [], size = 128 }) {
  const total = items.reduce((s, i) => s + (i.count || 0), 0)
  if (!total) {
    return <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)', padding: '16px 0' }}>No data yet.</div>
  }
  const r = 46
  const c = 2 * Math.PI * r
  let offset = 0
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: '16px', flexWrap: 'wrap' }}>
      <svg width={size} height={size} viewBox="0 0 120 120">
        <circle cx="60" cy="60" r={r} fill="none" stroke="#232523" strokeWidth="14" />
        {items.map((item, i) => {
          const frac = (item.count || 0) / total
          const dash = frac * c
          const curOffset = offset
          offset += dash
          return (
            <circle
              key={item.name}
              cx="60" cy="60" r={r}
              fill="none"
              stroke={PALETTE[i % PALETTE.length]}
              strokeWidth="14"
              strokeDasharray={`${dash} ${c - dash}`}
              strokeDashoffset={-curOffset}
              transform="rotate(-90 60 60)"
            />
          )
        })}
        <text x="60" y="64" textAnchor="middle" fill="#f5f5ee" fontSize="14" fontWeight="700" fontFamily="JetBrains Mono, monospace">{total}</text>
      </svg>
      <div style={{ display: 'flex', flexDirection: 'column', gap: '5px', flex: 1, minWidth: '120px' }}>
        {items.map((item, i) => (
          <div key={item.name} style={{ display: 'flex', justifyContent: 'space-between', fontFamily: 'var(--font-mono)', fontSize: '11px', gap: '8px' }}>
            <span><span style={{ color: PALETTE[i % PALETTE.length] }}>●</span> {item.name}</span>
            <span style={{ color: 'var(--text-secondary)' }}>{item.count} ({((item.count / total) * 100).toFixed(0)}%)</span>
          </div>
        ))}
      </div>
    </div>
  )
}

export function DayHourHeatmap({ cells = [] }) {
  const days = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
  const grid = Array.from({ length: 7 }, () => Array(24).fill(0))
  let max = 0
  for (const c of cells) {
    if (c.dow >= 0 && c.dow < 7 && c.hour >= 0 && c.hour < 24) {
      grid[c.dow][c.hour] = c.count || 0
      if (c.count > max) max = c.count
    }
  }
  const colorFor = (val) => {
    if (!val || max === 0) return '#1c1e1c'
    const ratio = val / max
    if (ratio > 0.75) return '#f59e0b'
    if (ratio > 0.45) return 'rgba(245, 158, 11, 0.65)'
    if (ratio > 0.2) return 'rgba(245, 158, 11, 0.38)'
    return 'rgba(245, 158, 11, 0.18)'
  }
  return (
    <div style={{ overflowX: 'auto' }}>
      <div style={{ display: 'grid', gridTemplateColumns: '36px repeat(24, minmax(14px, 1fr))', gap: '3px', alignItems: 'center', minWidth: '460px' }}>
        <div />
        {Array.from({ length: 24 }, (_, h) => (
          <div key={h} style={{ textAlign: 'center', fontFamily: 'var(--font-mono)', fontSize: '8.5px', color: 'var(--text-tertiary)' }}>
            {h % 3 === 0 ? String(h).padStart(2, '0') : ''}
          </div>
        ))}
        {days.map((label, dow) => (
          <React.Fragment key={label}>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '9.5px', color: 'var(--text-secondary)' }}>{label}</div>
            {grid[dow].map((val, hr) => (
              <div
                key={`${dow}-${hr}`}
                title={`${label} ${String(hr).padStart(2, '0')}:00 UTC — ${val} human hits`}
                style={{ height: '14px', borderRadius: '2px', background: colorFor(val) }}
              />
            ))}
          </React.Fragment>
        ))}
      </div>
    </div>
  )
}

export function FormatDuration(sec) {
  const s = Math.max(0, Math.round(sec || 0))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  const r = s % 60
  return `${m}m ${r}s`
}

export function HorizontalBreakdown({ title, items = [], mono = true, emptyText = 'No events recorded yet.' }) {
  const total = items.reduce((s, i) => s + (i.count || 0), 0) || 1
  const max = Math.max(1, ...items.map(i => i.count || 0))
  return (
    <div className="inst-panel">
      <div style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)', textTransform: 'uppercase', marginBottom: '12px', fontWeight: 600 }}>
        {title}
      </div>
      {items.length === 0 ? (
        <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>{emptyText}</div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
          {items.map((it, idx) => (
            <div key={`${it.name}-${idx}`}>
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '11px', fontFamily: mono ? 'var(--font-mono)' : 'var(--font-sans)', marginBottom: '3px', gap: '8px' }}>
                <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', color: 'var(--text-primary)' }} title={it.name}>{it.name}</span>
                <span style={{ color: 'var(--text-secondary)', whiteSpace: 'nowrap' }}>{it.count} <span style={{ color: 'var(--text-tertiary)' }}>({((it.count / total) * 100).toFixed(0)}%)</span></span>
              </div>
              <div style={{ height: '5px', background: '#1e201e', borderRadius: '3px', overflow: 'hidden' }}>
                <div style={{ width: `${Math.max((it.count / max) * 100, 3)}%`, height: '100%', background: idx === 0 ? '#f59e0b' : 'rgba(245,158,11,0.55)', borderRadius: '3px' }} />
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
