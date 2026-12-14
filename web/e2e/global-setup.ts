// 全局编排（迁移自 scripts/browser_runtime_smoke.py 的服务/数据准备）：
// 构建 server → 临时数据目录启动 → /health/live 就绪 → 初始化管理员 →
// 创建并发布一张含标题文本的画面 → 签发只读视图令牌 → 写 .runtime.json。
import { execFileSync, spawn } from 'node:child_process'
import { mkdirSync, writeFileSync, openSync } from 'node:fs'
import { randomBytes } from 'node:crypto'
import { createServer } from 'node:net'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { RUNTIME_FILE } from './helpers/runtime'

const HERE = dirname(fileURLToPath(import.meta.url))
const REPO = resolve(HERE, '..', '..')

async function freePort(): Promise<number> {
  return new Promise((fulfil, reject) => {
    const probe = createServer()
    probe.once('error', reject)
    probe.listen(0, '127.0.0.1', () => {
      const address = probe.address()
      if (!address || typeof address === 'string') { probe.close(); reject(new Error('无法获取空闲端口')); return }
      const port = address.port
      probe.close(() => fulfil(port))
    })
  })
}

async function api(base: string, cookie: string, csrf: string, path: string, body?: unknown, method?: string): Promise<{ status: number; data: any; setCookie: string[] }> {
  const response = await fetch(base + '/api/v1' + path, {
    method: method ?? (body === undefined ? 'GET' : 'POST'),
    headers: {
      'Origin': base,
      ...(body !== undefined ? { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf } : {}),
      ...(cookie ? { 'Cookie': cookie } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  let payload: any = {}
  try { payload = await response.json() } catch { /* 空响应 */ }
  const setCookie: string[] = typeof (response.headers as any).getSetCookie === 'function' ? (response.headers as any).getSetCookie() : []
  return { status: response.status, data: payload.data ?? payload, setCookie }
}

export default async function globalSetup() {
  // An explicitly selected trusted CI artifact allows offline drawing tests.
  // The default continues to build and test the current worktree.
  const provided = process.env.SCADA_VERIFICATION_BINARY?.trim()
  const buildDir = resolve(HERE, '..', '..', '.tmp', 'e2e')
  mkdirSync(buildDir, { recursive: true })
  const binary = provided ? resolve(provided) : resolve(buildDir, process.platform === 'win32' ? 'server.exe' : 'server')
  if (!provided) {
    // 内嵌 web/dist；先构建当前前端，Windows 的 npm.cmd 需要 shell 包装。
    execFileSync(process.platform === 'win32' ? 'npm.cmd' : 'npm', ['run', 'build:prod'], { cwd: resolve(HERE, '..'), stdio: 'inherit', shell: true })
    execFileSync('go', ['build', '-o', binary, './cmd/server'], { cwd: REPO, stdio: 'inherit' })
  }

  const dataDir = resolve(buildDir, 'data-' + Date.now())
  mkdirSync(dataDir, { recursive: true })
  const port = await freePort()
  const base = `http://127.0.0.1:${port}`
  const log = openSync(resolve(buildDir, 'server.log'), 'a')
  const env: NodeJS.ProcessEnv = {}
  for (const [key, value] of Object.entries(process.env)) if (!key.startsWith('MINISCADA_') && value !== undefined) env[key] = value
  // Keep backup snapshots and verification scratch files in this isolated run.
  const scratch = resolve(dataDir, 'tmp')
  mkdirSync(scratch, { recursive: true })
  env.TMP = env.TEMP = env.TMPDIR = scratch
  if(process.env.SCADA_TEST_LOGIN==='1')env.MINISCADA_MASTER_KEY=randomBytes(32).toString('base64')
  env.MINISCADA_DATA = dataDir
  env.MINISCADA_LISTEN = `127.0.0.1:${port}`
  // 矩阵/视图类用例会集中交换视图令牌，放开本机限流额度（生产默认 5/分钟不变）。
  env.MINISCADA_RATE_MAX_ATTEMPTS = '10000'
  const server = spawn(binary, [], { cwd: dataDir, env, stdio: ['ignore', log, log], detached: false })

  let ready = false
  for (let attempt = 0; attempt < 300; attempt++) {
    try {
      const response = await fetch(base + '/api/v1/health/live', { signal: AbortSignal.timeout(2000) })
      const payload = await response.json().catch(() => ({}))
      if (response.status === 200 && payload?.data?.status === 'live') { ready = true; break }
    } catch { /* 服务尚未就绪 */ }
    await new Promise(f => setTimeout(f, 100))
  }
  if (!ready) { server.kill(); throw new Error('e2e 服务未在限时内就绪') }

  const credentials = { username: 'admin', password: 'synthetic-playwright-e2e' }
  let result = await api(base, '', '', '/auth/setup', credentials)
  if (result.status >= 400 && result.status !== 409) throw new Error('管理员初始化失败: ' + result.status)
  result = await api(base, '', '', '/auth/login', credentials)
  if (result.status !== 200) throw new Error('登录失败: ' + result.status)
  const sessionCookie = result.setCookie.map(entry => /session=([^;]+)/.exec(entry)?.[1]).find(Boolean) ?? ''
  const csrf: string = result.data?.csrfToken ?? ''
  const cookieHeader = `session=${sessionCookie}`
  if (!sessionCookie) throw new Error('登录响应缺少 session cookie')

  const scene = {
    schemaVersion: 1,
    canvas: { width: 800, height: 600 },
    mode: 'editable',
    layers: [{ id: 'main' }],
    assets: [],
    objects: [
      { id: 'bg', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 0, 0], geometry: { width: 800, height: 600 }, style: { fill: '#ffffff' }, bindings: [], actions: [] },
      { id: 'title', type: 'text', layerId: 'main', transform: [1, 0, 0, 1, 80, 80], geometry: { width: 600, height: 60, text: '浏览器验收标题' }, style: { fill: '#123456', fontSize: 32 }, bindings: [], actions: [] },
      { id: 'box', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 200, 200], geometry: { width: 320, height: 180 }, style: { fill: '#2f6fed', stroke: '#123456', strokeWidth: 3 }, bindings: [], actions: [] },
    ],
  }
  result = await api(base, cookieHeader, csrf, '/screens', { name: '浏览器验收', slug: 'browser-playwright', mode: 'editable' })
  if (result.status >= 400) throw new Error('创建画面失败: ' + result.status)
  const screenId: string = result.data.id
  const version: number = result.data.version
  result = await api(base, cookieHeader, csrf, `/screens/${screenId}/draft`, { expectedVersion: version, scene }, 'PUT')
  if (result.status !== 200) throw new Error('保存草稿失败: ' + result.status)
  result = await api(base, cookieHeader, csrf, `/screens/${screenId}/publish`, { expectedVersion: version + 1, confirmWarnings: true })
  if (result.status !== 200) throw new Error('发布失败: ' + result.status)
  result = await api(base, cookieHeader, csrf, `/screens/${screenId}/tokens`, { expiresInHours: 1 })
  if (result.status !== 200) throw new Error('视图令牌失败: ' + result.status)
  const token: string = result.data.token

  writeFileSync(RUNTIME_FILE, JSON.stringify({
    baseURL: base,
    viewURL: `${base}/view/browser-playwright#token=${token}`,
    session: sessionCookie,
    csrf,
    screenId,
    slug: 'browser-playwright',
    serverPID: server.pid,
    dataDir,
  }, null, 2))
}
