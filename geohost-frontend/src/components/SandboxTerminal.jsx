import React, { useEffect, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'

export default function SandboxTerminal({ projectId }) {
  const hostRef = useRef(null)
  const termRef = useRef(null)
  const wsRef = useRef(null)
  const fitRef = useRef(null)
  const [status, setStatus] = useState('disconnected') // disconnected | connecting | connected

  const disconnect = () => {
    try { wsRef.current?.close() } catch {}
    wsRef.current = null
    setStatus('disconnected')
  }

  const connect = () => {
    disconnect()
    const term = termRef.current
    if (!term) return
    setStatus('connecting')
    term.clear()
    term.writeln('\x1b[90mOpening encrypted WebSocket PTY to isolated gVisor (runsc) sandbox...\x1b[0m')

    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    const ws = new WebSocket(`${proto}//${window.location.host}/api/v1/projects/${projectId}/workspace/ws`)
    ws.binaryType = 'arraybuffer'
    wsRef.current = ws

    ws.onopen = () => {
      setStatus('connected')
      try {
        fitRef.current?.fit()
        ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
      } catch {}
      term.focus()
    }
    ws.onmessage = (ev) => {
      if (typeof ev.data === 'string') {
        term.write(ev.data)
      } else {
        term.write(new Uint8Array(ev.data))
      }
    }
    ws.onclose = () => {
      setStatus('disconnected')
      term.writeln('\r\n\x1b[90m[session closed — ephemeral sandbox destroyed]\x1b[0m')
    }
    ws.onerror = () => {
      setStatus('disconnected')
      term.writeln('\r\n\x1b[31m[WebSocket error — check authentication or retry]\x1b[0m')
    }
  }

  useEffect(() => {
    if (!hostRef.current) return undefined
    const term = new Terminal({
      cursorBlink: true,
      fontSize: 12,
      fontFamily: 'JetBrains Mono, ui-monospace, SFMono-Regular, Menlo, monospace',
      theme: {
        background: '#0b0b0a',
        foreground: '#f5f5ee',
        cursor: '#f59e0b',
        selectionBackground: 'rgba(245, 158, 11, 0.25)',
      },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(hostRef.current)
    fit.fit()
    termRef.current = term
    fitRef.current = fit

    const dataDisp = term.onData((data) => {
      if (wsRef.current && wsRef.current.readyState === WebSocket.OPEN) {
        wsRef.current.send(data)
      }
    })
    const ro = new ResizeObserver(() => {
      try {
        fit.fit()
        if (wsRef.current && wsRef.current.readyState === WebSocket.OPEN) {
          wsRef.current.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
        }
      } catch {}
    })
    ro.observe(hostRef.current)

    term.writeln('\x1b[33mGeoHost Interactive PTY (xterm.js + gVisor runsc)\x1b[0m')
    term.writeln('\x1b[90mClick "Connect Shell" to launch an ephemeral isolated sandbox mounting /workspace (read-only).\x1b[0m')

    return () => {
      ro.disconnect()
      dataDisp.dispose()
      disconnect()
      term.dispose()
    }
  }, [projectId])

  return (
    <div className="inst-panel" style={{ padding: '10px' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px', flexWrap: 'wrap', gap: '8px' }}>
        <div style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-tertiary)', fontWeight: 700 }}>
          INTERACTIVE gVisor PTY (xterm.js · WebSocket · --network=none · --read-only) ·{' '}
          <span style={{ color: status === 'connected' ? 'var(--state-live)' : status === 'connecting' ? 'var(--accent-primary)' : 'var(--text-tertiary)' }}>
            ● {status.toUpperCase()}
          </span>
        </div>
        <div style={{ display: 'flex', gap: '6px' }}>
          {status === 'connected' ? (
            <button type="button" onClick={disconnect} className="btn-danger" style={{ fontSize: '10px', padding: '3px 8px' }}>Disconnect</button>
          ) : (
            <button type="button" onClick={connect} className="btn-primary" style={{ fontSize: '10px', padding: '3px 10px' }}>
              {status === 'connecting' ? 'Connecting...' : 'Connect Shell'}
            </button>
          )}
        </div>
      </div>
      <div ref={hostRef} style={{ height: '240px', width: '100%', background: '#0b0b0a', borderRadius: 'var(--radius-sm)', overflow: 'hidden', border: '1px solid var(--border-subtle)', padding: '4px' }} />
    </div>
  )
}
