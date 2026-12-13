// 主要管理页加载矩阵（断言迁移自 scripts/browser_page_matrix.py 的核心页可达性）：
// 每个主导航页可加载、无页面异常、无错误横幅。
import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

const ROUTES = [
  { hash: '/overview', name: '概览' },
  { hash: '/connections', name: '连接管理' },
  { hash: '/points', name: '测点管理' },
  { hash: '/devices', name: '设备视图' },
  { hash: '/realtime', name: '实时数据' },
  { hash: '/history', name: '历史趋势' },
  { hash: '/screens', name: '画面管理' },
  { hash: '/screens/versions', name: '版本与发布' },
  { hash: '/settings/general', name: '基础设置' },
  { hash: '/settings/status', name: '运行状态' },
]

test.describe('page matrix', () => {
  for (const route of ROUTES) {
    test(`${route.name} 页面可加载`, async ({ page }) => {
      const runtime = loadRuntime()
      const errors: string[] = []
      page.on('pageerror', exc => errors.push('pageerror:' + String(exc)))
      await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
      await page.goto(runtime.baseURL + '/#' + route.hash, { waitUntil: 'networkidle', timeout: 30_000 })
      await page.waitForTimeout(800)
      const info = await page.evaluate(() => ({
        text: document.body.innerText.slice(0, 800),
        alerts: Array.from(document.querySelectorAll('.alert.error')).map(x => x.textContent),
      }))
      expect(info.text.length, `${route.name} 应有内容`).toBeGreaterThan(20)
      expect(info.alerts.join(''), `${route.name} 不应出现错误横幅`).toBe('')
      expect(errors.join(''), `${route.name} 不应有页面异常`).toBe('')
    })
  }
})
