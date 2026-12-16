import { expect, test, type BrowserContext, type Locator, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { loadRuntime } from '../helpers/runtime'
import { appearanceKey } from '../../src/shared/presentation/appearance'

const dimensions = [{ width: 1920, height: 1080 }, { width: 1280, height: 720 }, { width: 390, height: 844 }]
const designs = ['blueprint', 'grove', 'aurora', 'folio', 'graphite']
const modes = ['light', 'dark']
const settings = [
  ['general', '基础设置'], ['historian', '历史数据库'], ['limits', '采集与导入限制'],
  ['status', '运行状态'], ['logs', '日志'], ['backup', '备份恢复'], ['security', '管理员安全'],
] as const
const missing = 'f7'.repeat(16)

async function offlineBoundary(context: BrowserContext) {
  const rt = loadRuntime(), origin = new URL(rt.baseURL).origin
  expect(new URL(origin).hostname).toBe('127.0.0.1')
  const external: string[] = [], writes: string[] = [], errors: string[] = []
  await context.addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await context.route('**/*', request => {
    const address = new URL(request.request().url())
    if (address.origin === origin || ['blob:', 'data:'].includes(address.protocol)) return request.fallback()
    external.push(address.origin)
    return request.abort('blockedbyclient')
  })
  await context.routeWebSocket(address => address.origin !== origin.replace(/^http/, 'ws'), socket => {
    external.push('non-loopback websocket')
    socket.close({ code: 1008, reason: 'isolated acceptance' })
  })
  context.on('request', request => {
    const path = new URL(request.url()).pathname, method = request.method()
    // These query endpoints use POST for a bounded array of point IDs;
    // seeded points from other specs may trigger them on page entry.
    if (method === 'POST' && ['/api/v1/values/latest', '/api/v1/points/inspect'].includes(path)) return
    if (path.startsWith('/api/v1/') && !['GET', 'HEAD', 'OPTIONS'].includes(method)) writes.push(method + ' ' + path)
  })
  const watch = (page: Page) => page.on('pageerror', error => errors.push(error.message))
  const done = () => { expect(external).toEqual([]); expect(writes).toEqual([]); expect(errors).toEqual([]) }
  const open = (page: Page, hash: string) => page.goto(origin + '/#' + hash, { waitUntil: 'domcontentloaded' })
  // Request context is used only for these explicit synthetic fixture writes;
  // browser mutation tracking above remains strict during all walkthroughs.
  async function seed(path: string, options: { data?: unknown; multipart?: Record<string, string | { name: string; mimeType: string; buffer: Buffer }> }) {
    const reply = await context.request.post(origin + '/api/v1' + path, {
      ...options, headers: { Origin: origin, 'X-CSRF-Token': rt.csrf },
    })
    expect(reply.ok(), 'local synthetic fixture ' + path + ': ' + reply.status()).toBe(true)
    return (await reply.json()).data as { id: string }
  }
  return { rt, origin, watch, done, open, seed }
}

function heading(page: Page, name: string | RegExp) {
  return page.getByRole('heading', { name, exact: true })
}

async function noDocumentOverflow(page: Page, viewportWidth: number, label: string) {
  const width = await page.evaluate(() => document.documentElement.scrollWidth)
  expect(width, label + ' document horizontal overflow').toBeLessThanOrEqual(viewportWidth + 1)
}

// Only solid surfaces are tested. This alpha-composites the resolved CSS
// layers and measures the ring against its actual inner/outer surface.
async function paint(subject: Locator, kind: 'text' | 'focus') {
  return subject.evaluate((node, type) => {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 1
    const ctx = canvas.getContext('2d', { willReadFrequently: true })!
    const rgba = (color: string) => {
      ctx.clearRect(0, 0, 1, 1)
      ctx.fillStyle = 'transparent'
      ctx.fillStyle = color
      ctx.fillRect(0, 0, 1, 1)
      const p = ctx.getImageData(0, 0, 1, 1).data
      return [p[0], p[1], p[2], p[3] / 255]
    }
    const over = (front: number[], back: number[]) => {
      const alpha = front[3] + back[3] * (1 - front[3])
      return alpha ? [0, 1, 2].map(i => (front[i] * front[3] + back[i] * back[3] * (1 - front[3])) / alpha).concat(alpha)
        : [0, 0, 0, 0]
    }
    const style = getComputedStyle(node)
    let solid = Number(style.opacity) === 1
    const layers: number[][] = []
    for (let el: Element | null = type === 'focus' && Number.parseFloat(style.outlineOffset) >= 0 ? node.parentElement : node; el; el = el.parentElement) {
      const css = getComputedStyle(el)
      solid &&= css.backgroundImage === 'none' && Number(css.opacity) === 1
      const background = rgba(css.backgroundColor)
      layers.push(background)
      if (background[3] === 1) break
    }
    const background = layers.reduceRight((beneath, layer) => over(layer, beneath), [255, 255, 255, 1])
    const ink = over(rgba(type === 'focus' ? style.outlineColor : style.color), background)
    const lum = (channels: number[]) => [0.2126, 0.7152, 0.0722].reduce((sum, weight, i) => {
      const v = channels[i] / 255
      return sum + weight * (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)
    }, 0)
    const a = lum(ink), b = lum(background)
    return { solid, ratio: (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
      focused: node.matches(':focus-visible'), outline: style.outlineStyle, width: Number.parseFloat(style.outlineWidth) }
  }, kind)
}

test('配置页三屏宽 × 五主题日夜：连接状态、基础控件及真实焦点', async ({ page, context }, info) => {
  test.setTimeout(105_000)
  const check = await offlineBoundary(context)
  const { id } = await check.seed('/connections', {
    data: { name: '阶段四合成对比 ' + info.project.name, protocol: 'simulator', options: {} },
  })
  const points = await context.newPage(), screens = await context.newPage(), settingsPage = await context.newPage()
  const tabs = [page, points, screens, settingsPage]
  for (const tab of tabs) check.watch(tab)
  // Product tokens are sampled after paint without color-transition artifacts;
  // Stage 1 tests the actual appearance controls and Stage 2 motion defaults.
  await Promise.all(tabs.map(tab => tab.emulateMedia({ reducedMotion: 'reduce' })))
  await Promise.all([
    check.open(page, '/connections/' + id), check.open(points, '/points'),
    check.open(screens, '/screens'), check.open(settingsPage, '/settings/limits'),
  ])
  const connectionPanel = page.locator('.pane-main .panel').first()
  const status = connectionPanel.locator('.panel-head .sub .tag').first()
  const connectionControl = connectionPanel.getByRole('button', { name: '编辑', exact: true })
  const pointSearch = points.getByLabel('搜索测点代码、名称或别名', { exact: true })
  const screenCreate = screens.getByRole('button', { name: '新建图纸', exact: true })
  const limits = settingsPage.getByRole('spinbutton', { name: '归档上限（MB）', exact: true })
  const probes = [
    { page, name: '连接状态与详情按钮', text: status, focus: connectionControl },
    { page: points, name: '测点筛选', text: points.getByRole('button', { name: '搜索', exact: true }), focus: pointSearch },
    { page: screens, name: '画面创建', text: screenCreate, focus: screenCreate },
    { page: settingsPage, name: '导入限制字段', text: settingsPage.getByRole('button', { name: '保存导入限制', exact: true }), focus: limits },
  ]
  await expect(status).not.toHaveText('')
  for (const viewport of dimensions) {
    await Promise.all(tabs.map(tab => tab.setViewportSize(viewport)))
    for (const subject of probes) {
      await subject.page.bringToFront()
      await expect(subject.text).toBeVisible()
      await expect(subject.focus).toBeEnabled()
      await subject.focus.focus()
      await subject.page.keyboard.press('Shift+Tab')
      await subject.page.keyboard.press('Tab')
      await expect(subject.focus).toBeFocused()
    }
    for (const design of designs) for (const mode of modes) {
      await page.evaluate(({ key, value }) => {
        const oldValue = localStorage.getItem(key)
        localStorage.setItem(key, value)
        window.dispatchEvent(new StorageEvent('storage', { key, oldValue, newValue: value, storageArea: localStorage }))
      }, { key: appearanceKey, value: design + ':' + mode })
      await Promise.all(tabs.map(async tab => {
        await expect(tab.locator('html')).toHaveAttribute('data-ui-theme', design)
        await expect(tab.locator('html')).toHaveAttribute('data-ui-mode', mode)
      }))
      for (const subject of probes) {
        await subject.page.bringToFront()
        const label = [viewport.width, design, mode, subject.name].join(' / ')
        const [text, ring] = await Promise.all([paint(subject.text, 'text'), paint(subject.focus, 'focus')])
        expect(text.solid, label + ' solid text surface').toBe(true)
        expect(text.ratio, label + ' text contrast').toBeGreaterThanOrEqual(4.5)
        expect(ring, label + ' visible solid keyboard focus').toMatchObject({ solid: true, focused: true, outline: 'solid' })
        expect(ring.width, label + ' outline width').toBeGreaterThanOrEqual(2)
        expect(ring.ratio, label + ' outline contrast').toBeGreaterThanOrEqual(3)
        await noDocumentOverflow(subject.page, viewport.width, label)
      }
    }
  }
  check.done()
  await Promise.all([points.close(), screens.close(), settingsPage.close()])
})

test('22 个管理地址：窄屏可达、设置与未知 Hash 归位、兼容入口可用', async ({ page, context }, info) => {
  test.setTimeout(100_000)
  await page.setViewportSize(dimensions[2])
  const check = await offlineBoundary(context)
  check.watch(page)
  const connectionName = '阶段四合成深链 ' + info.project.name
  const connection = await check.seed('/connections', { data: { name: connectionName, protocol: 'simulator', options: {} } })
  const batch = await check.seed('/imports/stage', { multipart: {
    mode: 'editable',
    file: { name: 'fixture_rect.mgp', mimeType: 'application/octet-stream',
      buffer: readFileSync(new URL('../../../internal/mgp/testdata/fixtures/fixture_rect.mgp', import.meta.url)) },
  } })
  expect(batch.id).toMatch(/^[a-f0-9]{32}$/)
  const editorPath = '/screens/' + check.rt.screenId + '/edit'
  const versionsPath = '/screens/' + check.rt.screenId + '/versions'
  const routes: [string, () => Locator][] = [
    ['/overview', () => heading(page, '运行概览')],
    ['/connections', () => page.getByRole('button', { name: '通道视图', exact: true, pressed: true })],
    ['/connections/' + connection.id, () => heading(page, connectionName)],
    ['/devices', () => heading(page, '设备视图')],
    ['/points', () => heading(page, '测点管理')],
    ['/points/import', () => heading(page, '点表导入')],
    ['/realtime', () => page.getByRole('group', { name: '数据来源', exact: true })],
    ['/alarms', () => heading(page, '报警管理')],
    ['/history', () => heading(page, '历史趋势')],
    ['/screens', () => page.getByRole('button', { name: '新建图纸', exact: true })],
    [editorPath, () => page.locator('.canvas-scroll canvas')],
    ['/screens/versions', () => heading(page, '选择画面')],
    [versionsPath, () => heading(page, /^版本与发布：.+/)],
    ['/imports', () => heading(page, '导入任务')],
    ['/imports/' + batch.id, () => page.getByRole('region', { name: '暂存预览', exact: true }).getByRole('heading', { name: 'fixture_rect.mgp', exact: true })],
    ...settings.map(([key, title]): [string, () => Locator] => ['/settings/' + key, () => heading(page, title)]),
  ]
  expect(routes).toHaveLength(22)
  for (const [hash, ready] of routes) {
    await check.open(page, hash)
    await expect(page).toHaveURL(check.origin + '/#' + hash)
    await expect(ready()).toBeVisible()
    if (hash === '/connections') {
      // Both historical and current builds open the channel workbench by
      // default. The register is a separate view within this same route.
      await expect(page.getByText('请选择一个通道', { exact: true })).toBeVisible()
      const register = page.getByRole('button', { name: '全部连接', exact: true })
      await expect(register).toHaveAttribute('aria-pressed', 'false')
      await register.press('Enter')
      await expect(register).toHaveAttribute('aria-pressed', 'true')
      await expect(heading(page, '全部连接')).toBeVisible()
      await expect(page.getByRole('table', { name: '全部连接', exact: true })).toBeVisible()
      await expect(page).toHaveURL(check.origin + '/#/connections')
    }
    await noDocumentOverflow(page, 390, hash)
  }
  // Same-component history must not assign a previous preview to a
  // different batch. The index may intentionally keep a resumable preview.
  const importDetail = '/imports/' + batch.id, wrongBatch = '/imports/' + missing
  const preview = page.getByRole('region', { name: '暂存预览', exact: true })
  const importPanel = page.locator('.import-page')
  await check.open(page, importDetail)
  await expect(preview.getByRole('heading', { name: 'fixture_rect.mgp', exact: true })).toBeVisible()
  await check.open(page, wrongBatch)
  await expect(importPanel.getByRole('alert')).toBeVisible()
  await expect(preview).toHaveCount(0)
  await page.goBack({ waitUntil: 'domcontentloaded' })
  await expect(page).toHaveURL(check.origin + '/#' + importDetail)
  await expect(preview.getByRole('heading', { name: 'fixture_rect.mgp', exact: true })).toBeVisible()
  await page.goForward({ waitUntil: 'domcontentloaded' })
  await expect(page).toHaveURL(check.origin + '/#' + wrongBatch)
  await expect(importPanel.getByRole('alert')).toBeVisible()
  await expect(preview).toHaveCount(0)

  // The two explicit default redirects and the unknown-Hash fallback
  // are transitions, not extra page shapes.
  await check.open(page, '/settings')
  await expect(page).toHaveURL(check.origin + '/#/settings/general')
  await expect(heading(page, '基础设置')).toBeVisible()
  await page.reload({ waitUntil: 'domcontentloaded' })
  await expect(heading(page, '基础设置')).toBeVisible()
  await check.open(page, '/this-hash-route-does-not-exist')
  await expect(page).toHaveURL(check.origin + '/#/overview')
  await expect(heading(page, '运行概览')).toBeVisible()
  await page.goBack({ waitUntil: 'domcontentloaded' })
  await expect(page).toHaveURL(check.origin + '/#/settings/general')
  await expect(heading(page, '基础设置')).toBeVisible()
  await check.open(page, '/')
  await expect(page).toHaveURL(check.origin + '/#/overview')
  await expect(heading(page, '运行概览')).toBeVisible()
  check.done()
})

test('失效深链不是成功：冷启动缺失四类 ID，不显示错误对象的操作', async ({ page, context }) => {
  test.setTimeout(65_000)
  await page.setViewportSize(dimensions[1])
  const check = await offlineBoundary(context)
  check.watch(page)
  const apiStatuses: { path: string; code: number }[] = []
  page.on('response', response => {
    const { pathname } = new URL(response.url())
    if (pathname.startsWith('/api/v1/') && pathname.endsWith('/' + missing)) apiStatuses.push({ path: pathname, code: response.status() })
  })
  // Full document loads ensure failures are unambiguous, not a prior editor
  // tab intentionally left on screen to protect unsaved work.
  const cold = async (destination: string) => {
    await page.goto('about:blank')
    await check.open(page, destination)
    await expect(page).toHaveURL(check.origin + '/#' + destination)
  }
  await cold('/connections/' + missing)
  await expect(heading(page, '连接详情')).toBeVisible()
  await expect(page.locator('.pane-main').getByRole('alert')).toBeVisible()
  await expect(page.getByRole('tablist', { name: '通道详情', exact: true })).toHaveCount(0)
  await cold('/screens/' + missing + '/versions')
  await expect(page.locator('.app-main').getByRole('alert')).toBeVisible()
  await expect(heading(page, '版本与发布')).toBeVisible()
  await expect(page.getByRole('button', { name: '重新读取指定画面', exact: true })).toBeEnabled()
  await expect(heading(page, '选择画面')).toHaveCount(0)
  await expect(page.locator('.release-page')).toHaveCount(0)
  await cold('/screens/' + missing + '/edit')
  await expect(page.locator('.editor-route').getByRole('alert')).toBeVisible()
  await expect(page.locator('.canvas-scroll canvas')).toHaveCount(0)
  const save = page.getByRole('button', { name: '保存草稿', exact: true })
  if (await save.count()) await expect(save).toBeDisabled()
  await cold('/imports/' + missing)
  await expect(heading(page, '导入任务')).toBeVisible()
  await expect(page.locator('.import-page').getByRole('alert')).toBeVisible()
  await expect(page.getByRole('region', { name: '暂存预览', exact: true })).toHaveCount(0)
  const badRequests: string[] = []
  page.on('request', request => {
    const { pathname } = new URL(request.url())
    if (pathname === '/api/v1/imports/not-a-batch-id') badRequests.push(pathname)
  })
  await cold('/imports/not-a-batch-id')
  await expect(page.locator('.import-page').getByRole('alert')).toContainText('暂存批次 ID 无效')
  expect(badRequests).toEqual([])
  for (const resource of ['connections', 'screens', 'imports']) {
    expect(apiStatuses, resource + ' real missing ID status').toContainEqual({ path: '/api/v1/' + resource + '/' + missing, code: 404 })
  }
  check.done()
})
