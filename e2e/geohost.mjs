import http from 'node:http'
import fs from 'node:fs'
import path from 'node:path'
import os from 'node:os'
import crypto from 'node:crypto'
import { createRequire } from 'node:module'
import { spawn, execFileSync } from 'node:child_process'

const require = createRequire(import.meta.url)
const { chromium } = require('playwright')

const ROOT = process.cwd()
const DIST_DIR = path.join(ROOT, 'geohost-frontend', 'dist')
const SERVER_BIN = process.env.GEOHOST_BIN || path.join(ROOT, 'geohost-app', 'geohost-e2e')
const API_PORT = 18080
const WEB_PORT = 18088
const WEB_ORIGIN = `http://127.0.0.1:${WEB_PORT}`

function base32Decode(str) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  const clean = str.toUpperCase().replace(/=+$/, '').replace(/\s+/g, '')
  let bits = ''
  for (const ch of clean) {
    const idx = alphabet.indexOf(ch)
    if (idx === -1) throw new Error(`Invalid base32 char: ${ch}`)
    bits += idx.toString(2).padStart(5, '0')
  }
  const bytes = []
  for (let i = 0; i + 8 <= bits.length; i += 8) {
    bytes.push(parseInt(bits.slice(i, i + 8), 2))
  }
  return Buffer.from(bytes)
}

function totpAt(secret, unixSec = Math.floor(Date.now() / 1000)) {
  const key = base32Decode(secret)
  const counter = BigInt(Math.floor(unixSec / 30))
  const msg = Buffer.alloc(8)
  msg.writeBigUInt64BE(counter)
  const sum = crypto.createHmac('sha1', key).update(msg).digest()
  const off = sum[sum.length - 1] & 0x0f
  const bin = ((sum[off] & 0x7f) << 24) | (sum[off + 1] << 16) | (sum[off + 2] << 8) | sum[off + 3]
  return String(bin % 1_000_000).padStart(6, '0')
}

function isBackendPath(urlPath) {
  if (urlPath === '/admin' || urlPath === '/admin/login' || urlPath.startsWith('/admin/login?')) return false
  return [
    '/register', '/signup', '/login', '/logout', '/me', '/upload', '/healthz', '/beacon.js',
    '/auth/', '/my/', '/projects/', '/status/', '/api/', '/admin/',
  ].some(p => urlPath === p || urlPath.startsWith(p))
}

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.json': 'application/json',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
}

function startProxyServer() {
  return new Promise((resolve) => {
    const srv = http.createServer((req, res) => {
      const urlPath = (req.url || '/').split('?')[0]
      if (isBackendPath(urlPath)) {
        const preq = http.request({
          hostname: '127.0.0.1',
          port: API_PORT,
          path: req.url,
          method: req.method,
          headers: req.headers,
        }, (pres) => {
          res.writeHead(pres.statusCode || 502, pres.headers)
          pres.pipe(res)
        })
        preq.on('error', (err) => {
          res.writeHead(502, { 'Content-Type': 'text/plain' })
          res.end(String(err))
        })
        req.pipe(preq)
        return
      }
      let filePath = path.join(DIST_DIR, urlPath === '/' ? 'index.html' : urlPath)
      if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
        filePath = path.join(DIST_DIR, 'index.html')
      }
      const ext = path.extname(filePath)
      res.writeHead(200, { 'Content-Type': MIME[ext] || 'application/octet-stream' })
      fs.createReadStream(filePath).pipe(res)
    })
    srv.listen(WEB_PORT, '127.0.0.1', () => resolve(srv))
  })
}

async function waitForHealth(timeoutMs = 15000) {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    try {
      const r = await fetch(`http://127.0.0.1:${API_PORT}/healthz`)
      if (r.ok) return
    } catch {}
    await new Promise(r => setTimeout(r, 200))
  }
  throw new Error('GeoHost backend did not become healthy in time')
}

async function main() {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'geohost-e2e-'))
  const dataDir = path.join(tmpDir, 'data')
  const dbPath = path.join(dataDir, 'geohost.db')
  fs.mkdirSync(dataDir, { recursive: true })

  const serverProc = spawn(SERVER_BIN, [], {
    env: {
      ...process.env,
      GEOHOST_DATA_DIR: dataDir,
      GEOHOST_DB_PATH: dbPath,
      GEOHOST_LISTEN_ADDR: `127.0.0.1:${API_PORT}`,
      GEOHOST_BASE_DOMAIN: 'localhost',
      GEOHOST_PUBLIC_URL: WEB_ORIGIN,
      GEOHOST_ENABLE_DOCKER: '0',
      GEOHOST_BACKUP_DIR: path.join(tmpDir, 'backups'),
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  let serverLogs = ''
  serverProc.stdout.on('data', d => { serverLogs += d.toString() })
  serverProc.stderr.on('data', d => { serverLogs += d.toString() })

  const proxySrv = await startProxyServer()
  let browser

  try {
    await waitForHealth()
    browser = await chromium.launch({ headless: true })
    const context = await browser.newContext({ baseURL: WEB_ORIGIN })
    const page = await context.newPage()

    const pageErrors = []
    const badConsole = []
    page.on('pageerror', err => pageErrors.push(err.message))
    page.on('console', msg => {
      if (msg.type() === 'error') {
        const txt = msg.text()
        if (!txt.includes('401')) badConsole.push(txt)
      }
    })

    // 1. Public marketing/status/docs pages load cleanly.
    for (const route of ['/', '/explore', '/docs', '/status']) {
      await page.goto(route, { waitUntil: 'networkidle' })
      const text = await page.locator('body').innerText()
      if (text.trim().length < 20) throw new Error(`Route ${route} rendered empty body`)
    }
    console.log('PASS: Public routes (/, /explore, /docs, /status)')

    // 2. Register user through UI.
    await page.goto('/login', { waitUntil: 'networkidle' })
    await page.getByRole('button', { name: 'Create Account', exact: true }).click()
    await page.locator('input[type="email"]').fill('e2e@example.test')
    await page.locator('input[type="password"]').fill('e2epassword123')
    await page.locator('button[type="submit"]').click()
    await page.waitForURL('**/dashboard', { timeout: 10000 })
    console.log('PASS: User registration via /login')

    // 3. Settings -> Setup & Enable 2FA with real RFC 6238 code computed in Node.
    await page.goto('/settings', { waitUntil: 'networkidle' })
    await page.getByRole('button', { name: 'Enable 2FA' }).click()
    const secretEl = page.locator('code').first()
    await secretEl.waitFor({ timeout: 5000 })
    const secret = (await secretEl.innerText()).trim()
    const recoveryPre = await page.locator('pre').first().innerText()
    const firstRecovery = recoveryPre.trim().split('\n')[0].trim()
    const enableCode = totpAt(secret)
    await page.getByPlaceholder('6-digit code').fill(enableCode)
    await page.getByRole('button', { name: /Verify & Activate/i }).click()
    await page.getByText(/ENABLED \(8 recovery codes left\)/i).waitFor({ timeout: 5000 })
    console.log('PASS: 2FA setup & activation in /settings')

    // 4. Logout -> /login triggers 2FA prompt -> recovery code logs in & decrements count.
    await page.evaluate(() => fetch('/logout', { method: 'POST', credentials: 'include' }))
    await page.goto('/login', { waitUntil: 'networkidle' })
    await page.locator('input[type="email"]').fill('e2e@example.test')
    await page.locator('input[type="password"]').fill('e2epassword123')
    await page.locator('button[type="submit"]').click()
    const codeInput = page.getByPlaceholder('123456')
    await codeInput.waitFor({ timeout: 5000 })
    await codeInput.fill(firstRecovery)
    await page.locator('button[type="submit"]').click()
    await page.waitForURL('**/dashboard', { timeout: 10000 })
    await page.goto('/settings', { waitUntil: 'networkidle' })
    await page.getByText(/ENABLED \(7 recovery codes left\)/i).waitFor({ timeout: 5000 })
    console.log('PASS: 2FA login prompt & single-use recovery code')

    // 5. Promote user to admin in temp SQLite DB and verify /admin/login 2FA fix!
    execFileSync('python3', ['-c', `import sqlite3; c=sqlite3.connect(${JSON.stringify(dbPath)}); c.execute("UPDATE users SET is_admin=1 WHERE email='e2e@example.test'"); c.commit(); c.close()`])
    await page.evaluate(() => fetch('/logout', { method: 'POST', credentials: 'include' }))
    await page.goto('/admin/login', { waitUntil: 'networkidle' })
    await page.getByPlaceholder('admin@geohost.site').fill('e2e@example.test')
    await page.locator('input[type="password"]').fill('e2epassword123')
    await page.locator('button[type="submit"]').click()
    const adminCodeInput = page.getByPlaceholder('123456')
    await adminCodeInput.waitFor({ timeout: 5000 })
    // Use next 30s timestep so replay prevention accepts it cleanly right after enable!
    const adminCode = totpAt(secret, Math.floor(Date.now() / 1000) + 30)
    await adminCodeInput.fill(adminCode)
    await page.locator('button[type="submit"]').click()
    await page.waitForURL('**/admin', { timeout: 10000 })
    console.log('PASS: /admin/login with 2FA enabled')

    // 6. Verify Admin Console renders cleanly without JS errors.
    await page.waitForLoadState('networkidle')
    if (pageErrors.length > 0) {
      throw new Error(`Uncaught page errors: ${pageErrors.join(' | ')}`)
    }
    if (badConsole.length > 0) {
      throw new Error(`Unexpected console errors: ${badConsole.join(' | ')}`)
    }
    console.log('PASS: Playwright E2E suite completed with 0 uncaught errors')
  } catch (err) {
    console.error('E2E FAILED:', err)
    console.error('--- SERVER LOGS ---\n' + serverLogs.slice(-4000))
    process.exitCode = 1
  } finally {
    if (browser) await browser.close()
    proxySrv.close()
    serverProc.kill('SIGTERM')
    fs.rmSync(tmpDir, { recursive: true, force: true })
  }
}

main()
