import React, { useState, useEffect, useRef } from 'react'
import { useParams, useNavigate, useSearchParams, Link } from 'react-router-dom'
import StatusBadge from '../components/StatusBadge'
import Toast from '../components/Toast'
import ConfirmModal from '../components/ConfirmModal'
import ProjectToolsPanel from '../components/ProjectToolsPanel'
import SandboxTerminal from '../components/SandboxTerminal'

export default function ProjectDetail() {
  const { id } = useParams()
  const navigate = useNavigate()
  const [searchParams, setSearchParams] = useSearchParams()
  const logRef = useRef(null)

  const [tab, setTabState] = useState(searchParams.get('tab') || 'deployments')
  const setTab = (next) => {
    setTabState(next)
    setSearchParams(prev => {
      const sp = new URLSearchParams(prev)
      sp.set('tab', next)
      return sp
    }, { replace: true })
  }
  const [tomlRaw, setTomlRaw] = useState('')
  const [tomlParsed, setTomlParsed] = useState(null)
  const [tomlBusy, setTomlBusy] = useState(false)
  const [project, setProject] = useState(null)
  const [deployments, setDeployments] = useState([])
  const [envVars, setEnvVars] = useState([])
  const [missingEnv, setMissingEnv] = useState([])
  const [missingEnvDraft, setMissingEnvDraft] = useState({})
  const [probe, setProbe] = useState(null)
  const [probing, setProbing] = useState(false)
  const [edgeErrors, setEdgeErrors] = useState([])
  const [crons, setCrons] = useState([])
  const [cronForm, setCronForm] = useState({ name: '', schedule: '*/5 * * * *', path: '/api/health', method: 'GET' })
  const [notifyConfigured, setNotifyConfigured] = useState(false)
  const [notifyURL, setNotifyURL] = useState('')
  const [missingOptCount, setMissingOptCount] = useState(0)
  const [edgeMetrics, setEdgeMetrics] = useState(null)
  const [canaryHealth, setCanaryHealth] = useState(null)
  const [egressCheckHost, setEgressCheckHost] = useState('')
  const [egressCheckRes, setEgressCheckRes] = useState(null)
  const [captureOn, setCaptureOn] = useState(false)
  const [captures, setCaptures] = useState([])
  const [capMeta, setCapMeta] = useState({ tunnel_online: false, canary_active: false })
  const [selCapture, setSelCapture] = useState(null)
  const [replayTarget, setReplayTarget] = useState('stable')
  const [replayBody, setReplayBody] = useState('')
  const [replayPath, setReplayPath] = useState('')
  const [replayResult, setReplayResult] = useState(null)
  const [replaying, setReplaying] = useState(false)
  const [dbBranches, setDbBranches] = useState([])
  const [newBranchName, setNewBranchName] = useState('')
  const [branchBusy, setBranchBusy] = useState(false)
  const [snapBench, setSnapBench] = useState(null)
  const [snapRunning, setSnapRunning] = useState(false)
  const [healReport, setHealReport] = useState(null)
  const [healing, setHealing] = useState(false)
  const [wsFiles, setWsFiles] = useState([])
  const [wsActivePath, setWsActivePath] = useState('')
  const [wsContent, setWsContent] = useState('')
  const [wsNewFile, setWsNewFile] = useState('')
  const [wsCmd, setWsCmd] = useState('')
  const [wsTerm, setWsTerm] = useState([])
  const [wsBusy, setWsBusy] = useState(false)
  const [rotateDraft, setRotateDraft] = useState({})
  const [rotating, setRotating] = useState(false)
  const [domains, setDomains] = useState([])
  const [systems, setSystems] = useState(null)
  const [breaker, setBreaker] = useState(null)
  const [services, setServices] = useState([])
  const [backups, setBackups] = useState([])
  const [previews, setPreviews] = useState([])
  const [runtimeLogs, setRuntimeLogs] = useState('')
  const [selectedLogs, setSelectedLogs] = useState(null)
  const [selectedManifest, setSelectedManifest] = useState(null)
  const [debugSess, setDebugSess] = useState(null)
  const [debugHistory, setDebugHistory] = useState([])
  const [debugCmd, setDebugCmd] = useState('')
  const [debugRunning, setDebugRunning] = useState(false)
  const [debugRemaining, setDebugRemaining] = useState(0)
  const [cmdPast, setCmdPast] = useState([])
  const [cmdCursor, setCmdCursor] = useState(-1)
  const [toast, setToast] = useState(null)
  const [loading, setLoading] = useState(true)

  // Forms
  const [newEnvKey, setNewEnvKey] = useState('')
  const [newEnvVal, setNewEnvVal] = useState('')
  const [newEnvScope, setNewEnvScope] = useState('both')
  const [bulkEnv, setBulkEnv] = useState('')
  const [bulkScope, setBulkScope] = useState('both')
  const [editingEnvKey, setEditingEnvKey] = useState('')
  const [editingEnvVal, setEditingEnvVal] = useState('')
  const [editingEnvScope, setEditingEnvScope] = useState('both')
  const [confirmState, setConfirmState] = useState(null)
  const [newDomain, setNewDomain] = useState('')
  const [webhookInfo, setWebhookInfo] = useState(null)
  const [settingsForm, setSettingsForm] = useState({})
  const [sysForm, setSysForm] = useState({
    idle_sleep_minutes: 10,
    sleep_mode: 'stop',
    max_requests_per_min: 0,
    max_egress_mb: 0,
    breaker_action: 'fallback',
    egress_mode: 'open',
    egress_allowlist: '',
  })
  const [canaryDepId, setCanaryDepId] = useState('')
  const [canaryWeight, setCanaryWeight] = useState(10)

  const loadAll = async () => {
    try {
      const pRes = await fetch(`/api/v1/projects/${id}`, { credentials: 'include' })
      if (!pRes.ok) throw new Error('Project not found or access denied')
      const p = await pRes.json()
      setProject(p)
      setSettingsForm({
        repo_branch: p.repo_branch || 'main',
        root_dir: p.root_dir || '',
        install_command: p.install_command || '',
        build_command: p.build_command || '',
        start_command: p.start_command || '',
        output_dir: p.output_dir || '',
        container_port: p.container_port || 3000,
        spa_fallback: p.spa_fallback !== false,
        auto_deploy: !!p.auto_deploy,
      })

      const [dRes, eRes, edRes, pbRes, errRes, mtRes, crRes, ntRes, dmRes, sRes, svRes, prRes] = await Promise.all([
        fetch(`/api/v1/projects/${id}/deployments`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/env`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/env/detected`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/probe`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/errors`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/metrics`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/crons`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/notifications`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/domains`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/systems`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/services`, { credentials: 'include' }),
        fetch(`/api/v1/projects/${id}/previews`, { credentials: 'include' }),
      ])
      if (dRes.ok) setDeployments(await dRes.json())
      if (eRes.ok) setEnvVars(await eRes.json())
      if (edRes.ok) {
        const ed = await edRes.json()
        setMissingEnv(Array.isArray(ed.missing) ? ed.missing : [])
        setMissingOptCount(Array.isArray(ed.missing_optional) ? ed.missing_optional.length : 0)
      }
      if (pbRes.ok) setProbe(await pbRes.json())
      if (errRes.ok) setEdgeErrors(await errRes.json())
      if (mtRes.ok) setEdgeMetrics(await mtRes.json())
      if (crRes.ok) setCrons(await crRes.json())
      if (ntRes.ok) {
        const nt = await ntRes.json()
        setNotifyConfigured(!!nt.configured)
      }
      if (dmRes.ok) setDomains(await dmRes.json())
      if (sRes.ok) {
        const sd = await sRes.json()
        setSystems(sd.config)
        setBreaker(sd.breaker)
        if (sd.config) {
          setSysForm({
            idle_sleep_minutes: sd.config.idle_sleep_minutes ?? 10,
            sleep_mode: sd.config.sleep_mode || 'stop',
            max_requests_per_min: sd.config.max_requests_per_min ?? 0,
            max_egress_mb: sd.config.max_egress_mb ?? 0,
            breaker_action: sd.config.breaker_action || 'fallback',
            egress_mode: sd.config.egress_mode || 'open',
            egress_allowlist: sd.config.egress_allowlist || '',
          })
          setCanaryWeight(sd.config.canary_weight || 10)
          if (sd.config.canary_deployment_id) setCanaryDepId(String(sd.config.canary_deployment_id))
        }
      }
      if (svRes.ok) {
        const svd = await svRes.json()
        setServices(svd.services || [])
        setBackups(svd.backups || [])
      }
      if (prRes.ok) setPreviews(await prRes.json())
      fetch(`/api/v1/projects/${id}/canary-health`, { credentials: 'include' })
        .then(r => (r.ok ? r.json() : null))
        .then(d => d && setCanaryHealth(d))
        .catch(() => {})
      fetch(`/api/v1/projects/${id}/captures`, { credentials: 'include' })
        .then(r => (r.ok ? r.json() : null))
        .then(d => {
          if (!d) return
          setCaptureOn(Boolean(d.enabled))
          setCaptures(d.captures || [])
          setCapMeta({ tunnel_online: Boolean(d.tunnel_online), canary_active: Boolean(d.canary_active) })
        })
        .catch(() => {})
      fetch(`/api/v1/projects/${id}/db-branches`, { credentials: 'include' })
        .then(r => (r.ok ? r.json() : null))
        .then(d => d && setDbBranches(d.branches || []))
        .catch(() => {})
      fetch(`/api/v1/projects/${id}/snapshot`, { credentials: 'include' })
        .then(r => (r.ok ? r.json() : null))
        .then(d => d?.has_benchmark && setSnapBench(d.last))
        .catch(() => {})
      fetch(`/api/v1/projects/${id}/workspace/files`, { credentials: 'include' })
        .then(r => (r.ok ? r.json() : null))
        .then(d => d?.files && setWsFiles(d.files))
        .catch(() => {})
      fetch(`/api/v1/projects/${id}/config`, { credentials: 'include' })
        .then(r => (r.ok ? r.json() : null))
        .then(d => {
          if (!d) return
          setTomlRaw(d.raw || '')
          setTomlParsed(d.parsed || null)
        })
        .catch(() => {})
    } catch (err) {
      setToast({ type: 'error', message: err.message })
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { loadAll() }, [id])

  // Auto-poll deployments while any build is queued or actively building
  useEffect(() => {
    const busy = deployments.some(d => d.status === 'queued' || d.status === 'building')
    if (!busy) return
    const timer = setInterval(async () => {
      try {
        const r = await fetch(`/api/v1/projects/${id}/deployments`, { credentials: 'include' })
        if (r.ok) {
          const list = await r.json()
          setDeployments(list)
          if (!list.some(d => d.status === 'queued' || d.status === 'building')) loadAll()
        }
      } catch {
        // ignore transient poll hiccup
      }
    }, 3000)
    return () => clearInterval(timer)
  }, [deployments, id])

  const openLogs = async (depId) => {
    setSelectedManifest(null)
    const res = await fetch(`/api/v1/deployments/${depId}/logs`, { credentials: 'include' })
    if (res.ok) setSelectedLogs(await res.json())
  }

  const openManifest = async (depId) => {
    setSelectedLogs(null)
    const res = await fetch(`/api/v1/deployments/${depId}/manifest`, { credentials: 'include' })
    if (res.ok) setSelectedManifest({ id: depId, data: await res.json() })
  }

  useEffect(() => {
    if (!debugSess?.expires_at) return
    const tick = () => {
      const left = Math.max(0, Math.floor((new Date(debugSess.expires_at).getTime() - Date.now()) / 1000))
      setDebugRemaining(left)
    }
    tick()
    const timer = setInterval(tick, 1000)
    return () => clearInterval(timer)
  }, [debugSess])

  const startDebugShell = async (depId) => {
    setSelectedLogs(null)
    setSelectedManifest(null)
    const res = await fetch(`/api/v1/deployments/${depId}/debug/start`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Could not start debug sandbox' })
    setDebugSess(data)
    setDebugHistory([{ type: 'sys', text: `Attached ephemeral gVisor (${data.runtime}) sandbox ${data.container_id} | --network=none | --read-only | UID 10001 | 10m TTL` }])
    setToast({ type: 'success', message: 'Ephemeral gVisor debug shell started (10m TTL).' })
  }

  const runDebugCmd = async (rawCmd) => {
    const command = (rawCmd !== undefined ? rawCmd : debugCmd).trim()
    if (!command || !debugSess) return
    if (command === 'clear') {
      setDebugHistory([])
      setDebugCmd('')
      return
    }
    setDebugRunning(true)
    setCmdPast(prev => [command, ...prev.slice(0, 30)])
    setCmdCursor(-1)
    setDebugCmd('')
    setDebugHistory(prev => [...prev, { type: 'cmd', text: command }])
    try {
      const res = await fetch(`/api/v1/deployments/${debugSess.deployment_id}/debug/exec`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify({ session_id: debugSess.session_id, command }),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) {
        setDebugHistory(prev => [...prev, { type: 'err', text: data.error || 'Execution error' }])
      } else {
        setDebugHistory(prev => [...prev, { type: data.exit_code === 0 ? 'out' : 'err', text: data.output || `(exit ${data.exit_code})` }])
      }
    } finally {
      setDebugRunning(false)
    }
  }

  const closeDebugShell = async () => {
    if (!debugSess) return
    await fetch(`/api/v1/deployments/${debugSess.deployment_id}/debug/close`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ session_id: debugSess.session_id }),
    })
    setDebugSess(null)
    setDebugHistory([])
    setToast({ type: 'success', message: 'Debug sandbox terminated and removed.' })
  }

  const handleRedeploy = async () => {
    const res = await fetch(`/api/v1/projects/${id}/redeploy`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Redeploy failed' })
    setToast({ type: 'success', message: `Redeploy queued (deployment #${data.deployment_id})` })
    loadAll()
  }

  const handleRollback = async (deploymentId) => {
    const res = await fetch(`/api/v1/projects/${id}/rollback`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ deployment_id: deploymentId }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Rollback failed' })
    setToast({ type: 'success', message: `Rolled back to deployment #${deploymentId}` })
    loadAll()
  }

  const handleSaveSystems = async (e) => {
    e.preventDefault()
    const res = await fetch(`/api/v1/projects/${id}/systems`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({
        idle_sleep_minutes: Number(sysForm.idle_sleep_minutes) || 0,
        sleep_mode: sysForm.sleep_mode,
        max_requests_per_min: Number(sysForm.max_requests_per_min) || 0,
        max_egress_mb: Number(sysForm.max_egress_mb) || 0,
        breaker_action: sysForm.breaker_action,
        egress_mode: sysForm.egress_mode,
        egress_allowlist: sysForm.egress_allowlist,
      }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed saving guardrails' })
    setToast({ type: 'success', message: data.egress_note ? `Saved (note: ${data.egress_note})` : 'Systems guardrails saved & applied.' })
    loadAll()
  }

  const handleResetBreaker = async () => {
    const res = await fetch(`/api/v1/projects/${id}/breaker/reset`, { method: 'POST', credentials: 'include' })
    if (res.ok) {
      setToast({ type: 'success', message: 'Circuit breaker reset and counters cleared.' })
      loadAll()
    }
  }

  const handleSetCanary = async (weightOverride) => {
    const w = weightOverride !== undefined ? weightOverride : Number(canaryWeight)
    const res = await fetch(`/api/v1/projects/${id}/canary`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ deployment_id: Number(canaryDepId) || 0, weight: w }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Canary update failed' })
    setToast({ type: 'success', message: w > 0 ? `Canary active at ${w}% traffic.` : 'Canary track disabled.' })
    loadAll()
  }

  const handleProvisionService = async (serviceType) => {
    const res = await fetch(`/api/v1/projects/${id}/services`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ service_type: serviceType, db_name: 'app' }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || `Failed provisioning ${serviceType}` })
    setToast({ type: 'success', message: `${serviceType} provisioned on ${data.network}. ${data.injected_env} encrypted & injected!` })
    loadAll()
  }

  const handleRemoveService = async (serviceType) => {
    const res = await fetch(`/api/v1/projects/${id}/services/${serviceType}`, { method: 'DELETE', credentials: 'include' })
    if (!res.ok) {
      const d = await res.json().catch(() => ({}))
      return setToast({ type: 'error', message: d.error || `Failed removing ${serviceType}` })
    }
    setToast({ type: 'success', message: `Removed ${serviceType} sidecar.` })
    loadAll()
  }

  const handleBackupPostgres = async () => {
    const res = await fetch(`/api/v1/projects/${id}/services/backup`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Backup failed' })
    setToast({ type: 'success', message: `Snapshot saved: ${data.file_path} (${(data.size_bytes / 1024).toFixed(1)} KB)` })
    loadAll()
  }

  const handleAddEnv = async (e) => {
    e.preventDefault()
    const res = await fetch(`/api/v1/projects/${id}/env`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ key: newEnvKey, value: newEnvVal, is_secret: true, scope: newEnvScope }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed saving env var' })
    setNewEnvKey(''); setNewEnvVal('')
    setToast({ type: 'success', message: `Saved encrypted variable ${data.key}` })
    loadAll()
  }

  const handleBulkEnv = async () => {
    const res = await fetch(`/api/v1/projects/${id}/env`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ bulk: bulkEnv, is_secret: true, scope: bulkScope }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Bulk import failed' })
    setBulkEnv('')
    setToast({ type: 'success', message: `Imported ${data.imported} encrypted variables (${bulkScope})` })
    loadAll()
  }

  const handleSaveInlineEnv = async (key) => {
    const res = await fetch(`/api/v1/projects/${id}/env`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ key, value: editingEnvVal, scope: editingEnvScope }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed updating env var' })
    setEditingEnvKey('')
    setEditingEnvVal('')
    setToast({ type: 'success', message: `Updated ${key} (${data.scope})` })
    loadAll()
  }

  const handleQuickScopeChange = async (key, scope) => {
    const res = await fetch(`/api/v1/projects/${id}/env`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ key, scope }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed updating scope' })
    setToast({ type: 'success', message: `Scope for ${key} set to ${data.scope}` })
    loadAll()
  }

  const handleDeleteEnv = async (key) => {
    await fetch(`/api/v1/projects/${id}/env/${encodeURIComponent(key)}`, { method: 'DELETE', credentials: 'include' })
    setToast({ type: 'success', message: `Removed ${key}` })
    loadAll()
  }

  const handleCreateCron = async (e) => {
    e.preventDefault()
    const res = await fetch(`/api/v1/projects/${id}/crons`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify(cronForm),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed adding cron job' })
    setCronForm({ name: '', schedule: '*/5 * * * *', path: '/api/health', method: 'GET' })
    setToast({ type: 'success', message: `Cron "${data.name}" scheduled (${data.schedule})` })
    loadAll()
  }

  const handleRunCronNow = async (cronId) => {
    const res = await fetch(`/api/v1/projects/${id}/crons/${cronId}`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Cron execution failed' })
    setToast({ type: data.ok ? 'success' : 'error', message: `Cron returned HTTP ${data.status} in ${data.latency_ms}ms` })
    loadAll()
  }

  const handleDeleteCron = async (cronId) => {
    await fetch(`/api/v1/projects/${id}/crons/${cronId}`, { method: 'DELETE', credentials: 'include' })
    setToast({ type: 'success', message: 'Cron job removed.' })
    loadAll()
  }

  const handleClearErrors = async () => {
    await fetch(`/api/v1/projects/${id}/errors`, { method: 'DELETE', credentials: 'include' })
    setEdgeErrors([])
    setToast({ type: 'success', message: 'Cleared recent error buffer.' })
  }

  const handleRestoreBackup = (backupId, filePath) => {
    setConfirmState({
      title: 'Restore Postgres snapshot?',
      message: `Restore database from ${filePath}? Existing data will be overwritten.`,
      confirmLabel: 'Restore Snapshot',
      isDanger: true,
      onConfirm: async () => {
        setConfirmState(null)
        const res = await fetch(`/api/v1/projects/${id}/restore-backup`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          credentials: 'include',
          body: JSON.stringify({ backup_id: backupId }),
        })
        const data = await res.json().catch(() => ({}))
        if (!res.ok) return setToast({ type: 'error', message: data.error || 'Restore failed' })
        setToast({ type: 'success', message: `Restored DB from ${data.file_path}` })
      },
    })
  }

  const handleSaveNotifyWebhook = async (e) => {
    e.preventDefault()
    const res = await fetch(`/api/v1/projects/${id}/notifications`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ webhook_url: notifyURL }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Invalid webhook URL' })
    setNotifyConfigured(!!data.configured)
    setNotifyURL('')
    setToast({ type: 'success', message: data.configured ? 'Notification webhook encrypted & saved.' : 'Notification webhook cleared.' })
  }

  const handleRotateSecrets = async () => {
    const values = Object.fromEntries(
      Object.entries(rotateDraft).filter(([, v]) => typeof v === 'string' && v.trim() !== '')
    )
    if (Object.keys(values).length === 0) {
      return setToast({ type: 'error', message: 'Enter at least one new secret value to rotate.' })
    }
    setRotating(true)
    try {
      const res = await fetch(`/api/v1/projects/${id}/env/rotate`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify({ values, redeploy: true }),
      })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) return setToast({ type: 'error', message: data.error || 'Secret rotation failed' })
      setRotateDraft({})
      setToast({ type: 'success', message: `Rotated ${data.rotated_count} secret(s)${data.deployment_id ? ` — deploy #${data.deployment_id} rolling out!` : '.'}` })
      loadAll()
    } finally {
      setRotating(false)
    }
  }

  const handleTestNotify = async () => {
    const res = await fetch(`/api/v1/projects/${id}/notifications`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Test alert failed' })
    setToast({ type: 'success', message: 'Test alert delivered!' })
  }

  const fmtDuration = (created, finished) => {
    if (!created || !finished) return ''
    const ms = new Date(finished).getTime() - new Date(created).getTime()
    if (!Number.isFinite(ms) || ms <= 0) return ''
    return ms >= 1000 ? `${(ms / 1000).toFixed(ms >= 10000 ? 0 : 1)}s` : `${ms}ms`
  }

  const handleRunProbe = async () => {
    setProbing(true)
    try {
      const res = await fetch(`/api/v1/projects/${id}/probe?live=1`, { method: 'POST', credentials: 'include' })
      const data = await res.json().catch(() => ({}))
      if (!res.ok) return setToast({ type: 'error', message: data.error || 'Probe failed' })
      setProbe(data)
      setToast({ type: data.ok ? 'success' : 'error', message: data.summary || 'Probe complete' })
    } finally {
      setProbing(false)
    }
  }

  const handleSaveMissingEnv = async (redeployAfter = false) => {
    const values = Object.fromEntries(
      Object.entries(missingEnvDraft).filter(([, v]) => typeof v === 'string' && v.trim() !== '')
    )
    if (Object.keys(values).length === 0) {
      return setToast({ type: 'error', message: 'Enter at least one environment variable value.' })
    }
    const res = await fetch(`/api/v1/projects/${id}/env`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ values, is_secret: true }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed saving variables' })
    setMissingEnvDraft({})
    setToast({ type: 'success', message: `Saved ${data.imported} encrypted variable(s)${redeployAfter ? ' — redeploying...' : '.'}` })
    await loadAll()
    if (redeployAfter && project?.repo_url) {
      await handleRedeploy()
    }
  }

  const handleAddDomain = async (e) => {
    e.preventDefault()
    const res = await fetch(`/api/v1/projects/${id}/domains`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ domain: newDomain }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed adding domain' })
    setNewDomain('')
    setToast({ type: 'success', message: `Added ${data.domain}. Configure TXT record to verify.` })
    loadAll()
  }

  const handleVerifyDomain = async (domainId) => {
    const res = await fetch(`/api/v1/projects/${id}/domains/${domainId}/verify`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'DNS verification failed' })
    setToast({ type: 'success', message: `${data.domain} verified and live!` })
    loadAll()
  }

  const handleAuthorizeSSL = async (domainId) => {
    const res = await fetch(`/api/v1/projects/${id}/domains/${domainId}/ssl`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'SSL check failed' })
    setToast({ type: 'success', message: data.note || 'TLS authorized for Caddy On-Demand SSL.' })
    loadAll()
  }

  const handleDeleteDomain = async (domainId) => {
    await fetch(`/api/v1/projects/${id}/domains/${domainId}`, { method: 'DELETE', credentials: 'include' })
    setToast({ type: 'success', message: 'Domain removed' })
    loadAll()
  }

  const handleRuntimeAction = async (action) => {
    if (action === 'logs') {
      const res = await fetch(`/api/v1/projects/${id}/runtime/logs?tail=200`, { credentials: 'include' })
      const data = await res.json().catch(() => ({}))
      if (res.ok) setRuntimeLogs(data.logs || '(no logs yet)')
      else setToast({ type: 'error', message: data.error || 'Failed loading logs' })
      return
    }
    const res = await fetch(`/api/v1/projects/${id}/runtime/${action}`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || `Failed to ${action}` })
    setToast({ type: 'success', message: `Container ${action} succeeded (${data.status})` })
    loadAll()
  }

  const handleSaveSettings = async (e) => {
    e.preventDefault()
    const res = await fetch(`/api/v1/projects/${id}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify({ ...settingsForm, container_port: Number(settingsForm.container_port) || 3000 }),
    })
    if (!res.ok) return setToast({ type: 'error', message: 'Failed saving settings' })
    setToast({ type: 'success', message: 'Project settings saved.' })
    loadAll()
  }

  const handleRotateWebhook = async () => {
    const res = await fetch(`/api/v1/projects/${id}/webhook`, { method: 'POST', credentials: 'include' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) return setToast({ type: 'error', message: data.error || 'Failed rotating secret' })
    setWebhookInfo(data)
    setToast({ type: 'success', message: 'Webhook secret generated. Copy it now!' })
  }

  const handleDeleteProject = () => {
    setConfirmState({
      title: `Permanently delete ${project.subdomain}?`,
      message: 'This removes all releases, domains, env vars, sidecar databases, and containers. This cannot be undone.',
      confirmLabel: 'Delete Permanently',
      isDanger: true,
      onConfirm: async () => {
        setConfirmState(null)
        const res = await fetch(`/api/v1/projects/${id}`, { method: 'DELETE', credentials: 'include' })
        if (res.ok) navigate('/dashboard')
        else setToast({ type: 'error', message: 'Failed deleting project' })
      },
    })
  }

  if (loading) return <div className="inst-main" style={{ fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>Loading workspace...</div>
  if (!project) return <div className="inst-main"><div className="inst-panel">Project not found. <Link to="/dashboard">Back to My Sites</Link></div></div>

  const isDynamic = project.project_type === 'dynamic'
  const tabs = [
    { id: 'deployments', label: 'Deployments & Manifests' },
    { id: 'systems', label: `Systems & Stack${services.length ? ` (${services.length})` : ''}` },
    { id: 'env', label: `Env Vars (${envVars.length}${missingEnv.length ? ` · ${missingEnv.length} missing` : ''})` },
    { id: 'domains', label: `Custom Domains (${domains.length})` },
    ...(isDynamic ? [{ id: 'runtime', label: 'Container Runtime' }, { id: 'replay', label: `Replay Debugger${captures.length ? ` (${captures.length})` : ''}` }] : []),
    { id: 'workspace', label: 'Cloud Workspace' },
    { id: 'settings', label: 'Settings' },
  ]

  return (
    <div className="inst-main">
      {toast && <Toast type={toast.type} message={toast.message} onClose={() => setToast(null)} />}

      <section className="inst-masthead">
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', flexWrap: 'wrap', gap: '16px' }}>
          <div>
            <Link to="/dashboard" style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>← My Sites</Link>
            <div style={{ display: 'flex', alignItems: 'center', gap: '10px', marginTop: '6px' }}>
              <h1 className="inst-title" style={{ margin: 0 }}>{project.subdomain}</h1>
              <StatusBadge status={project.status} />
              <span className="badge" style={{ background: isDynamic ? 'var(--accent-subtle)' : 'var(--bg-surface-2)', color: isDynamic ? 'var(--accent-primary)' : 'var(--text-secondary)', border: '1px solid var(--border-muted)' }}>
                {isDynamic ? 'DYNAMIC' : 'STATIC'}
              </span>
              {breaker?.tripped && <span className="badge badge-rejected">BREAKER TRIPPED</span>}
            </div>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-secondary)', marginTop: '6px' }}>
              <a href={`https://${project.subdomain}.geohost.site`} target="_blank" rel="noreferrer">{project.subdomain}.geohost.site ↗</a>
              {project.repo_full_name && <span> · {project.repo_full_name} ({project.repo_branch})</span>}
              <span> · Audit: {project.scan_score}/100</span>
            </div>
          </div>
          <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
            {project.repo_url && <button onClick={handleRedeploy} className="btn-primary">↻ Redeploy</button>}
            <Link to={`/analytics?project_id=${project.id}`} className="btn-secondary">Analytics →</Link>
          </div>
        </div>

        <div style={{ display: 'flex', gap: '6px', marginTop: '22px', flexWrap: 'wrap' }}>
          {tabs.map(t => (
            <button
              key={t.id}
              onClick={() => { setTab(t.id); if (t.id === 'runtime') handleRuntimeAction('logs') }}
              style={{
                padding: '6px 12px',
                borderRadius: 'var(--radius-sm)',
                fontFamily: 'var(--font-mono)',
                fontSize: '11px',
                fontWeight: 600,
                border: `1px solid ${tab === t.id ? 'var(--accent-primary)' : 'var(--border-subtle)'}`,
                background: tab === t.id ? 'var(--accent-subtle)' : 'var(--bg-surface-0)',
                color: tab === t.id ? 'var(--accent-primary)' : 'var(--text-secondary)',
                cursor: 'pointer',
              }}
            >
              {t.label}
            </button>
          ))}
        </div>
      </section>

      {/* DEPLOYMENTS */}
      {tab === 'deployments' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          {missingEnv.some(v => !v.optional) && (
            <div className="inst-panel" style={{ borderColor: 'var(--accent-primary)', background: 'var(--accent-subtle)', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '10px' }}>
              <div style={{ fontSize: '12px' }}>
                <strong style={{ color: 'var(--accent-primary)', fontFamily: 'var(--font-mono)' }}>
                  ⚠ {missingEnv.filter(v => !v.optional).length} REQUIRED ENV VAR(S) NOT CONFIGURED
                </strong>
                <div style={{ color: 'var(--text-secondary)', fontFamily: 'var(--font-mono)', fontSize: '11px', marginTop: '3px' }}>
                  {missingEnv.filter(v => !v.optional).slice(0, 6).map(v => v.key).join(', ')}{missingOptCount > 0 ? ` (+${missingOptCount} optional)` : ''}
                </div>
              </div>
              <button onClick={() => setTab('env')} className="btn-primary" style={{ fontSize: '11px', padding: '6px 12px' }}>
                Configure Env Vars →
              </button>
            </div>
          )}
          {isDynamic && (
            <div className="inst-panel" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '10px' }}>
              <div>
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', fontWeight: 600, color: probe?.ok ? 'var(--state-live)' : probe?.checked_at ? 'var(--accent-primary)' : 'var(--text-tertiary)' }}>
                  {probe?.ok ? '● SYNTHETIC PROBE HEALTHY' : probe?.checked_at ? '● SYNTHETIC PROBE DEGRADED' : '○ SYNTHETIC PROBE NOT RUN YET'}
                </div>
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-secondary)', marginTop: '3px' }}>
                  {probe?.summary || 'Checks / and /api/health directly inside the running container.'}
                </div>
                {Array.isArray(probe?.routes) && probe.routes.length > 0 && (
                  <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', marginTop: '6px' }}>
                    {probe.routes.map(rt => (
                      <span key={rt.path} style={{
                        fontFamily: 'var(--font-mono)',
                        fontSize: '10px',
                        padding: '2px 7px',
                        borderRadius: '3px',
                        background: 'var(--bg-surface-2)',
                        border: `1px solid ${rt.ok ? 'var(--state-live)' : 'var(--state-danger)'}`,
                        color: rt.ok ? 'var(--state-live)' : 'var(--state-danger)',
                      }}>
                        {rt.path} → {rt.status || 'ERR'} ({rt.latency_ms}ms)
                      </span>
                    ))}
                  </div>
                )}
              </div>
              <button onClick={handleRunProbe} disabled={probing || project.runtime_status !== 'running'} className="btn-secondary" style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', padding: '6px 12px' }}>
                {probing ? 'Probing...' : '↻ Run Probe'}
              </button>
            </div>
          )}
          {isDynamic && edgeMetrics && edgeMetrics.total_requests > 0 && (
            <div className="inst-panel" style={{ fontFamily: 'var(--font-mono)' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '10px', flexWrap: 'wrap', gap: '8px' }}>
                <span style={{ fontSize: '11px', fontWeight: 600, color: 'var(--accent-primary)' }}>
                  ● LIVE EDGE PULSE ({edgeMetrics.total_requests} REQ WINDOW · ZERO DB OVERHEAD)
                </span>
                <span style={{ fontSize: '11px', color: 'var(--text-secondary)' }}>
                  Cache hit: <strong style={{ color: 'var(--state-live)' }}>{Math.round((edgeMetrics.cache_hit_ratio || 0) * 100)}%</strong> ({edgeMetrics.cache_hits} hit / {edgeMetrics.cache_misses} miss)
                </span>
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(110px, 1fr))', gap: '8px', marginBottom: '10px' }}>
                {[
                  { k: 'P50 LATENCY', v: `${edgeMetrics.p50_ms}ms` },
                  { k: 'P95 LATENCY', v: `${edgeMetrics.p95_ms}ms` },
                  { k: 'P99 LATENCY', v: `${edgeMetrics.p99_ms}ms` },
                  { k: '2XX OK', v: edgeMetrics.status_2xx, c: 'var(--state-live)' },
                  { k: '4XX / 5XX', v: `${edgeMetrics.status_4xx} / ${edgeMetrics.status_5xx}`, c: edgeMetrics.status_5xx > 0 ? 'var(--state-danger)' : 'var(--text-secondary)' },
                  { k: 'EGRESS', v: `${(edgeMetrics.bytes_out / 1024).toFixed(1)} KB` },
                ].map(m => (
                  <div key={m.k} className="inst-panel-inset" style={{ padding: '8px 10px' }}>
                    <div style={{ fontSize: '9px', color: 'var(--text-tertiary)' }}>{m.k}</div>
                    <div style={{ fontSize: '15px', fontWeight: 700, color: m.c || 'var(--text-primary)', marginTop: '2px' }}>{m.v}</div>
                  </div>
                ))}
              </div>
              {Array.isArray(edgeMetrics.top_paths) && edgeMetrics.top_paths.length > 0 && (
                <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', fontSize: '10px' }}>
                  {edgeMetrics.top_paths.slice(0, 6).map(tp => (
                    <span key={tp.path} style={{ padding: '2px 7px', borderRadius: '3px', background: 'var(--bg-surface-2)', border: '1px solid var(--border-subtle)', color: 'var(--text-secondary)' }}>
                      <code>{tp.path}</code> · {tp.requests}× ({tp.avg_ms}ms)
                    </span>
                  ))}
                </div>
              )}
            </div>
          )}
          <div className="inst-table-container">
            <table className="inst-table">
              <thead>
                <tr>
                  <th>Release</th>
                  <th>Source</th>
                  <th>Status</th>
                  <th>Commit / Branch</th>
                  <th>Score</th>
                  <th>Duration</th>
                  <th>Created</th>
                  <th style={{ textAlign: 'right' }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {deployments.map(d => (
                  <tr key={d.id}>
                    <td style={{ fontFamily: 'var(--font-mono)', fontWeight: 600 }}>
                      #{d.id} {d.is_active && <span style={{ color: 'var(--state-live)', fontSize: '10px', marginLeft: '6px' }}>ACTIVE</span>}
                    </td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', textTransform: 'uppercase' }}>{d.source}</td>
                    <td><StatusBadge status={d.status} /></td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)' }}>
                      {d.commit_sha ? `${d.commit_sha} · ` : ''}{d.branch || '—'}
                      {d.commit_msg ? <div style={{ color: 'var(--text-tertiary)', fontSize: '10px' }}>{d.commit_msg}</div> : null}
                    </td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{d.scan_score}/100</td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)' }}>{fmtDuration(d.created_at, d.finished_at) || '—'}</td>
                    <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>{new Date(d.created_at).toLocaleString()}</td>
                    <td style={{ textAlign: 'right' }}>
                      <div style={{ display: 'inline-flex', gap: '6px' }}>
                        <button onClick={() => openLogs(d.id)} className="btn-secondary" style={{ padding: '4px 9px', fontSize: '11px' }}>Logs</button>
                        <button onClick={() => openManifest(d.id)} className="btn-secondary" style={{ padding: '4px 9px', fontSize: '11px' }}>Manifest</button>
                        {(d.status === 'failed' || d.status === 'rejected') && (
                          <button onClick={() => startDebugShell(d.id)} className="btn-danger" style={{ padding: '4px 9px', fontSize: '11px' }}>Debug Shell</button>
                        )}
                        {!d.is_active && (d.status === 'live' || d.status === 'approved') && d.release_path && (
                          <button onClick={() => handleRollback(d.id)} className="btn-primary" style={{ padding: '4px 9px', fontSize: '11px' }}>Rollback</button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {selectedLogs && (
            <div className="inst-panel">
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '10px', flexWrap: 'wrap', gap: '8px' }}>
                <strong style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}>Deployment #{selectedLogs.deployment_id} Logs ({selectedLogs.status}) · <span style={{ color: 'var(--state-live)' }}>Secrets Redacted</span></strong>
                <div style={{ display: 'flex', gap: '6px' }}>
                  {(selectedLogs.status === 'failed' || selectedLogs.error_message) && (
                    <button
                      type="button"
                      className="btn-primary"
                      style={{ padding: '2px 10px', fontSize: '11px' }}
                      disabled={healing}
                      onClick={async () => {
                        setHealing(true)
                        try {
                          const res = await fetch(`/api/v1/deployments/${selectedLogs.deployment_id}/diagnose`, { credentials: 'include' })
                          if (res.ok) setHealReport(await res.json())
                        } finally {
                          setHealing(false)
                        }
                      }}
                    >
                      {healing ? 'Diagnosing...' : '⚡ Auto-Heal Diagnose'}
                    </button>
                  )}
                  <button onClick={() => { setSelectedLogs(null); setHealReport(null) }} className="btn-secondary" style={{ padding: '2px 8px', fontSize: '11px' }}>Close</button>
                </div>
              </div>
              {healReport && healReport.deployment_id === selectedLogs.deployment_id && (
                <div style={{ marginBottom: '12px', padding: '12px', background: '#141513', border: '1px solid var(--accent-primary)', borderRadius: 'var(--radius-sm)' }}>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', fontWeight: 700, color: 'var(--accent-primary)', marginBottom: '8px' }}>
                    AUTO-HEAL ENGINE: {healReport.summary}
                  </div>
                  {(healReport.patches || []).map(pt => (
                    <div key={pt.id} style={{ marginBottom: '10px' }}>
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '6px', marginBottom: '4px' }}>
                        <span style={{ fontSize: '12px', fontWeight: 600 }}>{pt.title} <code style={{ fontSize: '10px', color: 'var(--text-tertiary)' }}>({pt.file} · {pt.confidence})</code></span>
                        {pt.action_kind === 'redeploy_env' && (
                          <button
                            type="button"
                            className="btn-success"
                            style={{ fontSize: '10px', padding: '2px 8px' }}
                            onClick={async () => {
                              const res = await fetch(`/api/v1/deployments/${selectedLogs.deployment_id}/autoheal`, {
                                method: 'POST', credentials: 'include',
                                headers: { 'Content-Type': 'application/json' },
                                body: JSON.stringify({ patch_id: pt.id }),
                              })
                              const d = await res.json().catch(() => ({}))
                              if (!res.ok) setToast({ type: 'error', message: d.error || 'Auto-heal failed' })
                              else {
                                setToast({ type: 'success', message: `Applied fix "${pt.id}" and queued deploy #${d.deployment_id}.` })
                                loadAll()
                              }
                            }}
                          >
                            Apply Fix &amp; Redeploy
                          </button>
                        )}
                      </div>
                      <div style={{ fontSize: '11px', color: 'var(--text-secondary)', marginBottom: '4px' }}>{pt.root_cause}</div>
                      <pre style={{ margin: 0, padding: '8px', background: '#0b0b0a', borderRadius: 'var(--radius-sm)', fontFamily: 'var(--font-mono)', fontSize: '10px', overflowX: 'auto' }}>{pt.unified_diff}</pre>
                    </div>
                  ))}
                </div>
              )}
              {selectedLogs.error_message && <div style={{ color: 'var(--state-danger)', fontFamily: 'var(--font-mono)', fontSize: '11px', marginBottom: '8px' }}>Error: {selectedLogs.error_message}</div>}
              <pre ref={logRef} style={{ background: '#0b0b0a', padding: '12px', borderRadius: 'var(--radius-sm)', fontFamily: 'var(--font-mono)', fontSize: '11px', maxHeight: '300px', overflowY: 'auto', margin: 0, whiteSpace: 'pre-wrap' }}>
                {selectedLogs.logs || '(no logs recorded)'}
              </pre>
            </div>
          )}
          {selectedManifest && (
            <div className="inst-panel">
              <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: '10px' }}>
                <strong style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}>Immutable Build Manifest — Release #{selectedManifest.id}</strong>
                <button onClick={() => setSelectedManifest(null)} className="btn-secondary" style={{ padding: '2px 8px', fontSize: '11px' }}>Close</button>
              </div>
              <pre style={{ background: '#0b0b0a', padding: '12px', borderRadius: 'var(--radius-sm)', fontFamily: 'var(--font-mono)', fontSize: '11px', maxHeight: '300px', overflowY: 'auto', margin: 0 }}>
                {JSON.stringify(selectedManifest.data, null, 2)}
              </pre>
            </div>
          )}
          {debugSess && (
            <div className="inst-panel" style={{ borderColor: 'var(--accent-primary)' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '10px', flexWrap: 'wrap', gap: '8px' }}>
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                  <strong style={{ color: 'var(--accent-primary)' }}>EPHEMERAL DEBUG SHELL</strong> · gVisor ({debugSess.runtime}) · <code>--network=none</code> · <code>--read-only</code> · TTL {Math.floor(debugRemaining / 60)}:{String(debugRemaining % 60).padStart(2, '0')}
                </div>
                <div style={{ display: 'flex', gap: '6px' }}>
                  {['ls -la', 'cat package.json', 'cat Dockerfile', 'id'].map(q => (
                    <button key={q} type="button" onClick={() => runDebugCmd(q)} disabled={debugRunning} className="btn-secondary" style={{ padding: '2px 7px', fontSize: '10px', fontFamily: 'var(--font-mono)' }}>{q}</button>
                  ))}
                  <button type="button" onClick={closeDebugShell} className="btn-danger" style={{ padding: '2px 9px', fontSize: '11px' }}>Terminate Sandbox</button>
                </div>
              </div>
              <div style={{ background: '#090908', border: '1px solid var(--border-subtle)', borderRadius: 'var(--radius-sm)', padding: '12px', fontFamily: 'var(--font-mono)', fontSize: '12px', maxHeight: '320px', overflowY: 'auto', marginBottom: '8px' }}>
                {debugHistory.map((item, i) => (
                  <pre key={i} style={{
                    margin: '0 0 6px 0',
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-word',
                    color: item.type === 'cmd' ? 'var(--accent-primary)' : item.type === 'err' ? 'var(--state-danger)' : item.type === 'sys' ? 'var(--state-live)' : '#e5e7e2',
                  }}>
                    {item.type === 'cmd' ? `geohost-debug:/workspace$ ${item.text}` : item.text}
                  </pre>
                ))}
              </div>
              <form onSubmit={e => { e.preventDefault(); runDebugCmd() }} style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                <span style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--accent-primary)', whiteSpace: 'nowrap' }}>geohost-debug:/workspace$</span>
                <input
                  type="text"
                  className="form-input"
                  value={debugCmd}
                  disabled={debugRunning}
                  placeholder="ls -la, cat package.json, clear..."
                  onChange={e => setDebugCmd(e.target.value)}
                  onKeyDown={e => {
                    if (e.key === 'ArrowUp' && cmdPast.length > 0) {
                      const next = Math.min(cmdPast.length - 1, cmdCursor + 1)
                      setCmdCursor(next)
                      setDebugCmd(cmdPast[next])
                    } else if (e.key === 'ArrowDown') {
                      const next = Math.max(-1, cmdCursor - 1)
                      setCmdCursor(next)
                      setDebugCmd(next === -1 ? '' : cmdPast[next])
                    }
                  }}
                  style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}
                />
                <button type="submit" disabled={debugRunning || !debugCmd.trim()} className="btn-primary" style={{ padding: '7px 14px' }}>
                  {debugRunning ? '...' : 'Run'}
                </button>
              </form>
            </div>
          )}
        </div>
      )}

      {/* SYSTEMS & STACK (v4.0) */}
      {tab === 'systems' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          {/* Live Circuit Breaker Telemetry */}
          <div className="inst-panel">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '12px', flexWrap: 'wrap', gap: '8px' }}>
              <div>
                <h3 style={{ margin: 0, fontSize: '15px' }}>Hard Spend &amp; Egress Circuit Breaker</h3>
                <div style={{ fontSize: '12px', color: 'var(--text-secondary)' }}>Real-time deterministic cutoffs enforced inside the Go dynamic edge proxy — prevents runaway bills or bot spikes.</div>
              </div>
              {breaker?.tripped && <button onClick={handleResetBreaker} className="btn-success">Reset Tripped Breaker</button>}
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: '10px', fontFamily: 'var(--font-mono)', fontSize: '12px', marginBottom: '16px' }}>
              <div className="inst-panel-inset">Requests / Min<br /><strong>{breaker?.requests_this_min ?? 0} / {sysForm.max_requests_per_min || '∞'}</strong></div>
              <div className="inst-panel-inset">Egress Used<br /><strong>{(breaker?.egress_mb ?? 0).toFixed(2)} MB / {sysForm.max_egress_mb || '∞'} MB</strong></div>
              <div className="inst-panel-inset">Total Requests<br /><strong>{breaker?.total_requests ?? 0}</strong></div>
              <div className="inst-panel-inset">Status<br /><strong style={{ color: breaker?.tripped ? 'var(--state-danger)' : 'var(--state-live)' }}>{breaker?.tripped ? 'TRIPPED' : 'ARMED'}</strong></div>
            </div>

            <form onSubmit={handleSaveSystems} style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(170px, 1fr))', gap: '10px' }}>
              <div>
                <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>SCALE-TO-ZERO IDLE (MIN, 0=OFF)</label>
                <input type="number" min="0" max="120" className="form-input" value={sysForm.idle_sleep_minutes} onChange={e => setSysForm({ ...sysForm, idle_sleep_minutes: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
              </div>
              <div>
                <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>SLEEP MODE</label>
                <select className="form-input" value={sysForm.sleep_mode} onChange={e => setSysForm({ ...sysForm, sleep_mode: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }}>
                  <option value="stop">Stop (Free 100% RAM)</option>
                  <option value="pause">Pause (cgroups &lt;1ms wake)</option>
                </select>
              </div>
              <div>
                <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>MAX REQ / MIN (0=∞)</label>
                <input type="number" min="0" className="form-input" value={sysForm.max_requests_per_min} onChange={e => setSysForm({ ...sysForm, max_requests_per_min: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
              </div>
              <div>
                <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>HARD EGRESS CAP MB (0=∞)</label>
                <input type="number" min="0" className="form-input" value={sysForm.max_egress_mb} onChange={e => setSysForm({ ...sysForm, max_egress_mb: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
              </div>
              <div>
                <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>BREAKER ACTION</label>
                <select className="form-input" value={sysForm.breaker_action} onChange={e => setSysForm({ ...sysForm, breaker_action: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }}>
                  <option value="fallback">Fallback Page (503)</option>
                  <option value="throttle">Throttle (429)</option>
                  <option value="suspend">Suspend Container</option>
                </select>
              </div>
              <div style={{ gridColumn: '1 / -1', display: 'grid', gridTemplateColumns: '180px 1fr', gap: '10px' }}>
                <div>
                  <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>OUTBOUND EGRESS POLICY</label>
                  <select className="form-input" value={sysForm.egress_mode} onChange={e => setSysForm({ ...sysForm, egress_mode: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }}>
                    <option value="open">Open (IMDS Blocked)</option>
                    <option value="allowlist">Allowlist Only</option>
                    <option value="deny_all">Deny All Outbound</option>
                  </select>
                </div>
                <div>
                  <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>ALLOWLISTED DOMAINS / IPS (COMMA-SEPARATED)</label>
                  <input className="form-input" placeholder="api.stripe.com, api.openai.com" value={sysForm.egress_allowlist} onChange={e => setSysForm({ ...sysForm, egress_allowlist: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
                </div>
              </div>
              <div><button type="submit" className="btn-primary">Save &amp; Apply Guardrails</button></div>
            </form>
            <div style={{ marginTop: '14px', paddingTop: '12px', borderTop: '1px solid var(--border-subtle)' }}>
              <div style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)', marginBottom: '6px' }}>ZERO-TRUST DNS-PINNING SIMULATOR (BLOCKS RAW IPS, IMDS &amp; DNS REBINDING)</div>
              <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                <input className="form-input" placeholder="api.stripe.com or 169.254.169.254" value={egressCheckHost} onChange={e => setEgressCheckHost(e.target.value)} style={{ flex: 1, minWidth: '220px', fontFamily: 'var(--font-mono)' }} />
                <button type="button" className="btn-secondary" onClick={async () => {
                  if (!egressCheckHost.trim()) return
                  const res = await fetch(`/api/v1/projects/${project.id}/egress-check`, {
                    method: 'POST', credentials: 'include',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ domain: egressCheckHost.trim() }),
                  })
                  if (res.ok) setEgressCheckRes(await res.json())
                  else {
                    const errD = await res.json().catch(() => ({}))
                    setToast({ type: 'error', message: errD.error || 'Egress check failed' })
                  }
                }}>Test Egress Policy</button>
              </div>
              {egressCheckRes && (
                <div style={{ marginTop: '8px', fontFamily: 'var(--font-mono)', fontSize: '11px', padding: '8px 10px', background: '#0b0b0a', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)' }}>
                  <strong style={{ color: egressCheckRes.action === 'allow' ? 'var(--state-live)' : 'var(--state-danger)' }}>{egressCheckRes.action.toUpperCase()}</strong>
                  {' · '}{egressCheckRes.domain}{' — '}{egressCheckRes.reason}
                  {egressCheckRes.pinned_ips?.length > 0 && <span style={{ color: 'var(--text-tertiary)' }}> (pinned: {egressCheckRes.pinned_ips.join(', ')})</span>}
                </div>
              )}
            </div>
          </div>

          {/* Canary Traffic Splitting */}
          {isDynamic && (
            <div className="inst-panel">
              <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Canary Traffic Splitting</h3>
              <p style={{ margin: '0 0 12px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
                Split live traffic between stable and a canary release container (`X-GeoHost-Track: stable|canary`).
              </p>
              <div style={{ display: 'flex', gap: '10px', alignItems: 'center', flexWrap: 'wrap' }}>
                <select className="form-input" value={canaryDepId} onChange={e => setCanaryDepId(e.target.value)} style={{ width: '240px', fontFamily: 'var(--font-mono)' }}>
                  <option value="">Select release image...</option>
                  {deployments.filter(d => d.release_path).map(d => (
                    <option key={d.id} value={d.id}>#{d.id} {d.branch || ''} ({d.status})</option>
                  ))}
                </select>
                <label style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                  Weight: {canaryWeight}%
                  <input type="range" min="1" max="100" value={canaryWeight} onChange={e => setCanaryWeight(e.target.value)} style={{ marginLeft: '8px', verticalAlign: 'middle' }} />
                </label>
                <button onClick={() => handleSetCanary()} disabled={!canaryDepId} className="btn-primary">Enable Canary</button>
                {systems?.canary_weight > 0 && <button onClick={() => handleSetCanary(0)} className="btn-danger">Disable ({systems.canary_weight}%)</button>}
              </div>
              {canaryHealth && (
                <div style={{ marginTop: '10px', fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', background: '#0b0b0a', padding: '8px 10px', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)' }}>
                  Auto-Rollback Guard: 5xx &gt; <strong>{canaryHealth.max_error_budget_pct}%</strong> (min N={canaryHealth.min_sample_size}) ·
                  Stable: <strong>{canaryHealth.stable_requests} req / {canaryHealth.stable_5xx} 5xx</strong> ·
                  Canary: <strong>{canaryHealth.canary_requests} req / {canaryHealth.canary_5xx} 5xx</strong> ·
                  Read-Only Shadow: <strong>{canaryHealth.shadow_requests} req ({canaryHealth.shadow_avg_ms}ms avg)</strong>
                  {canaryHealth.auto_rolled_back && <span style={{ color: 'var(--state-danger)', marginLeft: '8px', fontWeight: 700 }}>● AUTO-ROLLED BACK</span>}
                </div>
              )}
            </div>
          )}

          {/* Private Multi-Service Stack (Postgres + Redis) */}
          <div className="inst-panel">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '12px', flexWrap: 'wrap', gap: '8px' }}>
              <div>
                <h3 style={{ margin: 0, fontSize: '15px' }}>Private Stack Services (Zero Public Ports)</h3>
                <div style={{ fontSize: '12px', color: 'var(--text-secondary)' }}>Co-located PostgreSQL 16 &amp; Redis 7 on an isolated per-project Docker bridge. Credentials auto-encrypt into <code>DATABASE_URL</code> / <code>REDIS_URL</code>.</div>
              </div>
              <div style={{ display: 'flex', gap: '6px' }}>
                <button onClick={() => handleProvisionService('postgres')} className="btn-primary">+ PostgreSQL 16</button>
                <button onClick={() => handleProvisionService('redis')} className="btn-secondary">+ Redis 7</button>
                {services.some(s => s.service_type === 'postgres') && (
                  <button onClick={handleBackupPostgres} className="btn-success">Snapshot pg_dump</button>
                )}
              </div>
            </div>
            {services.length === 0 ? (
              <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-tertiary)' }}>No private sidecar services attached yet.</div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                {services.map(s => (
                  <div key={s.id} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                      <strong style={{ textTransform: 'uppercase', color: 'var(--accent-primary)' }}>{s.service_type}</strong> · container <code>{s.container_id}</code> · net <code>{s.network_name}</code>
                    </div>
                    <button onClick={() => handleRemoveService(s.service_type)} className="btn-danger">Remove</button>
                  </div>
                ))}
              </div>
            )}
            {backups.length > 0 && (
              <div style={{ marginTop: '12px', display: 'flex', flexDirection: 'column', gap: '6px' }}>
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600 }}>TIME-TRAVEL DB SNAPSHOTS</div>
                {backups.map(b => (
                  <div key={b.id} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                    <span>
                      <code>{b.file_path}</code> ({(b.size_bytes / 1024).toFixed(1)} KB)
                      {b.deployment_id > 0 && <span style={{ color: 'var(--accent-primary)', marginLeft: '6px' }}>· paired deploy #{b.deployment_id}</span>}
                    </span>
                    <button onClick={() => handleRestoreBackup(b.id, b.file_path)} className="btn-secondary" style={{ fontSize: '10px', padding: '3px 8px' }}>Restore DB</button>
                  </div>
                ))}
              </div>
            )}
            {services.some(s => s.service_type === 'postgres') && (
              <div style={{ marginTop: '14px', paddingTop: '12px', borderTop: '1px solid var(--border-subtle)' }}>
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', fontWeight: 600, marginBottom: '6px' }}>
                  NEON-STYLE DATABASE BRANCHES (AUTO-CLONED PER PR PREVIEW, ZERO DOWNTIME)
                </div>
                <form
                  onSubmit={async (e) => {
                    e.preventDefault()
                    if (!newBranchName.trim()) return
                    setBranchBusy(true)
                    try {
                      const res = await fetch(`/api/v1/projects/${project.id}/db-branches`, {
                        method: 'POST', credentials: 'include',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ name: newBranchName.trim() }),
                      })
                      const d = await res.json().catch(() => ({}))
                      if (!res.ok) setToast({ type: 'error', message: d.error || 'Branch clone failed' })
                      else {
                        setToast({ type: 'success', message: `Cloned ${d.branch} from ${d.from} in ${d.clone_ms}ms.` })
                        setNewBranchName('')
                        const lr = await fetch(`/api/v1/projects/${project.id}/db-branches`, { credentials: 'include' })
                        if (lr.ok) setDbBranches((await lr.json()).branches || [])
                      }
                    } finally {
                      setBranchBusy(false)
                    }
                  }}
                  style={{ display: 'flex', gap: '8px', marginBottom: '8px', flexWrap: 'wrap' }}
                >
                  <input className="form-input" placeholder="feat_auth or pr_42" value={newBranchName} onChange={e => setNewBranchName(e.target.value)} style={{ flex: 1, minWidth: '180px', fontFamily: 'var(--font-mono)' }} />
                  <button type="submit" disabled={branchBusy || !newBranchName.trim()} className="btn-primary">{branchBusy ? 'Cloning...' : '+ Clone DB Branch'}</button>
                </form>
                <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                  {dbBranches.map(b => (
                    <div key={b.name} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                      <span>
                        <code>{b.name}</code> ({(b.size_bytes / 1024).toFixed(1)} KB)
                        {b.is_primary && <span style={{ color: 'var(--state-live)', marginLeft: '6px' }}>● PRIMARY</span>}
                      </span>
                      {!b.is_primary && (
                        <button
                          type="button"
                          className="btn-danger"
                          style={{ fontSize: '10px', padding: '2px 8px' }}
                          onClick={async () => {
                            const res = await fetch(`/api/v1/projects/${project.id}/db-branches/${encodeURIComponent(b.name)}`, { method: 'DELETE', credentials: 'include' })
                            if (res.ok) setDbBranches(prev => prev.filter(x => x.name !== b.name))
                          }}
                        >
                          Drop Branch
                        </button>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>

          {/* Declarative Cron Jobs */}
          {isDynamic && (
            <div className="inst-panel">
              <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Scheduled Cron Jobs</h3>
              <div style={{ fontSize: '12px', color: 'var(--text-secondary)', marginBottom: '12px' }}>
                Calls your container directly on loopback with header <code>X-GeoHost-Cron: 1</code> (no external QStash/scheduler needed).
              </div>
              <form onSubmit={handleCreateCron} style={{ display: 'grid', gridTemplateColumns: '1fr 140px 1.2fr 80px auto', gap: '8px', marginBottom: '12px' }}>
                <input className="form-input" placeholder="Job name" value={cronForm.name} onChange={e => setCronForm({ ...cronForm, name: e.target.value })} required />
                <input className="form-input" placeholder="*/5 * * * *" value={cronForm.schedule} onChange={e => setCronForm({ ...cronForm, schedule: e.target.value })} style={{ fontFamily: 'var(--font-mono)' }} required />
                <input className="form-input" placeholder="/api/cron/tick" value={cronForm.path} onChange={e => setCronForm({ ...cronForm, path: e.target.value })} style={{ fontFamily: 'var(--font-mono)' }} required />
                <select className="form-input" value={cronForm.method} onChange={e => setCronForm({ ...cronForm, method: e.target.value })} style={{ fontFamily: 'var(--font-mono)' }}>
                  <option value="GET">GET</option>
                  <option value="POST">POST</option>
                </select>
                <button type="submit" className="btn-primary">Add</button>
              </form>
              {crons.length === 0 ? (
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-tertiary)' }}>No cron jobs configured.</div>
              ) : crons.map(c => (
                <div key={c.id} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '6px', fontFamily: 'var(--font-mono)', fontSize: '11px', flexWrap: 'wrap', gap: '8px' }}>
                  <span>
                    <strong>{c.name}</strong> · <code>{c.schedule}</code> · <code>{c.method} {c.path}</code>
                    {c.last_run_at && <span style={{ color: c.last_status >= 200 && c.last_status < 400 ? 'var(--state-live)' : 'var(--state-danger)', marginLeft: '8px' }}>last: {c.last_status || 'ERR'} ({c.last_latency_ms}ms)</span>}
                  </span>
                  <div style={{ display: 'flex', gap: '6px' }}>
                    <button onClick={() => handleRunCronNow(c.id)} className="btn-secondary" style={{ fontSize: '10px', padding: '3px 8px' }}>Run Now</button>
                    <button onClick={() => handleDeleteCron(c.id)} className="btn-danger" style={{ fontSize: '10px', padding: '3px 8px' }}>Delete</button>
                  </div>
                </div>
              ))}
            </div>
          )}

          {/* Live 4xx/5xx Error Ring Buffer */}
          {isDynamic && (
            <div className="inst-panel">
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '10px' }}>
                <div>
                  <h3 style={{ margin: 0, fontSize: '15px' }}>Live Edge Error Ring (Last 50 · Anonymized)</h3>
                  <div style={{ fontSize: '12px', color: 'var(--text-secondary)' }}>Captures recent 4xx/5xx responses in memory with secret query params redacted.</div>
                </div>
                {edgeErrors.length > 0 && <button onClick={handleClearErrors} className="btn-secondary" style={{ fontSize: '11px', padding: '4px 10px' }}>Clear</button>}
              </div>
              {edgeErrors.length === 0 ? (
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--state-live)' }}>● No recent 4xx/5xx errors recorded.</div>
              ) : (
                <div style={{ display: 'flex', flexDirection: 'column', gap: '4px', maxHeight: '260px', overflowY: 'auto' }}>
                  {edgeErrors.map((ev, idx) => (
                    <div key={idx} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', gap: '10px', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                      <span>
                        <strong style={{ color: ev.status >= 500 ? 'var(--state-danger)' : 'var(--accent-primary)' }}>{ev.status}</strong>{' '}
                        <span>{ev.method}</span> <code>{ev.path}</code>
                      </span>
                      <span style={{ color: 'var(--text-tertiary)', whiteSpace: 'nowrap' }}>{ev.latency_ms}ms · {ev.track}</span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {/* Ephemeral PR Preview Environments */}
          <div className="inst-panel">
            <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Ephemeral PR Preview Environments</h3>
            <div style={{ fontSize: '12px', color: 'var(--text-secondary)', marginBottom: '10px' }}>
              Enable <code>pull_request</code> events on your GitHub webhook to auto-deploy isolated <code>pr-&lt;num&gt;-{project.subdomain}.geohost.site</code> environments and tear them down on PR close.
            </div>
            {previews.length === 0 ? (
              <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', color: 'var(--text-tertiary)' }}>No active PR preview environments.</div>
            ) : previews.map(pr => (
              <div key={pr.id} className="inst-panel-inset" style={{ display: 'flex', justifyContent: 'space-between', marginBottom: '6px', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                <span>PR #{pr.pr_number} ({pr.repo_branch})</span>
                <a href={`https://${pr.subdomain}.geohost.site`} target="_blank" rel="noreferrer">{pr.subdomain}.geohost.site ↗</a>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* ENV VARS */}
      {tab === 'env' && (
        <div style={{ display: 'grid', gridTemplateColumns: '1fr', gap: '16px' }}>
          {missingEnv.length > 0 && (
            <div className="inst-panel" style={{ borderColor: 'var(--accent-primary)' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px', marginBottom: '10px' }}>
                <div>
                  <h3 style={{ margin: 0, fontSize: '15px', color: 'var(--accent-primary)' }}>
                    Detected Missing Variables ({missingEnv.length})
                  </h3>
                  <p style={{ margin: '4px 0 0 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
                    GeoHost detected these keys in your repository&apos;s <code>.env.example</code> or source code. Fill in any you need, then save and redeploy.
                  </p>
                </div>
                <div style={{ display: 'flex', gap: '8px' }}>
                  <button type="button" onClick={() => handleSaveMissingEnv(false)} className="btn-secondary">Save Entered</button>
                  {project.repo_url && (
                    <button type="button" onClick={() => handleSaveMissingEnv(true)} className="btn-primary">Save &amp; Redeploy →</button>
                  )}
                </div>
              </div>
              <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                {missingEnv.map(ev => (
                  <div key={ev.key} style={{ display: 'grid', gridTemplateColumns: 'minmax(190px, 1fr) 1.5fr', gap: '10px', alignItems: 'center' }}>
                    <div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                        <code style={{ fontSize: '12px', fontWeight: 600 }}>{ev.key}</code>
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
                        {ev.optional && (
                          <span style={{ fontSize: '9px', fontFamily: 'var(--font-mono)', padding: '1px 5px', borderRadius: '3px', color: 'var(--text-tertiary)', border: '1px solid var(--border-subtle)' }}>
                            optional
                          </span>
                        )}
                      </div>
                      {Array.isArray(ev.aliases) && ev.aliases.length > 0 && (
                        <div style={{ fontSize: '10px', color: 'var(--text-tertiary)', marginTop: '2px' }}>Aliases: {ev.aliases.join(', ')}</div>
                      )}
                      {ev.description && (
                        <div style={{ fontSize: '11px', color: 'var(--text-tertiary)', marginTop: '2px' }}>{ev.description}</div>
                      )}
                    </div>
                    <input
                      type="password"
                      className="form-input"
                      autoComplete="off"
                      placeholder={ev.example || 'Enter value (optional)'}
                      value={missingEnvDraft[ev.key] || ''}
                      onChange={e => setMissingEnvDraft(prev => ({ ...prev, [ev.key]: e.target.value }))}
                      style={{ fontFamily: 'var(--font-mono)', fontSize: '12px' }}
                    />
                  </div>
                ))}
              </div>
            </div>
          )}
          <div className="inst-panel">
            <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Encrypted Environment Variables</h3>
            <p style={{ margin: '0 0 14px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
              Encrypted at rest using AES-256-GCM. Values are write-only, redacted from logs, and scoped to <code>build</code> (only during builds, e.g. <code>NEXT_PUBLIC_*</code>), <code>runtime</code> (container memory only, e.g. <code>DATABASE_URL</code>), or <code>both</code>.
            </p>
            <form onSubmit={handleAddEnv} style={{ display: 'grid', gridTemplateColumns: '1fr 1.4fr 0.7fr auto', gap: '8px', marginBottom: '16px' }}>
              <input className="form-input" placeholder="DATABASE_URL" value={newEnvKey} onChange={e => setNewEnvKey(e.target.value.toUpperCase())} style={{ fontFamily: 'var(--font-mono)' }} required />
              <input className="form-input" type="password" placeholder="secret value" value={newEnvVal} onChange={e => setNewEnvVal(e.target.value)} style={{ fontFamily: 'var(--font-mono)' }} required />
              <select className="form-input" value={newEnvScope} onChange={e => setNewEnvScope(e.target.value)} title="Injection scope">
                <option value="both">both</option>
                <option value="runtime">runtime</option>
                <option value="build">build</option>
              </select>
              <button type="submit" className="btn-primary">Save</button>
            </form>
            <div className="inst-table-container">
              <table className="inst-table">
                <thead><tr><th>Key</th><th>Scope</th><th>Value</th><th>Updated</th><th style={{ textAlign: 'right' }}>Action</th></tr></thead>
                <tbody>
                  {envVars.length === 0 ? <tr><td colSpan={5} style={{ textAlign: 'center', color: 'var(--text-tertiary)' }}>No environment variables configured.</td></tr> : envVars.map(v => {
                    const isEditing = editingEnvKey === v.key
                    return (
                      <tr key={v.id}>
                        <td style={{ fontFamily: 'var(--font-mono)', fontWeight: 600 }}>{v.key}</td>
                        <td>
                          <select
                            className="form-input"
                            aria-label={`Scope for ${v.key}`}
                            value={isEditing ? editingEnvScope : (v.scope || 'both')}
                            onChange={e => isEditing ? setEditingEnvScope(e.target.value) : handleQuickScopeChange(v.key, e.target.value)}
                            style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', padding: '3px 6px', width: 'auto' }}
                          >
                            <option value="both">both</option>
                            <option value="runtime">runtime</option>
                            <option value="build">build</option>
                          </select>
                        </td>
                        <td style={{ fontFamily: 'var(--font-mono)', color: 'var(--text-tertiary)' }}>
                          {isEditing ? (
                            <input
                              className="form-input"
                              type="password"
                              placeholder="leave blank to keep current value"
                              value={editingEnvVal}
                              onChange={e => setEditingEnvVal(e.target.value)}
                              style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', padding: '4px 8px' }}
                              autoFocus
                            />
                          ) : '•••••••••••• (AES-256-GCM)'}
                        </td>
                        <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>{new Date(v.updated_at).toLocaleString()}</td>
                        <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                          {isEditing ? (
                            <>
                              <button type="button" onClick={() => handleSaveInlineEnv(v.key)} className="btn-primary" style={{ marginRight: '6px' }}>Save</button>
                              <button type="button" onClick={() => { setEditingEnvKey(''); setEditingEnvVal('') }} className="btn-secondary">Cancel</button>
                            </>
                          ) : (
                            <>
                              <button type="button" onClick={() => { setEditingEnvKey(v.key); setEditingEnvVal(''); setEditingEnvScope(v.scope || 'both') }} className="btn-secondary" style={{ marginRight: '6px' }}>Edit</button>
                              <button type="button" onClick={() => handleDeleteEnv(v.key)} className="btn-danger">Delete</button>
                            </>
                          )}
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </div>
          <div className="inst-panel">
            <h4 style={{ margin: '0 0 8px 0', fontSize: '13px' }}>Bulk Import (.env format)</h4>
            <textarea className="form-input" rows={4} placeholder={'API_KEY=abc123\nNODE_ENV=production'} value={bulkEnv} onChange={e => setBulkEnv(e.target.value)} style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', marginBottom: '10px' }} />
            <div style={{ display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap' }}>
              <select className="form-input" aria-label="Bulk import scope" value={bulkScope} onChange={e => setBulkScope(e.target.value)} style={{ width: 'auto', fontFamily: 'var(--font-mono)', fontSize: '12px' }}>
                <option value="both">scope: both</option>
                <option value="runtime">scope: runtime</option>
                <option value="build">scope: build</option>
              </select>
              <button onClick={handleBulkEnv} disabled={!bulkEnv.trim()} className="btn-secondary">Import Variables</button>
            </div>
          </div>
          {envVars.length > 0 && (
            <div className="inst-panel" style={{ borderColor: 'var(--state-danger-border)' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px', marginBottom: '10px' }}>
                <div>
                  <h4 style={{ margin: 0, fontSize: '13px', color: 'var(--accent-primary)' }}>Emergency Secret Rotation (Atomic + Auto-Redeploy)</h4>
                  <div style={{ fontSize: '11px', color: 'var(--text-secondary)', marginTop: '2px' }}>
                    Paste replacement values only for compromised keys. All updates encrypt atomically, audit-log key names only, purge edge cache, and roll a fresh container.
                  </div>
                </div>
                <button onClick={handleRotateSecrets} disabled={rotating} className="btn-primary">
                  {rotating ? 'Rotating...' : 'Rotate Entered & Redeploy →'}
                </button>
              </div>
              <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                {envVars.map(v => (
                  <div key={v.id} style={{ display: 'grid', gridTemplateColumns: 'minmax(180px, 1fr) 1.5fr', gap: '8px', alignItems: 'center' }}>
                    <code style={{ fontSize: '11px', fontWeight: 600 }}>{v.key}</code>
                    <input
                      type="password"
                      className="form-input"
                      autoComplete="off"
                      placeholder="New secret value (leave blank to keep)"
                      value={rotateDraft[v.key] || ''}
                      onChange={e => setRotateDraft(prev => ({ ...prev, [v.key]: e.target.value }))}
                      style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}
                    />
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      )}

      {/* CUSTOM DOMAINS */}
      {tab === 'domains' && (
        <div className="inst-panel">
          <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Custom Domains &amp; On-Demand TLS</h3>
          <p style={{ margin: '0 0 14px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
            Point an <strong>A record</strong> for your domain to <code>140.245.15.139</code> (if using Cloudflare DNS, keep proxy <strong>OFF / DNS only</strong>) and verify ownership via the DNS TXT record below. Once verified, Caddy automatically issues and renews a free Let&apos;s Encrypt TLS certificate on the first HTTPS visit.
          </p>
          <form onSubmit={handleAddDomain} style={{ display: 'flex', gap: '8px', marginBottom: '16px' }}>
            <input className="form-input" placeholder="app.example.com" value={newDomain} onChange={e => setNewDomain(e.target.value)} style={{ fontFamily: 'var(--font-mono)' }} required />
            <button type="submit" className="btn-primary">Add Domain</button>
          </form>
          {domains.length === 0 ? (
            <div style={{ color: 'var(--text-tertiary)', fontSize: '12px', fontFamily: 'var(--font-mono)' }}>No custom domains added yet.</div>
          ) : domains.map(d => (
            <div key={d.id} className="inst-panel-inset" style={{ marginBottom: '10px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
                <div>
                  <strong style={{ fontFamily: 'var(--font-mono)', fontSize: '13px' }}>{d.domain}</strong>{' '}
                  <StatusBadge status={d.status === 'verified' ? 'approved' : 'pending'} />
                </div>
                <div style={{ display: 'flex', gap: '6px' }}>
                  {d.status !== 'verified' ? (
                    <button onClick={() => handleVerifyDomain(d.id)} className="btn-success">Verify DNS</button>
                  ) : (
                    <button onClick={() => handleAuthorizeSSL(d.id)} className="btn-secondary">Check TLS Auth</button>
                  )}
                  <button onClick={() => handleDeleteDomain(d.id)} className="btn-danger">Remove</button>
                </div>
              </div>
              {d.status !== 'verified' && (
                <div style={{ marginTop: '10px', fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', background: '#0b0b0a', padding: '10px', borderRadius: 'var(--radius-sm)', lineHeight: '1.7' }}>
                  <strong>1. Traffic Routing (A Record, DNS-only):</strong><br />
                  Host: <code>{d.domain}</code> &nbsp;|&nbsp; Value: <code>140.245.15.139</code><br />
                  <strong>2. Ownership Verification (TXT Record):</strong><br />
                  Host: <code>_geohost-verify.{d.domain}</code><br />
                  Value: <code>geohost-verify={d.verification_token}</code>
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {/* RUNTIME */}
      {tab === 'runtime' && isDynamic && (
        <div className="inst-panel">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '12px', marginBottom: '14px' }}>
            <div>
              <h3 style={{ margin: 0, fontSize: '15px' }}>Container Runtime</h3>
              <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)', marginTop: '4px' }}>
                ID: {project.runtime_container_id || 'none'} · Port: 127.0.0.1:{project.runtime_port || '—'} → {project.container_port} · State: {project.runtime_status}
              </div>
            </div>
            <div style={{ display: 'flex', gap: '6px' }}>
              <button onClick={() => handleRuntimeAction('start')} className="btn-success">Start</button>
              <button onClick={() => handleRuntimeAction('restart')} className="btn-secondary">Restart</button>
              <button onClick={() => handleRuntimeAction('stop')} className="btn-danger">Stop</button>
              <button onClick={() => handleRuntimeAction('logs')} className="btn-secondary">↻ Logs</button>
            </div>
          </div>
          <pre style={{ background: '#0b0b0a', border: '1px solid var(--border-subtle)', borderRadius: 'var(--radius-sm)', padding: '12px', fontFamily: 'var(--font-mono)', fontSize: '11px', maxHeight: '360px', overflowY: 'auto', margin: 0, whiteSpace: 'pre-wrap' }}>
            {runtimeLogs || 'Click "Logs" to fetch container stdout/stderr.'}
          </pre>

          <div style={{ marginTop: '16px', paddingTop: '14px', borderTop: '1px solid var(--border-subtle)' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px', marginBottom: '8px' }}>
              <div>
                <h4 style={{ margin: 0, fontSize: '13px' }}>Standalone gVisor Snapshot-Restore (SnapStart Engine)</h4>
                <div style={{ fontSize: '11px', color: 'var(--text-secondary)', marginTop: '2px' }}>
                  Exports a standalone OCI bundle, checkpoints frozen JS heap RAM via <code>runsc checkpoint</code>, deletes the sandbox, and restores directly from compressed memory via <code>runsc restore</code>.
                </div>
              </div>
              <button
                type="button"
                className="btn-primary"
                disabled={snapRunning}
                onClick={async () => {
                  setSnapRunning(true)
                  try {
                    const res = await fetch(`/api/v1/projects/${project.id}/snapshot/bench`, { method: 'POST', credentials: 'include' })
                    const d = await res.json().catch(() => ({}))
                    if (!res.ok) setToast({ type: 'error', message: d.error || 'Snapshot benchmark failed' })
                    else {
                      setSnapBench(d)
                      setToast({ type: 'success', message: `Restored frozen gVisor RAM in ${d.restore_ms}ms (counter ${d.counter_before} → ${d.counter_after_now} → ${d.counter_after_500ms}).` })
                    }
                  } finally {
                    setSnapRunning(false)
                  }
                }}
              >
                {snapRunning ? 'Checkpointing & Restoring...' : '▶ Run Live Checkpoint/Restore Proof'}
              </button>
            </div>
            {snapBench && (
              <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', background: '#0b0b0a', padding: '10px', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)', display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: '8px' }}>
                <div>Cold Boot: <strong>{snapBench.cold_boot_ms}ms</strong></div>
                <div>Checkpoint: <strong>{snapBench.checkpoint_ms}ms</strong> ({(snapBench.checkpoint_bytes / (1024 * 1024)).toFixed(2)} MB)</div>
                <div>Restore: <strong style={{ color: 'var(--state-live)' }}>{snapBench.restore_ms}ms</strong></div>
                <div>HTTP Resume: <strong style={{ color: snapBench.state_preserved ? 'var(--state-live)' : 'var(--state-danger)' }}>{snapBench.http_before || snapBench.counter_before} → {snapBench.http_after_1 || snapBench.counter_after_now} → {snapBench.http_after_2 || snapBench.counter_after_500ms} ({snapBench.state_preserved ? 'PRESERVED' : 'MISMATCH'})</strong></div>
                {snapBench.network_mode && <div style={{ gridColumn: '1 / -1', color: 'var(--text-tertiary)' }}>Network: {snapBench.network_mode}</div>}
              </div>
            )}
          </div>
        </div>
      )}

      {/* LIVE CLOUD WORKSPACE (FILE TREE + EDITOR + gVisor TERMINAL + PREVIEW) */}
      {tab === 'workspace' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div className="inst-panel" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '10px' }}>
            <div>
              <h3 style={{ margin: 0, fontSize: '15px' }}>Live Cloud Workspace (Browser IDE + gVisor Sandbox)</h3>
              <div style={{ fontSize: '12px', color: 'var(--text-secondary)', marginTop: '2px' }}>
                Edit source files directly, execute commands in an ephemeral <code>runsc --network=none --read-only</code> sandbox, and ship straight to production.
              </div>
            </div>
            <div style={{ display: 'flex', gap: '8px' }}>
              <button
                type="button"
                className="btn-secondary"
                disabled={!wsActivePath || wsBusy}
                onClick={async () => {
                  setWsBusy(true)
                  try {
                    const res = await fetch(`/api/v1/projects/${project.id}/workspace/file`, {
                      method: 'PUT', credentials: 'include',
                      headers: { 'Content-Type': 'application/json' },
                      body: JSON.stringify({ path: wsActivePath, content: wsContent }),
                    })
                    if (res.ok) setToast({ type: 'success', message: `Saved ${wsActivePath}` })
                    else setToast({ type: 'error', message: (await res.json().catch(() => ({}))).error || 'Save failed' })
                  } finally { setWsBusy(false) }
                }}
              >
                Save File
              </button>
              <button
                type="button"
                className="btn-primary"
                disabled={wsBusy}
                onClick={async () => {
                  setWsBusy(true)
                  try {
                    // Auto-save active buffer before shipping so edits are never silently dropped
                    if (wsActivePath) {
                      const saveRes = await fetch(`/api/v1/projects/${project.id}/workspace/file`, {
                        method: 'PUT', credentials: 'include',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ path: wsActivePath, content: wsContent }),
                      })
                      if (!saveRes.ok) {
                        const se = await saveRes.json().catch(() => ({}))
                        setToast({ type: 'error', message: se.error || `Failed saving ${wsActivePath} before ship` })
                        return
                      }
                    }
                    const res = await fetch(`/api/v1/projects/${project.id}/workspace/ship`, { method: 'POST', credentials: 'include' })
                    const d = await res.json().catch(() => ({}))
                    if (!res.ok) setToast({ type: 'error', message: d.error || 'Ship failed' })
                    else {
                      setToast({ type: 'success', message: `Shipped deploy #${d.deployment_id} (${d.status})!` })
                      loadAll()
                    }
                  } finally { setWsBusy(false) }
                }}
              >
                Ship to Production →
              </button>
            </div>
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: '220px minmax(360px, 1fr)', gap: '12px', alignItems: 'stretch' }}>
            <div className="inst-panel" style={{ padding: '10px', display: 'flex', flexDirection: 'column', gap: '6px' }}>
              <div style={{ fontFamily: 'var(--font-mono)', fontSize: '10px', color: 'var(--text-tertiary)', fontWeight: 700 }}>FILES ({wsFiles.length})</div>
              <form
                onSubmit={async (e) => {
                  e.preventDefault()
                  const fp = wsNewFile.trim()
                  if (!fp) return
                  const res = await fetch(`/api/v1/projects/${project.id}/workspace/file`, {
                    method: 'PUT', credentials: 'include',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ path: fp, content: '' }),
                  })
                  if (res.ok) {
                    setWsNewFile('')
                    setWsActivePath(fp)
                    setWsContent('')
                    const lr = await fetch(`/api/v1/projects/${project.id}/workspace/files`, { credentials: 'include' })
                    if (lr.ok) setWsFiles((await lr.json()).files || [])
                  } else {
                    setToast({ type: 'error', message: (await res.json().catch(() => ({}))).error || 'Invalid file name' })
                  }
                }}
                style={{ display: 'flex', gap: '4px', marginBottom: '4px' }}
              >
                <input className="form-input" placeholder="new-file.js" value={wsNewFile} onChange={e => setWsNewFile(e.target.value)} style={{ fontSize: '11px', padding: '4px 6px', fontFamily: 'var(--font-mono)' }} />
                <button type="submit" className="btn-secondary" style={{ fontSize: '11px', padding: '4px 8px' }}>+</button>
              </form>
              <div style={{ display: 'flex', flexDirection: 'column', gap: '2px', maxHeight: '360px', overflowY: 'auto' }}>
                {wsFiles.map(f => (
                  <button
                    key={f.path}
                    type="button"
                    onClick={async () => {
                      const res = await fetch(`/api/v1/projects/${project.id}/workspace/file?path=${encodeURIComponent(f.path)}`, { credentials: 'include' })
                      if (res.ok) {
                        const d = await res.json()
                        setWsActivePath(d.path)
                        setWsContent(d.content)
                      }
                    }}
                    style={{
                      textAlign: 'left', fontFamily: 'var(--font-mono)', fontSize: '11px', padding: '5px 8px',
                      borderRadius: 'var(--radius-sm)', border: 'none', cursor: 'pointer',
                      background: wsActivePath === f.path ? 'var(--bg-surface-2)' : 'transparent',
                      color: wsActivePath === f.path ? 'var(--accent-primary)' : 'var(--text-secondary)',
                    }}
                  >
                    {f.path}
                  </button>
                ))}
              </div>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
              <div className="inst-panel" style={{ padding: '10px' }}>
                <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)', marginBottom: '6px' }}>
                  {wsActivePath ? `Editing: ${wsActivePath} (${wsContent.length} bytes)` : 'Select or create a file on the left to start editing.'}
                </div>
                <textarea
                  className="form-input"
                  rows={14}
                  value={wsContent}
                  onChange={e => setWsContent(e.target.value)}
                  disabled={!wsActivePath}
                  placeholder="// Select a file to edit..."
                  style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', lineHeight: '1.5', background: '#0b0b0a', width: '100%' }}
                />
              </div>

              <SandboxTerminal projectId={project.id} />
            </div>
          </div>
        </div>
      )}

      {/* PRODUCTION REQUEST CAPTURE & REPLAY DEBUGGER */}
      {tab === 'replay' && isDynamic && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          <div className="inst-panel">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '10px' }}>
              <div>
                <h3 style={{ margin: 0, fontSize: '15px' }}>Production Request Capture &amp; One-Click Replay</h3>
                <div style={{ fontSize: '12px', color: 'var(--text-secondary)', marginTop: '3px' }}>
                  Opt-in in-RAM ring buffer (newest 60 dynamic requests, zero disk writes). <code>Authorization</code>, <code>Cookie</code>, API keys &amp; JSON secret fields are redacted before storage.
                </div>
              </div>
              <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                <button
                  type="button"
                  className={captureOn ? 'btn-danger' : 'btn-primary'}
                  onClick={async () => {
                    const next = !captureOn
                    const res = await fetch(`/api/v1/projects/${project.id}/captures/toggle`, {
                      method: 'POST', credentials: 'include',
                      headers: { 'Content-Type': 'application/json' },
                      body: JSON.stringify({ enabled: next }),
                    })
                    if (res.ok) {
                      setCaptureOn(next)
                      setToast({ type: 'success', message: next ? 'Live request capture ENABLED (in-RAM, redacted).' : 'Live request capture paused.' })
                    }
                  }}
                >
                  {captureOn ? '● Recording (Click to Stop)' : 'Start Capturing Traffic'}
                </button>
                <button
                  type="button"
                  className="btn-secondary"
                  onClick={async () => {
                    const res = await fetch(`/api/v1/projects/${project.id}/captures`, { credentials: 'include' })
                    if (res.ok) {
                      const d = await res.json()
                      setCaptureOn(Boolean(d.enabled))
                      setCaptures(d.captures || [])
                      setCapMeta({ tunnel_online: Boolean(d.tunnel_online), canary_active: Boolean(d.canary_active) })
                    }
                  }}
                >
                  ↻ Refresh
                </button>
                {captures.length > 0 && (
                  <button
                    type="button"
                    className="btn-secondary"
                    onClick={async () => {
                      await fetch(`/api/v1/projects/${project.id}/captures`, { method: 'DELETE', credentials: 'include' })
                      setCaptures([])
                      setSelCapture(null)
                      setReplayResult(null)
                    }}
                  >
                    Clear Buffer
                  </button>
                )}
              </div>
            </div>
            <div style={{ marginTop: '10px', fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-tertiary)' }}>
              Replay targets: <strong>stable</strong> (online) · <strong>canary</strong> ({capMeta.canary_active ? 'active' : 'inactive'}) · <strong>local tunnel</strong> ({capMeta.tunnel_online ? 'connected' : 'offline — run geohost-cli tunnel'})
            </div>
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: selCapture ? 'minmax(280px, 1fr) minmax(360px, 1.4fr)' : '1fr', gap: '16px', alignItems: 'start' }}>
            <div className="inst-table-container">
              <table className="inst-table">
                <thead>
                  <tr><th>Time</th><th>Method</th><th>Path</th><th>Status</th><th>Latency</th></tr>
                </thead>
                <tbody>
                  {captures.length === 0 ? (
                    <tr><td colSpan={5} style={{ textAlign: 'center', color: 'var(--text-tertiary)', padding: '24px', fontFamily: 'var(--font-mono)' }}>
                      {captureOn ? 'Waiting for live HTTP traffic to this app...' : 'Enable recording above and hit your app URL to capture requests.'}
                    </td></tr>
                  ) : captures.map(c => (
                    <tr
                      key={c.id}
                      onClick={() => {
                        setSelCapture(c)
                        setReplayPath(c.path + (c.query ? `?${c.query}` : ''))
                        setReplayBody(c.req_body || '')
                        setReplayResult(null)
                      }}
                      style={{ cursor: 'pointer', background: selCapture?.id === c.id ? 'var(--bg-surface-2)' : undefined }}
                    >
                      <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', whiteSpace: 'nowrap' }}>{new Date(c.timestamp).toLocaleTimeString()}</td>
                      <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', fontWeight: 700 }}>{c.method}</td>
                      <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', maxWidth: '220px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{c.path}{c.query ? `?${c.query}` : ''}</td>
                      <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', fontWeight: 700, color: c.status >= 500 ? 'var(--state-danger)' : c.status >= 400 ? 'var(--accent-primary)' : 'var(--state-live)' }}>{c.status}</td>
                      <td style={{ fontFamily: 'var(--font-mono)', fontSize: '11px' }}>{c.latency_ms}ms</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {selCapture && (
              <div className="inst-panel" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
                  <div style={{ fontFamily: 'var(--font-mono)', fontSize: '12px', fontWeight: 700 }}>
                    #{selCapture.id} · {selCapture.method} {selCapture.path} → {selCapture.status} ({selCapture.latency_ms}ms)
                  </div>
                  <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                    <select className="form-input" value={replayTarget} onChange={e => setReplayTarget(e.target.value)} style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', padding: '4px 8px' }}>
                      <option value="stable">Target: Live Stable</option>
                      <option value="canary" disabled={!capMeta.canary_active}>Target: Canary</option>
                      <option value="tunnel" disabled={!capMeta.tunnel_online}>Target: CLI Tunnel</option>
                    </select>
                    <button
                      type="button"
                      className="btn-primary"
                      disabled={replaying}
                      onClick={async () => {
                        setReplaying(true)
                        try {
                          const [pOnly, qOnly = ''] = replayPath.split('?')
                          const res = await fetch(`/api/v1/projects/${project.id}/captures/${selCapture.id}/replay`, {
                            method: 'POST', credentials: 'include',
                            headers: { 'Content-Type': 'application/json' },
                            body: JSON.stringify({ target: replayTarget, path: pOnly, query: qOnly, body: replayBody }),
                          })
                          const data = await res.json().catch(() => ({}))
                          if (!res.ok) setToast({ type: 'error', message: data.error || 'Replay failed' })
                          else setReplayResult(data)
                        } finally {
                          setReplaying(false)
                        }
                      }}
                    >
                      {replaying ? 'Replaying...' : '▶ Replay Request'}
                    </button>
                  </div>
                </div>

                <div>
                  <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>EDITABLE PATH &amp; QUERY</label>
                  <input className="form-input" value={replayPath} onChange={e => setReplayPath(e.target.value)} style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', marginTop: '4px' }} />
                </div>

                <div>
                  <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>REQUEST HEADERS (REDACTED)</label>
                  <pre style={{ margin: '4px 0 0', fontSize: '10px', fontFamily: 'var(--font-mono)', background: '#0b0b0a', padding: '8px', borderRadius: 'var(--radius-sm)', maxHeight: '110px', overflow: 'auto' }}>
                    {Object.entries(selCapture.req_headers || {}).map(([k, v]) => `${k}: ${v}`).join('\n') || '(none)'}
                  </pre>
                </div>

                {(selCapture.method !== 'GET' && selCapture.method !== 'HEAD') && (
                  <div>
                    <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>EDITABLE REQUEST BODY (REDACTED)</label>
                    <textarea className="form-input" rows={4} value={replayBody} onChange={e => setReplayBody(e.target.value)} style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', marginTop: '4px' }} />
                  </div>
                )}

                <div>
                  <label style={{ fontSize: '10px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>ORIGINAL RESPONSE ({selCapture.status})</label>
                  <pre style={{ margin: '4px 0 0', fontSize: '10px', fontFamily: 'var(--font-mono)', background: '#0b0b0a', padding: '8px', borderRadius: 'var(--radius-sm)', maxHeight: '140px', overflow: 'auto' }}>
                    {selCapture.resp_body || '(binary/empty body)'}
                  </pre>
                </div>

                {replayResult && (
                  <div style={{ borderTop: '1px solid var(--border-subtle)', paddingTop: '12px' }}>
                    <div style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', marginBottom: '6px' }}>
                      <strong>REPLAY DIFF ({replayResult.target_detail}):</strong>{' '}
                      Status{' '}
                      <strong style={{ color: replayResult.status_changed ? 'var(--accent-primary)' : 'var(--state-live)' }}>
                        {replayResult.original_status} → {replayResult.replay_status}
                      </strong>
                      {' · '}Latency{' '}
                      <strong>{replayResult.original_latency_ms}ms → {replayResult.replay_latency_ms}ms</strong>
                      {' '}({replayResult.latency_delta_ms >= 0 ? '+' : ''}{replayResult.latency_delta_ms}ms)
                      {' · '}Body: <strong>{replayResult.body_identical ? 'IDENTICAL' : 'CHANGED'}</strong>
                    </div>
                    <pre style={{ margin: 0, fontSize: '10px', fontFamily: 'var(--font-mono)', background: '#0b0b0a', padding: '8px', borderRadius: 'var(--radius-sm)', maxHeight: '160px', overflow: 'auto', border: '1px solid var(--accent-primary)' }}>
                      {replayResult.replay_body || '(empty body)'}
                    </pre>
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {/* SETTINGS */}
      {tab === 'settings' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          <form onSubmit={handleSaveSettings} className="inst-panel" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
            <h3 style={{ margin: 0, fontSize: '15px' }}>Build &amp; Routing Configuration</h3>
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
              <div>
                <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>GIT BRANCH</label>
                <input className="form-input" value={settingsForm.repo_branch} onChange={e => setSettingsForm({ ...settingsForm, repo_branch: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
              </div>
              <div>
                <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>ROOT DIR</label>
                <input className="form-input" value={settingsForm.root_dir} onChange={e => setSettingsForm({ ...settingsForm, root_dir: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
              </div>
              <div>
                <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>INSTALL CMD</label>
                <input className="form-input" value={settingsForm.install_command} onChange={e => setSettingsForm({ ...settingsForm, install_command: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
              </div>
              <div>
                <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>BUILD CMD</label>
                <input className="form-input" value={settingsForm.build_command} onChange={e => setSettingsForm({ ...settingsForm, build_command: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
              </div>
              {isDynamic ? (
                <>
                  <div>
                    <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>START CMD</label>
                    <input className="form-input" value={settingsForm.start_command} onChange={e => setSettingsForm({ ...settingsForm, start_command: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
                  </div>
                  <div>
                    <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>CONTAINER PORT</label>
                    <input className="form-input" type="number" value={settingsForm.container_port} onChange={e => setSettingsForm({ ...settingsForm, container_port: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
                  </div>
                </>
              ) : (
                <div>
                  <label style={{ fontSize: '11px', fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>OUTPUT DIR</label>
                  <input className="form-input" value={settingsForm.output_dir} onChange={e => setSettingsForm({ ...settingsForm, output_dir: e.target.value })} style={{ fontFamily: 'var(--font-mono)', marginTop: '4px' }} />
                </div>
              )}
            </div>
            <div style={{ display: 'flex', gap: '20px', fontSize: '12px' }}>
              <label style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                <input type="checkbox" checked={settingsForm.auto_deploy} onChange={e => setSettingsForm({ ...settingsForm, auto_deploy: e.target.checked })} />
                Auto-deploy on GitHub push
              </label>
              {!isDynamic && (
                <label style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                  <input type="checkbox" checked={settingsForm.spa_fallback} onChange={e => setSettingsForm({ ...settingsForm, spa_fallback: e.target.checked })} />
                  SPA fallback (index.html)
                </label>
              )}
            </div>
            <div><button type="submit" className="btn-primary">Save Settings</button></div>
          </form>

          <div className="inst-panel">
            <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>GitHub Push &amp; PR Preview Webhook</h3>
            <p style={{ margin: '0 0 10px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
              Endpoint: <code>https://geohost.site/webhooks/github/{project.id}</code> (events: <code>push</code>, <code>pull_request</code>; HMAC-SHA256 verified).
            </p>
            <button onClick={handleRotateWebhook} className="btn-secondary">Generate / Rotate Webhook Secret</button>
            {webhookInfo && (
              <div style={{ marginTop: '10px', background: '#0b0b0a', padding: '10px', borderRadius: 'var(--radius-sm)', fontFamily: 'var(--font-mono)', fontSize: '11px' }}>
                URL: <code>{webhookInfo.webhook_url}</code><br />
                Secret (copy now): <strong style={{ color: 'var(--accent-primary)' }}>{webhookInfo.webhook_secret}</strong>
              </div>
            )}
          </div>

          <div className="inst-panel">
            <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Deploy &amp; Incident Notifications (Encrypted)</h3>
            <p style={{ margin: '0 0 10px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
              Send HTTPS alerts to Discord, Slack, or a generic webhook on <code>deploy.live</code> and <code>deploy.failed</code>. Status:{' '}
              <strong style={{ color: notifyConfigured ? 'var(--state-live)' : 'var(--text-tertiary)' }}>
                {notifyConfigured ? 'Configured (AES-256-GCM)' : 'Not configured'}
              </strong>
            </p>
            <form onSubmit={handleSaveNotifyWebhook} style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
              <input type="url" className="form-input" placeholder="https://discord.com/api/webhooks/... or https://hooks.slack.com/..." value={notifyURL} onChange={e => setNotifyURL(e.target.value)} style={{ flex: 1, minWidth: '240px', fontFamily: 'var(--font-mono)' }} />
              <button type="submit" className="btn-primary">Save Webhook</button>
              {notifyConfigured && <button type="button" onClick={handleTestNotify} className="btn-secondary">Send Test Alert</button>}
              {notifyConfigured && (
                <button
                  type="button"
                  className="btn-danger"
                  onClick={async () => {
                    const r = await fetch(`/api/v1/projects/${project.id}/notifications`, { method: 'DELETE', credentials: 'include' })
                    if (!r.ok) {
                      setToast({ type: 'error', message: 'Failed clearing webhook' })
                      return
                    }
                    setNotifyConfigured(false)
                    setNotifyURL('')
                    setToast({ type: 'success', message: 'Notification webhook cleared.' })
                  }}
                >
                  Clear
                </button>
              )}
            </form>
          </div>

          <div className="inst-panel">
            <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Config-as-Code (<code>geohost.toml</code>) — Instant Edge Hot-Reload</h3>
            <p style={{ margin: '0 0 10px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
              Declarative redirects (<code>:splat</code>), custom response headers, crons, and build/runtime overrides. Enforced with zero reload for both static (<code>X-Accel-Redirect</code>) and dynamic sites.
            </p>
            <textarea
              className="form-input"
              rows={8}
              value={tomlRaw}
              onChange={e => setTomlRaw(e.target.value)}
              placeholder={`[[redirects]]\nfrom = "/old/*"\nto = "/new/:splat"\nstatus = 301\n\n[[headers]]\npath = "/api/*"\nCache-Control = "no-store"`}
              style={{ width: '100%', fontFamily: 'var(--font-mono)', fontSize: '11px', marginBottom: '10px', resize: 'vertical' }}
            />
            <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
              <button
                type="button"
                className="btn-primary"
                disabled={tomlBusy}
                onClick={async () => {
                  setTomlBusy(true)
                  try {
                    const r = await fetch(`/api/v1/projects/${project.id}/config`, {
                      method: 'PUT', credentials: 'include',
                      headers: { 'Content-Type': 'application/json' },
                      body: JSON.stringify({ raw: tomlRaw }),
                    })
                    const d = await r.json().catch(() => ({}))
                    if (!r.ok) throw new Error(d.error || 'Failed applying geohost.toml')
                    setTomlParsed(d.parsed || null)
                    setToast({ type: 'success', message: d.status === 'cleared' ? 'geohost.toml cleared.' : 'geohost.toml validated & hot-reloaded live.' })
                  } catch (err) {
                    setToast({ type: 'error', message: err.message })
                  } finally {
                    setTomlBusy(false)
                  }
                }}
              >
                Validate &amp; Hot-Reload
              </button>
              {tomlRaw && (
                <button type="button" className="btn-secondary" disabled={tomlBusy} onClick={() => setTomlRaw('')}>
                  Clear Editor
                </button>
              )}
              {tomlParsed && (
                <span style={{ fontFamily: 'var(--font-mono)', fontSize: '11px', color: 'var(--text-secondary)' }}>
                  Active: {tomlParsed.redirects?.length || 0} redirect(s) · {tomlParsed.headers?.length || 0} header rule(s) · {tomlParsed.crons?.length || 0} cron(s)
                </span>
              )}
            </div>
          </div>

          <div className="inst-panel">
            <h3 style={{ margin: '0 0 6px 0', fontSize: '15px' }}>Zero Lock-In Exit Hatch &amp; Live README Badge</h3>
            <p style={{ margin: '0 0 12px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
              Export your project as a portable <code>docker-compose.yml</code> + <code>Dockerfile</code> + <code>.env.example</code> bundle (zero decrypted secrets included) and run it anywhere in 10 seconds.
            </p>
            <div style={{ display: 'flex', alignItems: 'center', gap: '12px', flexWrap: 'wrap', marginBottom: '14px' }}>
              <a href={`/api/v1/projects/${project.id}/export`} className="btn-primary">
                ↓ Export Portable Stack (.zip)
              </a>
              <a href={`/api/v1/receipt/${project.subdomain}`} target="_blank" rel="noreferrer" className="btn-secondary">
                Signed Build Receipt (Ed25519) ↗
              </a>
              <img src={`/api/v1/badge/${project.subdomain}.svg`} alt="GeoHost live badge" style={{ height: '20px' }} />
            </div>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '8px', fontSize: '11px', fontFamily: 'var(--font-mono)', background: '#0b0b0a', padding: '10px', borderRadius: 'var(--radius-sm)', border: '1px solid var(--border-subtle)', overflowX: 'auto' }}>
              <span>{`[![GeoHost](https://geohost.site/api/v1/badge/${project.subdomain}.svg)](https://${project.subdomain}.geohost.site)`}</span>
              <button
                type="button"
                className="btn-secondary"
                style={{ padding: '3px 8px', fontSize: '10px', flexShrink: 0 }}
                onClick={() => {
                  navigator.clipboard?.writeText(`[![GeoHost](https://geohost.site/api/v1/badge/${project.subdomain}.svg)](https://${project.subdomain}.geohost.site)`)
                  setToast({ type: 'success', message: 'Badge markdown copied.' })
                }}
              >
                Copy
              </button>
            </div>
          </div>

          <div className="inst-panel" style={{ borderColor: 'var(--state-danger-border)' }}>
            <h3 style={{ margin: '0 0 6px 0', fontSize: '15px', color: 'var(--state-danger)' }}>Danger Zone</h3>
            <p style={{ margin: '0 0 12px 0', fontSize: '12px', color: 'var(--text-secondary)' }}>
              Permanently deletes this project, all deployment history, custom domains, env vars, sidecar databases, and running containers.
            </p>
            <button onClick={handleDeleteProject} className="btn-danger">Delete Project Permanently</button>
          </div>
          <ProjectToolsPanel project={project} onToast={setToast} />
        </div>
      )}
      {confirmState && (
        <ConfirmModal
          title={confirmState.title}
          message={confirmState.message}
          confirmLabel={confirmState.confirmLabel}
          isDanger={confirmState.isDanger}
          onConfirm={confirmState.onConfirm}
          onCancel={() => setConfirmState(null)}
        />
      )}
    </div>
  )
}
