// 运行态与管理端冒烟（断言迁移自 scripts/browser_runtime_smoke.py）：
// 1) 只读发布视图渲染出非空画布且无页面异常；
// 2) 带会话的管理端概览页可加载且无错误横幅。
import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test.describe('runtime smoke', () => {
  test('published view renders a non-blank canvas without page errors', async ({ page }) => {
    const runtime = loadRuntime()
    const errors: string[] = []
    page.on('pageerror', exc => errors.push('pageerror:' + String(exc)))
    await page.goto(runtime.viewURL, { waitUntil: 'networkidle', timeout: 30_000 })
    await page.waitForTimeout(2000)
    const info = await page.evaluate(() => ({
      canvases: Array.from(document.querySelectorAll('canvas')).map((c: HTMLCanvasElement) => ({ w: c.width, h: c.height, data: c.toDataURL().length })),
      warnings: Array.from(document.querySelectorAll('.scene-warning, .scene-diagnostics')).map(x => x.textContent),
      viewer: document.querySelectorAll('.viewer').length,
      shellNodes: document.querySelectorAll('main.runtime > header, .viewer-tools, .viewer-note, main.runtime > footer').length,
    }))
    expect(info.canvases.length, '发布视图应渲染画布').toBeGreaterThan(0)
    expect(Math.max(...info.canvases.map(c => c.data)), '画布像素数据不应为空').toBeGreaterThan(1000)
    expect(info.warnings.join(''), '发布视图不应有画面级警告').toBe('')
    expect(info.shellNodes, '常驻外壳应从 DOM 移除').toBe(0)
    await expect(page.getByRole('img', { name: '组态画面', exact: true }).locator('canvas').first()).toBeVisible()
    expect(errors.join(''), '发布视图不应有页面异常').toBe('')
  })

  test('admin overview loads with the authenticated session', async ({ page }) => {
    const runtime = loadRuntime()
    const errors: string[] = []
    page.on('pageerror', exc => errors.push('pageerror:' + String(exc)))
    await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
    await page.goto(runtime.baseURL + '/#/overview', { waitUntil: 'networkidle', timeout: 30_000 })
    await page.waitForTimeout(1500)
    const info = await page.evaluate(() => ({
      text: document.body.innerText.slice(0, 1200),
      alerts: Array.from(document.querySelectorAll('.alert.error')).map(x => x.textContent),
    }))
    expect(info.text.length, '概览页应有内容').toBeGreaterThan(50)
    expect(info.alerts.join(''), '概览页不应出现错误横幅').toBe('')
    expect(errors.join(''), '概览页不应有页面异常').toBe('')
  })
})
