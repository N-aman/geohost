import React, { useState, useEffect, useRef } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import ConfigImporterPanel from '../components/ConfigImporterPanel'

const DEFAULT_STATIC_HTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>Hello GeoHost</title>
  <style>
    body { margin: 0; font-family: system-ui, sans-serif; background: #111110; color: #f5f5ee; display: grid; place-items: center; min-height: 100vh; }
    main { text-align: center; padding: 32px; border: 1px solid #2b2e2a; border-radius: 8px; }
    h1 { color: #f59e0b; margin-top: 0; }
  </style>
</head>
<body>
  <main>
    <h1>Deployed on GeoHost</h1>
    <p>Zero-overhead edge hosting with automated security auditing.</p>
  </main>
</body>
</html>`

const DEFAULT_DYNAMIC_FILES = [
  {
    path: 'package.json',
    content: JSON.stringify({ name: 'geohost-dynamic-app', version: '1.0.0', scripts: { start: 'node server.js' } }, null, 2),
  },
  {
    path: 'server.js',
    content: `const http = require('http');\nconst port = process.env.PORT || 3000;\nhttp.createServer((req, res) => {\n  res.writeHead(200, { 'Content-Type': 'application/json' });\n  res.end(JSON.stringify({ ok: true, message: 'Hello from GeoHost dynamic container!', path: req.url, time: new Date().toISOString() }));\n}).listen(port, '0.0.0.0', () => console.log('Listening on', port));\n`,
  },
]

const TABS = [
  { id: 'archive', label: 'Archive' },
  { id: 'folder', label: 'Folder' },
  { id: 'inline', label: 'Code Editor' },
  { id: 'git', label: 'Git URL' },
  { id: 'github', label: 'GitHub' },
  { id: 'cli', label: 'CLI / CI' },
]

export default function Upload() {
  const [searchParams] = useSearchParams()
  const navigate = useNavigate()
  const logRef = useRef(null)

  const [tab, setTab] = useState('archive')
  const [projectType, setProjectType] = useState('static')
  const [subdomain, setSubdomain] = useState(searchParams.get('subdomain') || '')
  const [isPublic, setIsPublic] = useState(true)
  const [caps, setCaps] = useState(null)

  // Archive
  const [file, setFile] = useState(null)
  const [dragOver, setDragOver] = useState(false)

  // Folder
  const [folderFiles, setFolderFiles] = useState([])

  // Inline code
  const [inlineFiles, setInlineFiles] = useState([{ path: 'index.html', content: DEFAULT_STATIC_HTML }])
  const [activeInlineIdx, setActiveInlineIdx] = useState(0)
  const [newFileName, setNewFileName] = useState('')

  // Git & GitHub
  const [repoUrl, setRepoUrl] = useState('')
  const [repoBranch, setRepoBranch] = useState('main')
  const [rootDir, setRootDir] = useState('')
  const [buildCommand, setBuildCommand] = useState('')
  const [installCommand, setInstallCommand] = useState('')
  const [startCommand, setStartCommand] = useState('')
  const [outputDir, setOutputDir] = useState('')
  const [containerPort, setContainerPort] = useState(3000)
  const [autoDeploy, setAutoDeploy] = useState(true)

  const [ghStatus, setGhStatus] = useState({ configured: false, connected: false, username: '' })
  const [ghRepos, setGhRepos] = useState([])
  const [selectedRepo, setSelectedRepo] = useState('')
  const [ghBranches, setGhBranches] = useState([])
  const [ghLoading, setGhLoading] = useState(false)

  // Pre-deploy repo inspection & auto-detected env vars
  const [inspecting, setInspecting] = useState(false)
  const [inspectInfo, setInspectInfo] = useState(null)
  const [detectedEnv, setDetectedEnv] = useState([])
  const [envValues, setEnvValues] = useState({})
  const [showEnvStep, setShowEnvStep] = useState(false)

  // Lifecycle: 'idle' | 'uploading' | 'building' | 'success' | 'review' | 'failed'
  const [phase, setPhase] = useState('idle')
  const [resultData, setResultData] = useState(null)
  const [errorMsg, setErrorMsg] = useState('')
  const [buildLogs, setBuildLogs] = useState('')

  useEffect(() => {
    fetch('/api/v1/capabilities')
      .then(r => (r.ok ? r.json() : null))
      .then(setCaps)
      .catch(() => {})
    fetch('/api/v1/github/status', { credentials: 'include' })
      .then(r => (r.ok ? r.json() : null))
      .then(data => {
        if (data) {
          setGhStatus(data)
          if (data.connected) loadGitHubRepos()
        }
      })
      .catch(() => {})
  }, [])

  useEffect(() => {
    if (projectType === 'dynamic' && inlineFiles.length === 1 && inlineFiles[0].path === 'index.html') {
      setInlineFiles(DEFAULT_DYNAMIC_FILES)
      setActiveInlineIdx(1)
    } else if (projectType === 'static' && inlineFiles.some(f => f.path === 'server.js')) {
      setInlineFiles([{ path: 'index.html', content: DEFAULT_STATIC_HTML }])
      setActiveInlineIdx(0)
    }
  }, [projectType])

  useEffect(() => {
    if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight
  }, [buildLogs])

  const loadGitHubRepos = async () => {
    setGhLoading(true)
    try {
      const res = await fetch('/api/v1/github/repos', { credentials: 'include' })
      if (res.ok) setGhRepos(await res.json())
    } finally {
      setGhLoading(false)
    }
  }

  const inspectRepo = async ({ url, fullName, branch }) => {
    const cleanUrl = (url || '').trim()
    const cleanFull = (fullName || '').trim()
    if (!cleanFull && !cleanUrl.startsWith('https://')) return
    setInspecting(true)
    setInspectInfo(null)
    try {
      const res = await fetch('/api/v1/deploy/inspect', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify({
          repo_url: cleanUrl,
          repo_full_name: cleanFull,
          branch: (branch || 'main').trim(),
          root_dir: rootDir.trim(),
        }),
      })
      if (!res.ok) return
      const info = await res.json()
      setInspectInfo(info)
      if (info.recommended_type === 'dynamic' || info.recommended_type === 'static') {
        setProjectType(info.recommended_type)
      }
      if (info.container_port > 0) setContainerPort(info.container_port)
      const vars = Array.isArray(info.env_vars) ? info.env_vars : []
      setDetectedEnv(vars)
      if (vars.length > 0) setShowEnvStep(true)
    } catch {
      // Non-fatal: deploy can still proceed and detect during build
    } finally {
      setInspecting(false)
    }
  }

  const handleSelectRepo = async (fullName) => {
    setSelectedRepo(fullName)
    setInspectInfo(null)
    setDetectedEnv([])
    const repo = ghRepos.find(r => r.full_name === fullName)
    const nextUrl = repo ? repo.clone_url : ''
    const nextBranch = repo ? (repo.default_branch || 'main') : repoBranch
    if (repo) {
      setRepoUrl(nextUrl)
      setRepoBranch(nextBranch)
      if (!subdomain) {
        setSubdomain(repo.name.toLowerCase().replace(/[^a-z0-9-]/g, '-').slice(0, 40))
      }
    }
    if (fullName) {
      fetch(`/api/v1/github/branches?repo=${encodeURIComponent(fullName)}`, { credentials: 'include' })
        .then(r => (r.ok ? r.json() : []))
        .then(setGhBranches)
        .catch(() => {})
      inspectRepo({ url: nextUrl, fullName, branch: nextBranch })
    }
  }

  const streamLogs = (deploymentId) => {
    setBuildLogs('')
    let finished = false
    const startPollFallback = () => {
      const timer = setInterval(async () => {
        if (finished) { clearInterval(timer); return }
        try {
          const r = await fetch(`/api/v1/deployments/${deploymentId}/logs`, { credentials: 'include' })
          if (!r.ok) return
          const d = await r.json()
          if (typeof d.logs === 'string') setBuildLogs(d.logs)
          if (d.status === 'live') { finished = true; clearInterval(timer); setPhase('success') }
          else if (d.status === 'pending') { finished = true; clearInterval(timer); setPhase('review') }
          else if (d.status === 'failed' || d.status === 'rejected') { finished = true; clearInterval(timer); setPhase('failed') }
        } catch {
          // keep polling briefly on transient network hiccups
        }
      }, 2500)
    }
    const es = new EventSource(`/api/v1/deployments/${deploymentId}/logs?stream=1`, { withCredentials: true })
    es.onmessage = (e) => setBuildLogs(prev => prev + e.data + '\n')
    es.addEventListener('done', (e) => {
      finished = true
      es.close()
      if (e.data === 'live') setPhase('success')
      else if (e.data === 'pending') setPhase('review')
      else setPhase('failed')
    })
    es.onerror = () => {
      es.close()
      if (!finished) startPollFallback()
    }
  }

  const isSubdomainValid = /^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$/.test(subdomain)

  const validateArchive = (f) => {
    const low = f.name.toLowerCase()
    if (!low.endsWith('.zip') && !low.endsWith('.tar.gz') && !low.endsWith('.tgz')) {
      setErrorMsg('Only .zip, .tar.gz, and .tgz archives are supported.')
      return
    }
    if (f.size > 50 * 1024 * 1024) {
      setErrorMsg('Archive exceeds 50MB upload ceiling.')
      return
    }
    setErrorMsg('')
    setFile(f)
  }

  const handleSubmit = async (e) => {
    e.preventDefault()
    setErrorMsg('')
    const cleanSub = subdomain.trim().toLowerCase()
    if (!isSubdomainValid) {
      setErrorMsg('Subdomain must be 3-63 lowercase letters, numbers, or hyphens.')
      return
    }

    try {
      setPhase('uploading')
      const idemKey = `dep-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
      let res

      if (tab === 'archive') {
        if (!file) throw new Error('Select a .zip or .tar.gz archive.')
        const fd = new FormData()
        fd.append('subdomain', cleanSub)
        fd.append('project_type', projectType)
        fd.append('is_public', isPublic ? '1' : '0')
        fd.append('file', file)
        res = await fetch('/upload', { method: 'POST', credentials: 'include', body: fd })
      } else if (tab === 'folder') {
        if (folderFiles.length === 0) throw new Error('Select a project folder to upload.')
        const fd = new FormData()
        fd.append('subdomain', cleanSub)
        fd.append('project_type', projectType)
        fd.append('is_public', isPublic ? '1' : '0')
        folderFiles.forEach(f => {
          fd.append('files', f)
          fd.append('paths', f.webkitRelativePath || f.name)
        })
        res = await fetch('/api/v1/deploy/files', { method: 'POST', credentials: 'include', headers: { 'Idempotency-Key': idemKey }, body: fd })
      } else if (tab === 'inline') {
        res = await fetch('/api/v1/deploy/inline', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'Idempotency-Key': idemKey },
          credentials: 'include',
          body: JSON.stringify({ subdomain: cleanSub, project_type: projectType, is_public: isPublic, files: inlineFiles }),
        })
      } else if (tab === 'git' || tab === 'github') {
        if (tab === 'github' && !selectedRepo) throw new Error('Select a GitHub repository.')
        if (tab === 'git' && !repoUrl.trim().startsWith('https://')) throw new Error('Provide a public https:// Git repository URL.')
        res = await fetch('/api/v1/deploy/git', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'Idempotency-Key': idemKey },
          credentials: 'include',
          body: JSON.stringify({
            subdomain: cleanSub,
            project_type: projectType,
            repo_url: repoUrl.trim(),
            repo_full_name: tab === 'github' ? selectedRepo : '',
            branch: repoBranch.trim() || 'main',
            root_dir: rootDir.trim(),
            build_command: buildCommand.trim(),
            install_command: installCommand.trim(),
            start_command: startCommand.trim(),
            output_dir: outputDir.trim(),
            container_port: Number(containerPort) || 3000,
            auto_deploy: tab === 'github' ? autoDeploy : false,
            is_public: isPublic,
            env_vars: Object.fromEntries(
              Object.entries(envValues).filter(([, v]) => typeof v === 'string' && v.trim() !== '')
            ),
          }),
        })
      }

      if (res.status === 401) {
        navigate('/login')
        return
      }
      const data = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(data.block_reason || data.error || 'Deployment rejected.')

      setResultData(data)
      if (data.status === 'approved') {
        setPhase('success')
      } else if (data.status === 'pending') {
        setPhase('review')
      } else if (data.status === 'building' && data.deployment_id) {
        setPhase('building')
        streamLogs(data.deployment_id)
      } else {
        setPhase('success')
      }
    } catch (err) {
      setErrorMsg(err.message)
      setPhase('idle')
    }
  }

  const addInlineFile = () => {
    const clean = newFileName.trim()
    if (!clean) return
    if (inlineFiles.some(f => f.path === clean)) return
    setInlineFiles(prev => [...prev, { path: clean, content: '' }])
    setActiveInlineIdx(inlineFiles.length)
    setNewFileName('')
  }

  return (
    <div className="inst-main" style={{ maxWidth: '920px' }}>
      <section className="inst-masthead">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px' }}>
          <div>
            <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--accent-primary)', letterSpacing: '0.06em', textTransform: 'uppercase', fontWeight: 600 }}>
              WORKSPACE // DEPLOYMENT CONSOLE v3.0
            </span>
            <h1 className="inst-title" style={{ marginTop: '6px' }}>Deploy Static or Dynamic Site</h1>
            <p className="inst-subtitle">
              Deploy from ZIP/TAR.GZ, drag-and-drop folders, inline code, public Git URLs, connected GitHub repos with auto-deploy webhooks, or the CLI.
            </p>
          </div>
          {caps && (
            <div className="inst-panel-inset" style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', display: 'flex', gap: '12px' }}>
              <span style={{ color: caps.docker_available ? 'var(--state-live)' : 'var(--text-tertiary)' }}>
                ● DOCKER: {caps.docker_available ? (caps.gvisor_available ? 'gVisor' : 'runc') : 'OFF'}
              </span>
              <span style={{ color: caps.git_available ? 'var(--state-live)' : 'var(--text-tertiary)' }}>
                ● GIT: {caps.git_available ? 'ON' : 'OFF'}
              </span>
              <span style={{ color: caps.github_oauth ? 'var(--state-live)' : 'var(--text-tertiary)' }}>
                ● GH OAUTH: {caps.github_oauth ? 'ON' : 'ENV'}
              </span>
            </div>
          )}
        </div>
      </section>

      {phase === 'building' || phase === 'failed' || (phase === 'success' && buildLogs) ? (
        <div className="inst-panel">
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '12px' }}>
            <span style={{
              fontFamily: 'var(--font-mono)',
              fontSize: '12px',
              fontWeight: 600,
              color: phase === 'success' ? 'var(--state-live)' : phase === 'failed' ? 'var(--state-danger)' : 'var(--accent-primary)',
            }}>
              {phase === 'success' ? '● DEPLOYMENT LIVE' : phase === 'failed' ? '● DEPLOYMENT FAILED' : '● BUILDING & SCANNING (LIVE LOGS)'}
            </span>
            <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>
              deploy #{resultData?.deployment_id}
            </span>
          </div>
          <pre ref={logRef} style={{
            background: '#0b0b0a',
            border: '1px solid var(--border-subtle)',
            borderRadius: 'var(--radius-sm)',
            padding: '14px',
            fontFamily: 'var(--font-mono)',
            fontSize: '11px',
            color: '#d4d8d1',
            height: '280px',
            overflowY: 'auto',
            whiteSpace: 'pre-wrap',
            margin: '0 0 18px 0',
          }}>
            {buildLogs || 'Waiting for build worker...'}
          </pre>
          <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
            {phase === 'success' && (
              <a href={`https://${subdomain}.geohost.site`} target="_blank" rel="noreferrer" className="btn-primary">
                Open Live Site ↗
              </a>
            )}
            {resultData?.project_id && (
              <Link to={`/projects/${resultData.project_id}`} className="btn-secondary">Open Project Workspace →</Link>
            )}
            <button onClick={() => { setPhase('idle'); setBuildLogs('') }} className="btn-secondary">Deploy Another</button>
          </div>
        </div>
      ) : phase === 'success' ? (
        <div className="inst-panel">
          <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', fontWeight: 600, color: 'var(--state-live)', marginBottom: '10px' }}>
            ● PRE-FLIGHT AUDIT PASSED · LIVE AT EDGE
          </div>
          <h2 style={{ fontSize: '20px', margin: '0 0 16px 0' }}>{subdomain}.geohost.site is live</h2>
          <div className="inst-panel-inset" style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(160px, 1fr))', gap: '12px', marginBottom: '20px', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
            <div><span style={{ color: 'var(--text-tertiary)' }}>SECURITY SCORE</span><br /><strong style={{ color: 'var(--state-live)' }}>{resultData?.score ?? resultData?.scan_score ?? 100}/100</strong></div>
            <div><span style={{ color: 'var(--text-tertiary)' }}>RUNTIME</span><br /><strong>{(projectType || 'static').toUpperCase()}</strong></div>
            <div><span style={{ color: 'var(--text-tertiary)' }}>RELEASE</span><br /><strong>#{resultData?.deployment_id || 1}</strong></div>
          </div>
          <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
            <a href={`https://${subdomain}.geohost.site`} target="_blank" rel="noreferrer" className="btn-primary">Open Live Site ↗</a>
            {resultData?.project_id && <Link to={`/projects/${resultData.project_id}`} className="btn-secondary">Manage Project →</Link>}
            <button onClick={() => { setPhase('idle'); setFile(null); setFolderFiles([]); setSubdomain('') }} className="btn-secondary">Deploy Another</button>
          </div>
        </div>
      ) : phase === 'review' ? (
        <div className="inst-panel">
          <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', fontWeight: 600, color: 'var(--state-warning)', marginBottom: '10px' }}>
            ● MANUAL SECURITY REVIEW REQUIRED
          </div>
          <h2 style={{ fontSize: '18px', margin: '0 0 10px 0' }}>Deployment quarantined for inspection</h2>
          <p style={{ fontSize: '13px', color: 'var(--text-secondary)', marginBottom: '18px' }}>
            Automated pre-flight score: {resultData?.score ?? resultData?.scan_score ?? 70}/100. Check your project workspace for details.
          </p>
          <div style={{ display: 'flex', gap: '10px' }}>
            <Link to="/dashboard" className="btn-primary">Go to My Sites</Link>
            <button onClick={() => setPhase('idle')} className="btn-secondary">Back</button>
          </div>
        </div>
      ) : (
        <form onSubmit={handleSubmit}>
          <div className="inst-panel" style={{ display: 'flex', flexDirection: 'column', gap: '20px' }}>
            {/* Runtime Type Selector */}
            <div>
              <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', marginBottom: '8px', fontWeight: 600 }}>
                01 // RUNTIME ARCHITECTURE
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
                {[
                  { id: 'static', title: 'Static Site', desc: 'HTML/CSS/JS, Vite, React, Astro. Served at C speed by Nginx with zero Go I/O.' },
                  { id: 'dynamic', title: 'Dynamic App (Container)', desc: 'Node.js, Python, Go, or custom Dockerfile. Isolated container with env vars & health checks.' },
                ].map(opt => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => setProjectType(opt.id)}
                    style={{
                      textAlign: 'left',
                      padding: '12px 14px',
                      borderRadius: 'var(--radius-sm)',
                      border: `1px solid ${projectType === opt.id ? 'var(--accent-primary)' : 'var(--border-muted)'}`,
                      background: projectType === opt.id ? 'var(--accent-subtle)' : 'var(--bg-surface-1)',
                      cursor: 'pointer',
                    }}
                  >
                    <div style={{ fontSize: '13px', fontWeight: 600, color: projectType === opt.id ? 'var(--accent-primary)' : 'var(--text-primary)', marginBottom: '3px' }}>
                      {opt.title}
                    </div>
                    <div style={{ fontSize: '11px', color: 'var(--text-secondary)', lineHeight: 1.4 }}>{opt.desc}</div>
                  </button>
                ))}
              </div>
              {projectType === 'dynamic' && caps && !caps.docker_available && (
                <div style={{ marginTop: '8px', fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--state-warning)' }}>
                  Note: Docker is not running on this server right now; dynamic builds will execute once deployed on a Docker-enabled Linux host.
                </div>
              )}
            </div>

            {/* Subdomain */}
            <div>
              <label style={{ display: 'block', fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', marginBottom: '8px', fontWeight: 600 }}>
                02 // SUBDOMAIN TARGET
              </label>
              <div style={{ display: 'flex' }}>
                <input
                  type="text"
                  className="form-input"
                  placeholder="my-awesome-app"
                  value={subdomain}
                  onChange={e => setSubdomain(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ''))}
                  style={{ fontFamily: 'var(--font-mono)', borderTopRightRadius: 0, borderBottomRightRadius: 0 }}
                  required
                />
                <span style={{
                  background: 'var(--bg-surface-2)',
                  border: '1px solid var(--border-muted)',
                  borderLeft: 'none',
                  padding: '8px 12px',
                  fontFamily: 'var(--font-mono)',
                  fontSize: '13px',
                  color: 'var(--text-tertiary)',
                  borderTopRightRadius: 'var(--radius-sm)',
                  borderBottomRightRadius: 'var(--radius-sm)',
                  whiteSpace: 'nowrap',
                }}>
                  .geohost.site
                </span>
              </div>
            </div>

            {/* 6 Source Method Tabs */}
            <div>
              <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', marginBottom: '8px', fontWeight: 600 }}>
                03 // DEPLOYMENT SOURCE METHOD
              </div>
              <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap', borderBottom: '1px solid var(--border-subtle)', paddingBottom: '10px', marginBottom: '16px' }}>
                {TABS.map(t => (
                  <button
                    key={t.id}
                    type="button"
                    onClick={() => { setTab(t.id); setErrorMsg('') }}
                    style={{
                      padding: '6px 12px',
                      borderRadius: 'var(--radius-sm)',
                      fontFamily: 'var(--font-mono)',
                      fontSize: '11px',
                      fontWeight: 600,
                      border: `1px solid ${tab === t.id ? 'var(--accent-primary)' : 'var(--border-subtle)'}`,
                      background: tab === t.id ? 'var(--accent-subtle)' : 'var(--bg-surface-1)',
                      color: tab === t.id ? 'var(--accent-primary)' : 'var(--text-secondary)',
                      cursor: 'pointer',
                    }}
                  >
                    {t.label}
                  </button>
                ))}
              </div>

              {/* TAB 1: Archive */}
              {tab === 'archive' && (
                <div
                  onDragOver={(e) => { e.preventDefault(); setDragOver(true) }}
                  onDragLeave={() => setDragOver(false)}
                  onDrop={(e) => { e.preventDefault(); setDragOver(false); if (e.dataTransfer.files[0]) validateArchive(e.dataTransfer.files[0]) }}
                  onClick={() => document.getElementById('archive-input').click()}
                  style={{
                    border: `1px dashed ${dragOver ? 'var(--accent-primary)' : file ? 'var(--state-live)' : 'var(--border-muted)'}`,
                    background: dragOver ? 'var(--accent-subtle)' : file ? 'var(--state-live-bg)' : 'var(--bg-surface-subtle)',
                    borderRadius: 'var(--radius-md)',
                    padding: '28px 20px',
                    textAlign: 'center',
                    cursor: 'pointer',
                  }}
                >
                  <input id="archive-input" type="file" accept=".zip,.tar.gz,.tgz" style={{ display: 'none' }} onChange={e => e.target.files[0] && validateArchive(e.target.files[0])} />
                  {file ? (
                    <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                      <strong style={{ color: 'var(--text-primary)' }}>{file.name}</strong><br />
                      <span style={{ color: 'var(--state-live)' }}>{(file.size / (1024 * 1024)).toFixed(2)} MB · Ready</span>
                    </div>
                  ) : (
                    <div style={{ fontSize: '13px', color: 'var(--text-secondary)' }}>
                      Click or drag &amp; drop a <code>.zip</code>, <code>.tar.gz</code>, or <code>.tgz</code> archive (max 50MB)
                    </div>
                  )}
                </div>
              )}

              {/* TAB 2: Folder */}
              {tab === 'folder' && (
                <div
                  onClick={() => document.getElementById('folder-input').click()}
                  style={{
                    border: `1px dashed ${folderFiles.length ? 'var(--state-live)' : 'var(--border-muted)'}`,
                    background: folderFiles.length ? 'var(--state-live-bg)' : 'var(--bg-surface-subtle)',
                    borderRadius: 'var(--radius-md)',
                    padding: '28px 20px',
                    textAlign: 'center',
                    cursor: 'pointer',
                  }}
                >
                  <input
                    id="folder-input"
                    type="file"
                    webkitdirectory=""
                    directory=""
                    multiple
                    style={{ display: 'none' }}
                    onChange={e => setFolderFiles(Array.from(e.target.files || []))}
                  />
                  {folderFiles.length > 0 ? (
                    <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--state-live)' }}>
                      {folderFiles.length} files selected ({(folderFiles.reduce((s, f) => s + f.size, 0) / 1024).toFixed(1)} KB)
                    </div>
                  ) : (
                    <div style={{ fontSize: '13px', color: 'var(--text-secondary)' }}>
                      Click to select an entire project folder — no zipping required.
                    </div>
                  )}
                </div>
              )}

              {/* TAB 3: Inline Code */}
              {tab === 'inline' && (
                <div style={{ border: '1px solid var(--border-muted)', borderRadius: 'var(--radius-sm)', overflow: 'hidden' }}>
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', background: 'var(--bg-surface-1)', padding: '8px 10px', borderBottom: '1px solid var(--border-subtle)', flexWrap: 'wrap', gap: '6px' }}>
                    <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap' }}>
                      {inlineFiles.map((f, idx) => (
                        <button
                          key={f.path}
                          type="button"
                          onClick={() => setActiveInlineIdx(idx)}
                          style={{
                            fontFamily: 'var(--font-mono)',
                            fontSize: '11px',
                            padding: '3px 8px',
                            borderRadius: 'var(--radius-sm)',
                            border: `1px solid ${activeInlineIdx === idx ? 'var(--accent-primary)' : 'var(--border-subtle)'}`,
                            background: activeInlineIdx === idx ? 'var(--accent-subtle)' : 'var(--bg-surface-0)',
                            color: activeInlineIdx === idx ? 'var(--accent-primary)' : 'var(--text-secondary)',
                            cursor: 'pointer',
                          }}
                        >
                          {f.path}
                        </button>
                      ))}
                    </div>
                    <div style={{ display: 'flex', gap: '4px' }}>
                      <input type="text" className="form-input" placeholder="styles.css" value={newFileName} onChange={e => setNewFileName(e.target.value)} style={{ width: '120px', padding: '3px 8px', fontSize: '11px', fontFamily: 'var(--font-mono)' }} />
                      <button type="button" onClick={addInlineFile} className="btn-secondary" style={{ padding: '3px 8px', fontSize: '11px' }}>+ File</button>
                    </div>
                  </div>
                  <textarea
                    value={inlineFiles[activeInlineIdx]?.content || ''}
                    onChange={e => {
                      const val = e.target.value
                      setInlineFiles(prev => prev.map((item, i) => (i === activeInlineIdx ? { ...item, content: val } : item)))
                    }}
                    spellCheck={false}
                    style={{
                      width: '100%',
                      height: '240px',
                      background: '#0b0b0a',
                      color: '#f5f5ee',
                      border: 'none',
                      padding: '12px',
                      fontFamily: 'var(--font-mono)',
                      fontSize: '12px',
                      outline: 'none',
                      resize: 'vertical',
                    }}
                  />
                </div>
              )}

              {/* TAB 4: Public Git URL */}
              {tab === 'git' && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                  <div>
                    <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>HTTPS REPOSITORY URL (SSRF-VALIDATED)</label>
                    <input type="url" className="form-input" placeholder="https://github.com/username/repository.git" value={repoUrl} onChange={e => setRepoUrl(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                  </div>
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
                    <div>
                      <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>BRANCH</label>
                      <input type="text" className="form-input" value={repoBranch} onChange={e => setRepoBranch(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                    </div>
                    <div>
                      <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>ROOT DIRECTORY (OPTIONAL)</label>
                      <input type="text" className="form-input" placeholder="./" value={rootDir} onChange={e => setRootDir(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                    </div>
                  </div>
                  {projectType === 'static' ? (
                    <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 1fr', gap: '10px' }}>
                      <div>
                        <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>INSTALL CMD</label>
                        <input type="text" className="form-input" placeholder="npm ci" value={installCommand} onChange={e => setInstallCommand(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                      </div>
                      <div>
                        <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>BUILD CMD</label>
                        <input type="text" className="form-input" placeholder="npm run build" value={buildCommand} onChange={e => setBuildCommand(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                      </div>
                      <div>
                        <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>OUTPUT DIR</label>
                        <input type="text" className="form-input" placeholder="dist" value={outputDir} onChange={e => setOutputDir(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                      </div>
                    </div>
                  ) : (
                    <div style={{ display: 'grid', gridTemplateColumns: '2fr 1fr', gap: '10px' }}>
                      <div>
                        <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>START COMMAND (OPTIONAL)</label>
                        <input type="text" className="form-input" placeholder="node server.js" value={startCommand} onChange={e => setStartCommand(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                      </div>
                      <div>
                        <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>CONTAINER PORT</label>
                        <input type="number" className="form-input" value={containerPort} onChange={e => setContainerPort(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }} />
                      </div>
                    </div>
                  )}
                </div>
              )}

              {/* TAB 5: GitHub */}
              {tab === 'github' && (
                <div className="inst-panel-inset">
                  {!ghStatus.connected ? (
                    <div style={{ textAlign: 'center', padding: '18px 12px' }}>
                      <div style={{ fontSize: '13px', color: 'var(--text-secondary)', marginBottom: '12px' }}>
                        Connect your GitHub account for repository picking, auto-deploy webhooks on push, and commit status badges.
                      </div>
                      <a href="/auth/github?mode=connect" className="btn-primary">Connect GitHub Account →</a>
                      {!ghStatus.configured && (
                        <div style={{ marginTop: '10px', fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>
                          Admin: set GITHUB_CLIENT_ID and GITHUB_CLIENT_SECRET env vars on the server to enable OAuth.
                        </div>
                      )}
                    </div>
                  ) : (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                      <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--state-live)' }}>
                        ● CONNECTED AS @{ghStatus.username}
                      </div>
                      <div>
                        <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>REPOSITORY</label>
                        <select className="form-input" value={selectedRepo} onChange={e => handleSelectRepo(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }}>
                          <option value="">{ghLoading ? 'Loading repositories...' : 'Select a repository...'}</option>
                          {ghRepos.map(r => (
                            <option key={r.id} value={r.full_name}>{r.full_name} {r.private ? '(private)' : ''}</option>
                          ))}
                        </select>
                      </div>
                      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
                        <div>
                          <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>BRANCH</label>
                          <select className="form-input" value={repoBranch} onChange={e => setRepoBranch(e.target.value)} style={{ marginTop: '4px', fontFamily: 'var(--font-mono)' }}>
                            {ghBranches.length > 0 ? ghBranches.map(b => <option key={b.name} value={b.name}>{b.name}</option>) : <option value={repoBranch}>{repoBranch}</option>}
                          </select>
                        </div>
                        <div style={{ display: 'flex', alignItems: 'flex-end', paddingBottom: '6px' }}>
                          <label style={{ display: 'flex', alignItems: 'center', gap: '8px', fontSize: '12px', cursor: 'pointer' }}>
                            <input type="checkbox" checked={autoDeploy} onChange={e => setAutoDeploy(e.target.checked)} />
                            Auto-deploy on push (HMAC webhook)
                          </label>
                        </div>
                      </div>
                    </div>
                  )}
                </div>
              )}

              {/* TAB 6: CLI */}
              {tab === 'cli' && (
                <div className="inst-panel-inset" style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', lineHeight: 1.6 }}>
                  <div style={{ color: 'var(--text-secondary)', marginBottom: '8px' }}>
                    1. Create a scoped API token in <Link to="/settings">Settings → API Tokens</Link>.
                  </div>
                  <pre style={{ background: '#0b0b0a', padding: '12px', borderRadius: 'var(--radius-sm)', overflowX: 'auto', margin: '0 0 10px 0' }}>{`export GEOHOST_TOKEN="gh_live_your_token_here"
geohost deploy ./dist --subdomain ${subdomain || 'my-app'} --type ${projectType}`}</pre>
                  <div style={{ color: 'var(--text-secondary)', marginBottom: '6px' }}>Or via cURL (CI/CD / GitHub Actions):</div>
                  <pre style={{ background: '#0b0b0a', padding: '12px', borderRadius: 'var(--radius-sm)', overflowX: 'auto', margin: 0 }}>{`curl -X POST https://geohost.site/api/v1/deploy/archive \\
  -H "Authorization: Bearer $GEOHOST_TOKEN" \\
  -F "subdomain=${subdomain || 'my-app'}" \\
  -F "project_type=${projectType}" \\
  -F "file=@site.tar.gz"`}</pre>
                </div>
              )}
            </div>

            {/* Auto-Detected Requirements & Env Vars (Git / GitHub) */}
            {(tab === 'git' || tab === 'github') && (
              <div className="inst-panel-inset" style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '8px' }}>
                  <div>
                    <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>
                      04 // AUTO-DETECTED CONFIG &amp; ENV VARS
                    </div>
                    <div style={{ fontSize: '11px', color: 'var(--text-tertiary)', marginTop: '2px' }}>
                      {inspecting
                        ? 'Scanning repository for framework and required environment variables...'
                        : inspectInfo
                          ? `Detected ${inspectInfo.framework} (${inspectInfo.recommended_type}${inspectInfo.container_port ? `, port ${inspectInfo.container_port}` : ''}) · ${detectedEnv.length} env var(s) referenced`
                          : 'Inspect the repo before deploying to catch required API keys and runtime settings automatically.'}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => inspectRepo({ url: repoUrl, fullName: tab === 'github' ? selectedRepo : '', branch: repoBranch })}
                    disabled={inspecting || (tab === 'github' ? !selectedRepo : !repoUrl.trim().startsWith('https://'))}
                    className="btn-secondary"
                    style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', padding: '5px 10px' }}
                  >
                    {inspecting ? 'Scanning...' : detectedEnv.length > 0 || inspectInfo ? '↻ Re-scan Repo' : 'Scan Repo Requirements'}
                  </button>
                </div>

                {detectedEnv.length > 0 && (
                  <div style={{ borderTop: '1px solid var(--border-subtle)', paddingTop: '10px' }}>
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '8px' }}>
                      <span style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--accent-primary)', fontWeight: 600 }}>
                        {detectedEnv.length} ENVIRONMENT VARIABLE(S) DETECTED — ENTER VALUES TO ENCRYPT &amp; INJECT (OPTIONAL)
                      </span>
                      <button type="button" onClick={() => setShowEnvStep(!showEnvStep)} className="btn-secondary" style={{ fontSize: '10px', padding: '2px 8px', fontFamily: 'var(--font-mono)' }}>
                        {showEnvStep ? 'Hide' : 'Show'}
                      </button>
                    </div>
                    {showEnvStep && (
                      <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', maxHeight: '260px', overflowY: 'auto', paddingRight: '4px' }}>
                        {detectedEnv.map(ev => (
                          <div key={ev.key} style={{ display: 'grid', gridTemplateColumns: 'minmax(180px, 1fr) 1.4fr', gap: '8px', alignItems: 'center' }}>
                            <div>
                              <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                                <code style={{ fontSize: '11px', fontWeight: 600 }}>{ev.key}</code>
                                <span style={{
                                  fontSize: '9px',
                                  fontFamily: 'var(--font-mono)',
                                  padding: '1px 5px',
                                  borderRadius: '3px',
                                  background: ev.source === 'env.example' ? 'var(--accent-subtle)' : 'var(--bg-surface-2)',
                                  color: ev.source === 'env.example' ? 'var(--accent-primary)' : 'var(--text-tertiary)',
                                  border: '1px solid var(--border-subtle)',
                                }}>
                                  {ev.source}
                                </span>
                              </div>
                              {ev.description && (
                                <div style={{ fontSize: '10px', color: 'var(--text-tertiary)', marginTop: '2px' }}>{ev.description}</div>
                              )}
                            </div>
                            <input
                              type="password"
                              className="form-input"
                              autoComplete="off"
                              placeholder={ev.example || 'Leave blank to skip / add later'}
                              value={envValues[ev.key] || ''}
                              onChange={e => setEnvValues(prev => ({ ...prev, [ev.key]: e.target.value }))}
                              style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}
                            />
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}

            {/* Visibility */}
            {tab !== 'cli' && (
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '10px 14px', background: 'var(--bg-surface-subtle)', border: '1px solid var(--border-subtle)', borderRadius: 'var(--radius-sm)' }}>
                <div>
                  <div style={{ fontSize: '12px', fontWeight: 600 }}>Public Explore Listing</div>
                  <div style={{ fontSize: '11px', color: 'var(--text-tertiary)' }}>List this site on the public Explore gallery once approved.</div>
                </div>
                <button type="button" onClick={() => setIsPublic(!isPublic)} className="btn-secondary" style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', padding: '4px 10px' }}>
                  {isPublic ? 'PUBLIC' : 'PRIVATE'}
                </button>
              </div>
            )}

            {errorMsg && (
              <div style={{ background: 'var(--state-danger-bg)', border: '1px solid var(--state-danger-border)', color: 'var(--state-danger)', padding: '10px 14px', borderRadius: 'var(--radius-sm)', fontSize: '12px', fontFamily: 'var(--font-mono)' }}>
                {errorMsg}
              </div>
            )}

            {tab !== 'cli' && (
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>
                  {phase === 'uploading' ? 'Uploading & running pre-flight security audit...' : '5-stage security pipeline: ACTIVE'}
                </span>
                <button type="submit" disabled={!isSubdomainValid || phase !== 'idle'} className="btn-primary" style={{ padding: '9px 22px' }}>
                  {phase === 'uploading' ? 'Deploying...' : projectType === 'dynamic' ? 'Build & Launch Container →' : 'Deploy to Edge →'}
                </button>
              </div>
            )}
          </div>
        </form>
      )}
      <ConfigImporterPanel />
    </div>
  )
}
