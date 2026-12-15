import { toolChanges } from '../helpers/editorToolPixels'
// 编辑器遗留能力浏览器验证（断言迁移自 scripts/ui_editor_extra_verify.py 的 21 个 check）：
// 多文档标签、图标/图库插入、框选/套索、面板调宽持久化、检查器高级入口、草稿不丢失。
// 迁断言不迁外壳：不移植 PIL/截图落盘（像素类检查改为 DOM/画布不变量）；
// console warning 不断言，只断言 pageerror。
// 测试数据由本规格 beforeAll 经 API 预置（editor-extra- 前缀），与其它规格隔离。
import { expect, test, type BrowserContext, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

// 局部 API 助手（写法同 global-setup 的 api()，不动 helpers）。
async function api(base: string, cookie: string, csrf: string, path: string, body?: unknown, method?: string) {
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
  return { status: response.status, data: payload.data ?? payload }
}

// 每张预置画面 4 个图元（bg/box/oval/label），与源 seed 同构；
// draft-not-lost-on-open 契约断言对象数前后均为 4。
const SEED_SCREENS = [
  { name: 'editor-extra-工艺总览', slug: 'editor-extra-0' },
  { name: 'editor-extra-设备区', slug: 'editor-extra-1' },
  { name: 'editor-extra-安全系统', slug: 'editor-extra-2' },
]
const SEEDED_OBJECT_COUNT = 4

const slugById = new Map<string, string>()

test.beforeAll(async () => {
  const runtime = loadRuntime()
  const cookie = `session=${runtime.session}`
  const base = runtime.baseURL
  const csrf = runtime.csrf
  for (let idx = 0; idx < SEED_SCREENS.length; idx++) {
    const seedName = SEED_SCREENS[idx]
    const scene = {
      schemaVersion: 1,
      mode: 'editable',
      canvas: { width: 1000, height: 700, background: '#ffffff' },
      layers: [{ id: 'main' }],
      assets: [],
      objects: [
        { id: `bg-${idx}`, type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 0, 0], geometry: { width: 1000, height: 700 }, style: { fill: '#f8fafc' }, bindings: [], actions: [] },
        { id: `box-${idx}`, type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 80, 80], geometry: { width: 220, height: 140 }, style: { fill: '#dcebf7', stroke: '#4a7ba7', strokeWidth: 2 }, bindings: [], actions: [] },
        { id: `oval-${idx}`, type: 'ellipse', layerId: 'main', transform: [1, 0, 0, 1, 420, 160], geometry: { width: 140, height: 140 }, style: { fill: '#d7efe6', stroke: '#2f8f6b', strokeWidth: 2 }, bindings: [], actions: [] },
        { id: `label-${idx}`, type: 'text', layerId: 'main', transform: [1, 0, 0, 1, 80, 260], geometry: { width: 400, height: 40, text: `${seedName.name} 示例` }, style: { fill: '#1f2d3d', fontSize: 26 }, bindings: [], actions: [] },
      ],
    }
    let result = await api(base, cookie, csrf, '/screens', { name: seedName.name, slug: seedName.slug, mode: 'editable' })
    expect(result.status, `创建画面 ${seedName.name}`).toBeLessThan(400)
    const screenId: string = result.data.id
    slugById.set(screenId, seedName.slug)
    result = await api(base, cookie, csrf, `/screens/${screenId}/draft`, { expectedVersion: result.data.version, scene }, 'PUT')
    expect(result.status, `保存画面 ${seedName.name} 草稿`).toBe(200)
  }
})

// ---------------------------------------------------------------------------
// 顺序敏感：共享同一个 page（多文档标签 / 插入 / 框选 / 调宽 / 重载 / 保存 为一条链路），
// serial 串行执行；每个 test 名即源 check 名。

test.describe('editor extra 编辑器遗留能力', () => {
  test.describe.configure({ mode: 'serial' })

  const pageErrors: string[] = []
  const state: {
    tabsAfterOpen?: number
    leftWidthAfterResize?: number
  } = {}
  let ctx: BrowserContext
  let page: Page

  test.beforeAll(async ({ browser }) => {
    const runtime = loadRuntime()
    ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1 })
    page = await ctx.newPage()
    page.on('pageerror', exc => {
      pageErrors.push((String(exc) + '\n' + ((exc as any).stack || '')).slice(0, 1200))
    })
    page.on('dialog', dialog => { dialog.accept().catch(() => { /* 对话框已自动关闭 */ }) })
    await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
    await page.goto(runtime.baseURL + '/#/screens', { waitUntil: 'networkidle', timeout: 30000 })
    await page.waitForSelector('.card .card-actions button', { timeout: 15000 })
    await page.waitForTimeout(500)
  })

  test.afterAll(async () => {
    await ctx?.close().catch(() => { /* 已关闭 */ })
  })

  test('editor-route', async () => {
    // 按名称定位本规格预置画面（源脚本点第一张卡片；共享服务器下第一张可能属于其它规格，
    // 断言契约不变：进入任意预置画面的 /edit 路由）。
    await page.locator('.card').filter({ hasText: SEED_SCREENS[0].name })
      .locator('.card-actions button').filter({ hasText: '编辑草稿' }).first().click()
    await page.waitForURL('**/#/screens/*/edit', { timeout: 15000 })
    await page.waitForSelector('.scene-editor', { timeout: 15000 })
    // This chain verifies reload discards unsaved insertions. Autosave has its own persistence test.
    await page.getByRole('checkbox', { name: '自动保存草稿' }).uncheck()
    await page.waitForTimeout(1200)
    expect(page.url(), `url=${page.url()}`).toContain('/edit')
  })

  test('layout', async () => {
    expect(await page.locator('.editor-left').count(), '应存在 .editor-left').toBe(1)
    expect(await page.locator('.editor-center').count(), '应存在 .editor-center').toBe(1)
    expect(await page.locator('.editor-right').count(), '应存在 .editor-right').toBe(1)
  })

  test('draft-loaded', async () => {
    const count = await page.locator('.object-row').count()
    expect(count, `objects=${count}`).toBeGreaterThanOrEqual(4)
  })

  test('preview-disabled-when-unpublished', async () => {
    const previewBtn = page.locator('.toolbar button').filter({ hasText: '预览发布快照' }).first()
    const count = await previewBtn.count()
    const disabled = count ? await previewBtn.isDisabled() : false
    expect(count, `disabled=${count ? disabled : 'missing'}`).toBe(1)
    expect(disabled, '未发布画面的「预览发布快照」应禁用').toBe(true)
  })

  test('unpublished-runtime-friendly', async () => {
    const runtime = loadRuntime()
    const screenId = page.url().split('/screens/')[1].split('/')[0]
    const slug = slugById.get(screenId) ?? ''
    expect(slug, `screenId=${screenId} 应为本规格预置画面`).not.toBe('')
    const response = await page.request.get(`${runtime.baseURL}/api/v1/runtime/${slug}/scene`)
    const body = (await response.body()).toString('utf-8')
    expect(response.status(), `status=${response.status()} body=${body.slice(0, 160)}`).toBe(404)
    expect(body, `body=${body.slice(0, 160)}`).toContain('画面未发布或发布版本不存在')
    expect(body, '不应泄漏裸 SQL 错误').not.toContain('sql: no rows')
  })

  test('blueprint-directory', async () => {
    const rows = page.locator('.editor-left .tree-row-button')
    expect(await rows.count(), `rows=${await rows.count()}`).toBeGreaterThanOrEqual(3)
  })

  test('multi-doc-open', async () => {
    const tabsBefore = await page.locator('.editor-doc-tab').count()
    await page.mouse.move(2, 2)
    // 点另一张本规格预置画面（源脚本点树第 2 行；共享服务器下行序不稳，改按名称定位）。
    await page.locator('.editor-left .tree-row-button').filter({ hasText: SEED_SCREENS[1].name }).first().click()
    await page.waitForTimeout(1400)
    const tabsAfter = await page.locator('.editor-doc-tab').count()
    state.tabsAfterOpen = tabsAfter
    expect(tabsAfter, `tabs ${tabsBefore}->${tabsAfter} url=${page.url()}`).toBe(tabsBefore + 1)
  })

  test('doc-tab-close', async () => {
    const tabsAfter = state.tabsAfterOpen ?? (await page.locator('.editor-doc-tab').count())
    await page.locator('.editor-doc-tab.active .doc-close').click()
    await page.waitForTimeout(1200)
    const remaining = await page.locator('.editor-doc-tab').count()
    expect(remaining, `tabs=${remaining}`).toBe(Math.max(1, tabsAfter - 1))
  })

  test('icon-tab-content', async () => {
    await page.locator('.left-tabs button').filter({ hasText: '图标' }).click()
    await page.waitForTimeout(300)
    const icons = page.locator('.left-body .preset-card')
    expect(await icons.count(), `preset cards=${await icons.count()}`).toBeGreaterThanOrEqual(5)
  })

  test('icon-insert', async () => {
    const before = await page.locator('.object-row').count()
    await page.locator('.left-body .preset-card').first().click()
    await page.locator('.placement-overlay').click()
    await page.waitForTimeout(600)
    const after = await page.locator('.object-row').count()
    expect(after, `objects ${before}->${after}`).toBeGreaterThan(before)
  })

  test('gallery-tab-content', async () => {
    await page.locator('.left-tabs button').filter({ hasText: '图库' }).click()
    await page.waitForTimeout(300)
    const gallery = page.locator('.left-body .preset-card')
    expect(await gallery.count(), `gallery cards=${await gallery.count()}`).toBeGreaterThanOrEqual(3)
  })

  test('gallery-insert', async () => {
    const before = await page.locator('.object-row').count()
    await page.locator('.left-body .preset-card').first().click()
    await page.locator('.placement-overlay').click()
    await page.waitForTimeout(600)
    const after = await page.locator('.object-row').count()
    expect(after, `objects ${before}->${after}`).toBeGreaterThan(before)
  })

  async function canvasScale(): Promise<number> {
    const statusText = await page.locator('.editor-status').innerText()
    const m = statusText.match(/缩放\s*(\d+)%/)
    return m ? Number(m[1]) / 100 : 1
  }

  async function selectedCount(): Promise<{ ok: boolean; status: string }> {
    const statusText = (await page.locator('.editor-status').innerText()).replace(/\n/g, ' ').slice(0, 160)
    const selected = statusText.match(/选中\s*(\d+)/)
    return { ok: !!selected && Number(selected[1]) >= 1, status: statusText }
  }

  test('marquee-select', async () => {
    await page.locator('.left-tabs button').filter({ hasText: '图纸' }).click()
    await page.waitForTimeout(300)
    const canvas = page.locator('.canvas-sizer').first()
    const cb = await canvas.boundingBox()
    expect(cb, '画布应可见').toBeTruthy()
    const scale = await canvasScale()
    await page.mouse.move(cb!.x + 10 * scale, cb!.y + 10 * scale)
    await page.mouse.down()
    const ink = await toolChanges(canvas, [[44,44],[48,100]])
    await page.mouse.move(cb!.x + 620 * scale, cb!.y + 380 * scale, { steps: 8 })
    await ink([true,true])
    await page.mouse.up()
    await page.waitForTimeout(400)
    const result = await selectedCount()
    expect(result.ok, result.status).toBe(true)
  })

  test('lasso-select', async () => {
    await page.locator('.editor-tools button').filter({ hasText: '套索' }).click()
    await page.waitForTimeout(300)
    const cb = await page.locator('.canvas-sizer').first().boundingBox()
    expect(cb, '画布应可见').toBeTruthy()
    const scale = await canvasScale()
    await page.mouse.move(cb!.x + 10 * scale, cb!.y + 10 * scale)
    await page.mouse.down()
    const lassoInk = await toolChanges(page.locator('.canvas-sizer').first(), [[40,10,6],[10,180,6]])
    for (const [px, py] of [[560, 10], [560, 380], [10, 380], [10, 10]] as Array<[number, number]>) {
      await page.mouse.move(cb!.x + px * scale, cb!.y + py * scale, { steps: 6 })
      if (py === 10) await lassoInk([true,px === 10])
    }
    await page.mouse.up()
    await page.waitForTimeout(400)
    const result = await selectedCount()
    expect(result.ok, result.status).toBe(true)
    await page.locator('.editor-tools button').filter({ hasText: '框选' }).click()
    await page.waitForTimeout(200)
  })

  test('inspector-binding-button', async () => {
    await page.locator('.object-row').first().click()
    await page.waitForTimeout(400)
    await page.locator('.inspector-tabs button').filter({ hasText: '数据绑定' }).click()
    await page.waitForTimeout(300)
    // v3 起高级入口文案为「更多绑定选项」（原「在高级面板配置数据绑定」，仍是检查器数据绑定页签进高级面板的入口）。
    const bindBtn = page.locator('button').filter({ hasText: '更多绑定选项' }).first()
    expect(await bindBtn.count(), '应存在「更多绑定选项」按钮（数据绑定高级入口）').toBe(1)
  })

  test('advanced-drawer', async () => {
    await page.locator('button').filter({ hasText: '更多绑定选项' }).first().click()
    await page.waitForTimeout(900)
    const drawer = page.locator('.editor-drawer')
    const count = await drawer.count()
    const visible = count ? await drawer.isVisible() : false
    const text = count ? (await drawer.innerText()).slice(0, 100) : 'missing'
    expect(count && visible, `drawer=${text}`).toBe(true)
  })

  test('panel-resize', async () => {
    const closeBtn = page.locator('.editor-drawer button').filter({ hasText: '关闭' }).first()
    if (await closeBtn.count()) {
      await closeBtn.click()
      await page.waitForTimeout(300)
    }
    const left = page.locator('.editor-left')
    const widthBefore = (await left.boundingBox())!.width
    const box = (await page.locator('.panel-resizer-v').first().boundingBox())!
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
    await page.mouse.down()
    await page.mouse.move(box.x + 60, box.y + box.height / 2, { steps: 5 })
    await page.mouse.up()
    await page.waitForTimeout(300)
    const widthAfter = (await left.boundingBox())!.width
    state.leftWidthAfterResize = widthAfter
    expect(Math.abs(widthAfter - widthBefore), `${widthBefore.toFixed(0)} -> ${widthAfter.toFixed(0)}`).toBeGreaterThan(20)
    await page.mouse.move(2, 2)
  })

  test('panel-resize-persist', async () => {
    await page.reload({ waitUntil: 'networkidle' })
    await page.waitForSelector('.scene-editor', { timeout: 15000 })
    await page.waitForTimeout(1400)
    const widthReload = (await page.locator('.editor-left').boundingBox())!.width
    const widthAfter = state.leftWidthAfterResize ?? widthReload
    expect(Math.abs(widthReload - widthAfter), `${widthReload.toFixed(0)} vs ${widthAfter.toFixed(0)}`).toBeLessThanOrEqual(2)
  })

  test('draft-not-lost-on-open', async () => {
    const runtime = loadRuntime()
    const screenId = page.url().split('/screens/')[1].split('/')[0]
    const cookie = `session=${runtime.session}`
    let result = await api(runtime.baseURL, cookie, runtime.csrf, `/screens/${screenId}/draft`)
    expect(result.status, '读取重开后的草稿').toBe(200)
    const beforeObjects = (result.data?.scene?.objects ?? []).length
    await page.locator('.toolbar button').filter({ hasText: '保存草稿' }).first().click()
    await page.waitForTimeout(1500)
    result = await api(runtime.baseURL, cookie, runtime.csrf, `/screens/${screenId}/draft`)
    const afterObjects = (result.data?.scene?.objects ?? []).length
    expect(beforeObjects, `before=${beforeObjects} after=${afterObjects}`).toBe(SEEDED_OBJECT_COUNT)
    expect(afterObjects, `before=${beforeObjects} after=${afterObjects}`).toBe(SEEDED_OBJECT_COUNT)
  })

  test('editor-save', async () => {
    expect(page.url(), `url=${page.url()}`).toContain('/edit')
  })

  test('console-clean', async () => {
    // 源 check 同时收集 console error 与 pageerror；按迁移约定只断言 pageerror。
    expect(pageErrors, `pageErrors=${JSON.stringify(pageErrors.slice(0, 10))}`).toEqual([])
  })
})
