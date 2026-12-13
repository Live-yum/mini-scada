// 合成样例覆盖三种导入模式下的发布与运行画面渲染。
import { expect, test } from '@playwright/test'
import { readdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { loadRuntime } from '../helpers/runtime'

const HERE = resolve(fileURLToPath(import.meta.url), '..', '..', '..')
const FIXTURE_DIR = resolve(HERE, '..', 'internal', 'mgp', 'testdata', 'fixtures')
const MODES = ['editable', 'appearance', 'hybrid'] as const

interface ApiResult { status: number; data: any; setCookie: string[] }

async function api(base: string, cookie: string, csrf: string, path: string, body?: unknown, method?: string): Promise<ApiResult> {
  const response = await fetch(base + '/api/v1' + path, {
    method: method ?? (body === undefined ? 'GET' : 'POST'),
    headers: {
      'Origin': base,
      ...(body !== undefined && !(body instanceof FormData) ? { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf } : {}),
      ...(body instanceof FormData ? { 'X-CSRF-Token': csrf } : {}),
      ...(cookie ? { 'Cookie': cookie } : {}),
    },
    body: body === undefined ? undefined : body instanceof FormData ? body : JSON.stringify(body),
  })
  let payload: any = {}
  try { payload = await response.json() } catch { /* 空响应 */ }
  const setCookie: string[] = typeof (response.headers as any).getSetCookie === 'function' ? (response.headers as any).getSetCookie() : []
  return { status: response.status, data: payload.data ?? payload, setCookie }
}

async function importPublishView(base: string, cookie: string, csrf: string, fixture: string, mode: string): Promise<{ viewURL: string; slug: string }> {
  // 创建独立画面 → 编辑器导入接口（任务化）→ 轮询 → 发布 → 签发视图令牌。
  const name = `矩阵-${mode}-${fixture}`
  const slug = `matrix-${mode}-${fixture.replace(/[^a-z0-9]+/gi, '-').toLowerCase()}`
  let result = await api(base, cookie, csrf, '/screens', { name, slug, mode: 'editable' })
  expect(result.status, `创建画面 ${name}`).toBeLessThan(400)
  const screenId: string = result.data.id
  const version: number = result.data.version
  const form = new FormData()
  const { readFileSync } = await import('node:fs')
  form.append('file', new Blob([readFileSync(resolve(FIXTURE_DIR, fixture))]), fixture)
  form.append('mode', mode)
  form.append('expectedVersion', String(version))
  form.append('replace', 'true')
  result = await api(base, cookie, csrf, `/screens/${screenId}/import`, form)
  expect(result.status, `导入任务 ${name}: ${JSON.stringify(result.data)}`).toBe(202)
  const taskId: string = result.data.id
  let task: any = {}
  for (let attempt = 0; attempt < 200; attempt++) {
    const poll = await api(base, cookie, csrf, `/import-tasks/${taskId}`)
    task = poll.data
    if (['completed', 'failed', 'cancelled'].includes(task.status)) break
    await new Promise(f => setTimeout(f, 100))
  }
  expect(task.status, `导入任务完成 ${name}`).toBe('completed')
  // 发布（确认警告：fixture 画面可能有占位/未绑定提示）。
  result = await api(base, cookie, csrf, `/screens/${screenId}/publish`, { expectedVersion: version + 1, confirmWarnings: true })
  expect(result.status, `发布 ${name}`).toBe(200)
  result = await api(base, cookie, csrf, `/screens/${screenId}/tokens`, { expiresInHours: 1 })
  expect(result.status, `视图令牌 ${name}`).toBe(200)
  return { viewURL: `${base}/view/${slug}#token=${result.data.token}`, slug }
}

const fixtures = readdirSync(FIXTURE_DIR).filter(name => name.toLowerCase().endsWith('.mgp')).sort()

test.describe('MGP import matrix', () => {
  for (const fixture of fixtures) {
    for (const mode of MODES) {
      test(`${fixture} × ${mode} 可导入发布且运行态非空白`, async ({ page }) => {
        const runtime = loadRuntime()
        const errors: string[] = []
        page.on('pageerror', exc => errors.push('pageerror:' + String(exc)))
        const { viewURL } = await importPublishView(runtime.baseURL, `session=${runtime.session}`, runtime.csrf, fixture, mode)
        await page.goto(viewURL, { waitUntil: 'networkidle', timeout: 60_000 })
        await page.waitForTimeout(1200)
        const info = await page.evaluate(() => ({
          canvases: Array.from(document.querySelectorAll('canvas')).map((c: HTMLCanvasElement) => ({ data: c.toDataURL().length })),
          warnings: Array.from(document.querySelectorAll('.scene-warning, .scene-diagnostics')).map(x => x.textContent),
          shellNodes: document.querySelectorAll('main.runtime > header, .viewer-tools, .viewer-note, main.runtime > footer').length,
        }))
        // 空白画面（Untitled0fixture_blank）对象为空属预期；其余 fixture 必须画布非空白。
        if (fixture !== 'Untitled0fixture_blank.mgp') {
          expect(info.canvases.length, '运行态应有画布').toBeGreaterThan(0)
          expect(Math.max(...info.canvases.map(c => c.data)), '画布像素数据不应为空').toBeGreaterThan(1000)
        }
        expect(info.warnings.join(''), '运行态不应有画面级警告').toBe('')
        expect(info.shellNodes, '三种模式都不保留常驻管理外壳').toBe(0)
        expect(errors.join(''), '运行态不应有页面异常').toBe('')
      })
    }
  }
})
