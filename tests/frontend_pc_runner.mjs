import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from 'node:fs'
import http from 'node:http'
import { createRequire } from 'node:module'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.woff': 'font/woff',
  '.woff2': 'font/woff2',
  '.json': 'application/json; charset=utf-8',
}

export function loadPlaywright(repoRoot) {
  const require = createRequire(import.meta.url)
  const localCandidates = [
    path.join(repoRoot, 'frontend', 'node_modules', 'playwright'),
    path.join(repoRoot, 'node_modules', 'playwright'),
    '/tmp/pw-runner/node_modules/playwright',
    'playwright',
  ]
  for (const mod of localCandidates) {
    try {
      return require(mod)
    } catch {
      // try next
    }
  }
  const cacheDirs = [
    path.join(os.homedir(), 'Library', 'Caches', 'ms-playwright'),
    path.join(os.homedir(), '.cache', 'ms-playwright'),
  ].filter(existsSync)
  const installedRevisions = new Set()
  for (const dir of cacheDirs) {
    for (const entry of readdirSync(dir)) {
      const m = entry.match(/^chromium(?:_headless_shell)?-(\d+)$/)
      if (m) installedRevisions.add(m[1])
    }
  }
  const npxDir = path.join(os.homedir(), '.npm', '_npx')
  if (existsSync(npxDir)) {
    const candidates = []
    for (const hash of readdirSync(npxDir)) {
      const pwDir = path.join(npxDir, hash, 'node_modules', 'playwright')
      const browsersJson = path.join(npxDir, hash, 'node_modules', 'playwright-core', 'browsers.json')
      if (!existsSync(pwDir)) continue
      let rev = ''
      try {
        const meta = JSON.parse(readFileSync(browsersJson, 'utf8'))
        rev = String(meta.browsers?.find((b) => b.name === 'chromium')?.revision || '')
      } catch {}
      candidates.push({ pwDir, matchesCache: installedRevisions.has(rev) })
    }
    candidates.sort((a, b) => Number(b.matchesCache) - Number(a.matchesCache))
    for (const c of candidates) {
      try {
        return require(c.pwDir)
      } catch {
        // try next
      }
    }
  }
  throw new Error('Playwright module not found')
}

async function startStaticServer(distDir) {
  const indexHtml = readFileSync(path.join(distDir, 'index.html'))
  const server = http.createServer((req, res) => {
    const reqPath = (req.url || '/').split('?')[0]
    const safeRel = path.normalize(reqPath).replace(/^(\.\.[/\\])+/, '').replace(/^[/\\]+/, '')
    let filePath = path.join(distDir, safeRel)
    if (!safeRel || !existsSync(filePath) || statSync(filePath).isDirectory()) {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
      res.end(indexHtml)
      return
    }
    const ext = path.extname(filePath).toLowerCase()
    res.writeHead(200, { 'Content-Type': MIME_TYPES[ext] || 'application/octet-stream' })
    res.end(readFileSync(filePath))
  })
  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', resolve)
  })
  const addr = server.address()
  return { server, baseUrl: `http://127.0.0.1:${addr.port}` }
}

export async function runPC(name, test) {
  const thisFile = fileURLToPath(import.meta.url)
  const repoRoot = path.resolve(path.dirname(thisFile), '..')
  const frontendDir = path.join(repoRoot, 'frontend')
  const tmpDir = mkdtempSync(path.join(os.tmpdir(), 'ai-audit-fe-'))
  const distDir = path.join(tmpDir, 'dist')

  let server = null
  let browser = null
  try {
    execFileSync(
      path.join(frontendDir, 'node_modules', '.bin', 'vite'),
      ['build', '--outDir', distDir, '--emptyOutDir', '--logLevel', 'warn'],
      { cwd: frontendDir, stdio: 'pipe' },
    )
    const srv = await startStaticServer(distDir)
    server = srv.server

    const { chromium } = loadPlaywright(repoRoot)
    browser = await chromium.launch({ headless: true })
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
    const page = await context.newPage()
    page.setDefaultTimeout(12000)

    const checks = await test(page, srv.baseUrl)
    console.log(`PASS: ${name} (${checks.length} checks)`)
    for (const c of checks) {
      console.log('  ✓ ' + c)
    }
  } finally {
    if (browser) await browser.close().catch(() => {})
    if (server) await new Promise((resolve) => server.close(() => resolve()))
    rmSync(tmpDir, { recursive: true, force: true })
    console.log(`CLEANUP_OK: tmpDirExists=${existsSync(tmpDir)}`)
  }
}
