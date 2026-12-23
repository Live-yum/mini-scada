// 界面重设计验收断言迁移（迁断言，不迁外壳）。
// 源断言：
//   scripts/ui_redesign_acceptance.py  — run_browser() 中每个 check(name, ok, detail)
//   scripts/ui_redesign_screenshots.py — 逐路由的 hasAppShell/hasErrorAlert 页面契约
// 未迁移的外壳：临时服务编排（由 global-setup.ts 承担）、截图落盘、PIL/像素基线、
// JSON 验收报告、chrome/edge 多浏览器矩阵。验收用例默认 1440x900 视口执行一遍，
// 仅 no-horizontal-overflow（宽度相关）与页面契约矩阵保留 1280x720 维度。
// 迁移规则：
//   1) 每个源 check 名对应一个 test 名，便于追溯。
//   2) 数据预置在 test.beforeAll 用 fetch 调 API（模式照 global-setup.ts 的 api()）；
//      连接/画面名称与 slug、测点 code 统一带 ui-redesign- 前缀 —— connections.name、
//      points.code（COLLATE NOCASE UNIQUE）与 screens.slug 均为全局唯一约束
//      （migrations/001_init.sql），同一服务实例跑全部 spec，必须避免冲突。
//   3) 不移植 PIL/像素基线/截图落盘：像素对照类检查改为等价的 DOM/画布不变量
//      （canvas.toDataURL().length > 1000、元素几何尺寸 > 0），标注「视觉基线待原厂截图对照」。
//   4) 页面异常只断言 pageerror（控制台 warning 不断言，避免环境差异 flaky）。
//   5) 不做易波动的性能阈值断言；以资源加载完成、networkidle 到达作为结构性性能检查。
import { expect, test, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

// —— 局部 API 小助手（模式照 global-setup.ts 的 api()；不动 helpers/runtime.ts）——
async function api(base: string, cookie: string, csrf: string, path: string, body?: unknown, method?: string): Promise<{ status: number; data: any }> {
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

// —— 迁移后的数据命名（源名 → 带前缀名；断言针对迁移后的数据）——
// A worker restart after an unrelated failure re-runs beforeAll on the same server.
const PREFIX = `ui-redesign-${process.env.TEST_WORKER_INDEX ?? '0'}-`
// ui_redesign_acceptance.seed：连接/3 测点/画面（slug: acceptance-screen）
const ACC_CONN_NAME = PREFIX + '验收仿真连接'
const ACC_POINT_CODES = [PREFIX + 'ACC.01', PREFIX + 'ACC.02', PREFIX + 'ACC.03']
const ACC_POINT_NAMES = [PREFIX + '验收测点 1', PREFIX + '验收测点 2', PREFIX + '验收测点 3']
const ACC_SCREEN_NAME = PREFIX + '验收画面'
const ACC_SCREEN_SLUG = PREFIX + 'acceptance-screen'
// ui_redesign_screenshots 主 seed：连接/6 测点/画面（slug: process-overview）+2 空画面
const SS_CONN_NAME = PREFIX + '本机仿真连接'
const SS_POINT_CODES = [PREFIX + 'SIM.01', PREFIX + 'SIM.02', PREFIX + 'SIM.03', PREFIX + 'SIM.04', PREFIX + 'SIM.05', PREFIX + 'SIM.06']
const SS_POINT_NAMES = [PREFIX + '压力示例', PREFIX + '温度示例', PREFIX + '液位示例', PREFIX + '流量示例', PREFIX + '阀门状态', PREFIX + '电机电流']
const SS_POINT_UNITS = ['kPa', '℃', 'mm', '%', '', 'A']
const SS_SCREEN_NAME = PREFIX + '工艺总览'
const SS_SCREEN_SLUG = PREFIX + 'process-overview'
const SS_EXTRA_SCREENS = [
  { name: PREFIX + '设备区', slug: PREFIX + 'equipment-area' },
  { name: PREFIX + '安全系统', slug: PREFIX + 'safety-system' },
]

// beforeAll 预置出的实体 ID（模块级变量，由各 describe 的 beforeAll 赋值）
let accConnId = ''
let accScreenId = ''
let ssConnId = ''
let ssScreenId = ''

// 与 global-setup.ts 的管理员凭据一致（spec 不得改 global-setup，故在此常量对齐）
const E2E_CRED = { username: 'admin', password: 'synthetic-playwright-e2e' }

// 源脚本的两份场景数据（对象结构保持不变，仅画面/测点标识改名）
const ACC_SCENE = {
  schemaVersion: 1, mode: 'editable', canvas: { width: 800, height: 600, background: '#ffffff' },
  layers: [{ id: 'main' }], assets: [],
  objects: [
    { id: 'a', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 40, 40], geometry: { width: 200, height: 120 }, style: { fill: '#dcebf7' }, bindings: [], actions: [] },
  ],
}
const SS_SCENE = {
  schemaVersion: 1, mode: 'editable',
  canvas: { width: 1280, height: 720, background: '#ffffff' },
  layers: [{ id: 'main', name: '主图层' }], assets: [],
  objects: [
    { id: 'bg', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 0, 0], geometry: { width: 1280, height: 720 }, style: { fill: '#f8fafc' }, bindings: [], actions: [] },
    { id: 'title', type: 'text', layerId: 'main', transform: [1, 0, 0, 1, 60, 40], geometry: { width: 700, height: 40, text: '工艺总览（验收示例）' }, style: { fill: '#1f2d3d', fontSize: 28 }, bindings: [], actions: [] },
    { id: 'tank', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 200, 180], geometry: { width: 180, height: 260 }, style: { fill: '#dcebf7', stroke: '#4a7ba7', strokeWidth: 3 }, bindings: [], actions: [] },
    { id: 'pump', type: 'ellipse', layerId: 'main', transform: [1, 0, 0, 1, 520, 260], geometry: { width: 120, height: 120 }, style: { fill: '#d7efe6', stroke: '#2f8f6b', strokeWidth: 3 }, bindings: [], actions: [] },
    { id: 'pipe', type: 'polyline', layerId: 'main', transform: [1, 0, 0, 1, 380, 300], geometry: { width: 140, height: 10, points: [{ x: 0, y: 0 }, { x: 140, y: 0 }] }, style: { stroke: '#2f8f6b', strokeWidth: 6 }, bindings: [], actions: [] },
    { id: 'note', type: 'text', layerId: 'main', transform: [1, 0, 0, 1, 700, 500], geometry: { width: 480, height: 30, text: '示例画面，仅用于界面验收' }, style: { fill: '#64748b', fontSize: 18 }, bindings: [], actions: [] },
  ],
}

// —— 测试内小助手 ——
function watchPageErrors(page: Page): string[] {
  const errors: string[] = []
  page.on('pageerror', exc => errors.push('pageerror:' + String(exc)))
  return errors
}

/** 注入 global-setup 签发的 session cookie，等价于源脚本里"已登录的浏览器上下文"。 */
async function useSession(page: Page) {
  const runtime = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
  return runtime
}

/** 带会话打开管理端 hash 路由并等待外壳渲染（setup 步骤，不是断言）。 */
async function gotoAdmin(page: Page, hash: string) {
  const runtime = await useSession(page)
  await page.goto(runtime.baseURL + hash, { waitUntil: 'networkidle', timeout: 30_000 })
  await page.locator('.app-shell').waitFor({ state: 'visible', timeout: 15_000 })
  return runtime
}

/** 打开连接管理并选中预置连接（对应源脚本的 tree-row 点击序列）。 */
async function openAccConnectionDetail(page: Page) {
  const runtime = await gotoAdmin(page, '/#/connections')
  await page.click(`.pane-tree button.tree-row:has-text("${ACC_CONN_NAME}")`)
  await page.waitForTimeout(500)
  return runtime
}

/** 查询精确标识，而非假定测试创建的画面仍在第一页。 */
async function openAccEditor(page: Page) {
  await gotoAdmin(page, '/#/screens')
  await page.getByRole('searchbox', {name:'搜索画面名称或标识'}).fill(ACC_SCREEN_SLUG)
  const card = page.getByRole('article').filter({hasText:ACC_SCREEN_SLUG})
  await expect(card).toHaveCount(1)
  await expect(card).toContainText(ACC_SCREEN_NAME)
  await card.getByRole('button',{name:'编辑草稿',exact:true}).click()
  await page.waitForURL('**/#/screens/*/edit', { timeout: 15_000 })
  await expect(page.locator('.scene-editor')).toBeVisible()
}

/** 禁用自动保存，明确构造离开保护所需的未保存态。 */
async function openAccEditorDirty(page: Page) {
  await openAccEditor(page)
  await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
  await page.locator('.editor-tools').getByRole('button',{name:'矩形',exact:true}).click()
  await page.locator('.placement-overlay').click()
  await expect(page.locator('.toolbar .editor-state')).toHaveText('未保存 · 有已发布快照')
}

/** 发布画面（draft → publish），与两个源脚本的 seed 内联流程一致。 */
async function createPublishedScreen(base: string, cookie: string, csrf: string, name: string, slug: string, scene: unknown): Promise<string> {
  const created = await api(base, cookie, csrf, '/screens', { name, slug, mode: 'editable' })
  if (created.status !== 200 && created.status !== 201) throw new Error(`创建画面失败: ${created.status}`)
  const screenId: string = created.data.id
  const version: number = created.data.version
  const draft = await api(base, cookie, csrf, `/screens/${screenId}/draft`, { expectedVersion: version, scene }, 'PUT')
  if (draft.status !== 200 && draft.status !== 201) throw new Error(`保存草稿失败: ${draft.status}`)
  const publish = await api(base, cookie, csrf, `/screens/${screenId}/publish`, { expectedVersion: version + 1, confirmWarnings: true })
  if (publish.status !== 200 && publish.status !== 201) throw new Error(`发布失败: ${publish.status}`)
  return screenId
}

test.describe('ui redesign acceptance', () => {
  // 源：ui_redesign_acceptance.seed（连接+3 测点+启动连接+已发布画面）
  test.beforeAll(async () => {
    const runtime = loadRuntime()
    const cookie = `session=${runtime.session}`
    const base = runtime.baseURL
    const csrf = runtime.csrf
    const conn = await api(base, cookie, csrf, '/connections', { name: ACC_CONN_NAME, description: PREFIX + 'acceptance', protocol: 'simulator', options: {} })
    if (conn.status !== 200 && conn.status !== 201) throw new Error(`创建连接失败: ${conn.status}`)
    accConnId = conn.data.id
    for (let idx = 0; idx < ACC_POINT_CODES.length; idx++) {
      const point = await api(base, cookie, csrf, '/points', {
        connectionId: accConnId, code: ACC_POINT_CODES[idx], name: ACC_POINT_NAMES[idx],
        unit: 'kPa', type: 'float64', scanMs: 1000, historyMode: 'interval', historyMs: 10000,
        source: { kind: 'constant', value: 1.0 },
      })
      if (point.status !== 200 && point.status !== 201) throw new Error(`创建测点失败: ${point.status}`)
    }
    await api(base, cookie, csrf, `/connections/${accConnId}/start`, {})
    accScreenId = await createPublishedScreen(base, cookie, csrf, ACC_SCREEN_NAME, ACC_SCREEN_SLUG, ACC_SCENE)
  })

  test('login', async ({ page }) => {
    const errors = watchPageErrors(page)
    const runtime = loadRuntime()
    await page.goto(runtime.baseURL, { waitUntil: 'networkidle', timeout: 30_000 })
    await page.fill('input[autocomplete="username"]', E2E_CRED.username)
    await page.fill('input[type="password"]', E2E_CRED.password)
    await page.click('button.primary')
    await expect(page.locator('.app-shell'), '登录后应渲染应用外壳').toBeVisible({ timeout: 15_000 })
    await expect(errors.join(''), '登录流程不应有页面异常').toBe('')
  })

  test('primary-nav', async ({ page }) => {
    const errors = watchPageErrors(page)
    await gotoAdmin(page, '/#/overview')
    await page.click('.nav-primary-item:has-text("物联网")')
    await expect(page).toHaveURL(/#\/connections$/)
    await expect(page.locator('.nav-secondary')).toContainText('设备接入')
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('breadcrumb', async ({ page }) => {
    const errors = watchPageErrors(page)
    await gotoAdmin(page, '/#/overview')
    await page.click('.nav-primary-item:has-text("物联网")')
    await expect(page.locator('.app-crumb')).toContainText(/设备互联\s*\/\s*设备接入/)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('no-horizontal-overflow', async ({ page }) => {
    const errors = watchPageErrors(page)
    await gotoAdmin(page, '/#/connections')
    await expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1), '页面不应出现横向溢出').toBe(true)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  // 源脚本在 1280x720 视口同样执行 no-horizontal-overflow；宽度相关断言保留双分辨率。
  test.describe('no-horizontal-overflow at 1280x720', () => {
    test.use({ viewport: { width: 1280, height: 720 } })
    test('no-horizontal-overflow (1280x720)', async ({ page }) => {
      const errors = watchPageErrors(page)
      await gotoAdmin(page, '/#/connections')
      await expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1), '页面不应出现横向溢出').toBe(true)
      await expect(errors.join(''), '不应有页面异常').toBe('')
    })
  })

  test('detail-url', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccConnectionDetail(page)
    await expect(page.url(), '选中连接后 URL 应含连接深链接').toContain('#/connections/' + accConnId)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('detail-tabs', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccConnectionDetail(page)
    await expect(await page.locator('.tabs button:has-text("点位")').count(), '详情页应有点位页签').toBe(1)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('refresh-restores-detail', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccConnectionDetail(page)
    await page.reload({ waitUntil: 'networkidle' })
    await page.waitForTimeout(500)
    await expect(await page.locator('body').innerText(), '刷新后应恢复连接详情').toContain(ACC_CONN_NAME)
    await expect(await page.locator('.tabs button:has-text("实时数据")').count(), '刷新后应保留详情页签').toBe(1)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('detail-points-tab', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccConnectionDetail(page)
    await page.click('.tabs button:has-text("点位")')
    await page.waitForTimeout(300)
    // 源断言为 body 含 'ACC.01'；测点 code 全局唯一，迁移后为带前缀 code。
    await expect(await page.locator('body').innerText(), '点位页签应列出预置测点编码').toContain(ACC_POINT_CODES[0])
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('browser-back', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccConnectionDetail(page)
    await page.reload({ waitUntil: 'networkidle' })
    await page.waitForTimeout(500)
    await page.click('.tabs button:has-text("点位")')
    await page.waitForTimeout(300)
    await page.goBack()
    await page.waitForTimeout(400)
    await expect(page.url(), '浏览器后退应回到连接列表').toContain('#/connections')
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('direct-settings', async ({ page }) => {
    const errors = watchPageErrors(page)
    await gotoAdmin(page, '/#/settings/backup')
    await page.waitForTimeout(400)
    await expect(await page.locator('.nav-secondary').innerText(), '二级菜单应含备份恢复').toContain('备份恢复')
    await expect(await page.locator('.app-crumb').innerText(), '面包屑应含备份恢复').toContain('备份恢复')
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('refresh-keeps-route', async ({ page }) => {
    const errors = watchPageErrors(page)
    await gotoAdmin(page, '/#/settings/backup')
    await page.reload({ waitUntil: 'networkidle' })
    await page.waitForTimeout(300)
    await expect(page.url().endsWith('#/settings/backup'), '刷新后应保持二级路由').toBe(true)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('keyboard-nav', async ({ page }) => {
    const errors = watchPageErrors(page)
    await gotoAdmin(page, '/#/overview')
    await page.locator('.nav-primary-item:has-text("物联网")').press('Enter')
    await page.getByRole('button',{name:'数据管理',exact:true}).press('Enter')
    await page.locator('.nav-secondary').getByRole('link',{name:'数据监测'}).press('Enter')
    await expect(page).toHaveURL(/#\/realtime$/)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('editor-route', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccEditor(page)
    await expect(page.url(), '编辑草稿应进入独立编辑路由').toContain('#/screens/' + accScreenId + '/edit')
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('editor-topbar', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccEditorDirty(page)
    await expect(page.getByRole('link',{name:'返回画面管理'}), '编辑器应有返回画面管理入口').toBeVisible()
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('editor-canvas', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccEditorDirty(page)
    await expect(await page.locator('.scene-editor').count(), '编辑器应渲染场景编辑器').toBe(1)
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('editor-dirty', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccEditorDirty(page)
    await expect(page.locator('.toolbar').first(), '添加图元后应进入未保存态').toContainText('未保存')
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('unsaved-guard-dismiss', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccEditorDirty(page)
    let dialogSeen = 0
    page.once('dialog', dialog => { dialogSeen++; void dialog.dismiss() })
    await page.getByRole('link',{name:'返回画面管理'}).click()
    await page.waitForTimeout(400)
    await expect(dialogSeen, '离开编辑器应弹出未保存确认框').toBe(1)
    await expect(page.url(), '确认框取消后应停留在编辑器').toContain('/edit')
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('unsaved-guard-accept', async ({ page }) => {
    const errors = watchPageErrors(page)
    await openAccEditorDirty(page)
    let dialogSeen = 0
    page.once('dialog', dialog => { dialogSeen++; void dialog.accept() })
    await page.getByRole('link',{name:'返回画面管理'}).click()
    await page.waitForURL('**/#/screens')
    await expect(dialogSeen, '离开编辑器应弹出未保存确认框').toBe(1)
    expect(new URL(page.url()).hash, '确认框接受后应返回画面管理').toBe('#/screens')
    await expect(errors.join(''), '不应有页面异常').toBe('')
  })

  test('runtime-renders', async ({ page }) => {
    const errors = watchPageErrors(page)
    const runtime = await useSession(page)
    await page.goto(runtime.baseURL + '/view/' + ACC_SCREEN_SLUG, { waitUntil: 'networkidle', timeout: 30_000 })
    await page.waitForTimeout(800)
    await expect(await page.locator('.app-shell').count(), '运行态不应渲染管理端外壳').toBe(0)
    await expect(await page.locator('.scene-editor').count(), '运行态不应渲染组态编辑器').toBe(0)
    await expect(page.locator('main.runtime > header, .viewer-tools, .viewer-note, main.runtime > footer'), '运行态不保留隐藏的管理外壳 DOM').toHaveCount(0)
    await expect(page.getByRole('img', { name: '组态画面', exact: true }).locator('canvas').first()).toBeVisible()
    // 视觉基线待原厂截图对照：以画布不变量替代源脚本的运行态截图。
    const canvasData = await page.evaluate(() => Math.max(0, ...Array.from(document.querySelectorAll('canvas')).map((c: HTMLCanvasElement) => c.toDataURL().length)))
    await expect(canvasData, '运行态画布像素数据不应为空').toBeGreaterThan(1000)
    await expect(errors.join(''), '运行态不应有页面异常').toBe('')
  })

  test('runtime-readonly', async ({ page }) => {
    const errors = watchPageErrors(page)
    const runtime = await useSession(page)
    await page.goto(runtime.baseURL + '/view/' + ACC_SCREEN_SLUG, { waitUntil: 'networkidle', timeout: 30_000 })
    await page.waitForTimeout(800)
    await expect(await page.locator('button:has-text("保存草稿")').count(), '运行态不应出现保存草稿入口').toBe(0)
    await expect(errors.join(''), '运行态不应有页面异常').toBe('')
  })
})

// —— ui_redesign_screenshots 的页面契约 ——
// 源脚本对 PAGES × {1440x900,1280x720} 记录 hasAppShell/hasErrorAlert/textChars，
// 失败条件为 hasAppShell != expectShell 或存在 .alert.error；用例名沿用源报告键
// "<宽>x<高>-<页面名>"（如 1440x900-overview），便于逐条追溯。
// 截图落盘与像素基线不迁移：以 DOM/画布不变量替代 —— 视觉基线待原厂截图对照。
interface MatrixPage {
  name: string
  route: string // %s 依次替换为 connId / screenId / slug
  expectShell: boolean
  expectCanvas: boolean // 源截图页：以画布像素数据不变量替代视觉基线
}

const MATRIX_PAGES: MatrixPage[] = [
  { name: 'overview', route: '/#/overview', expectShell: true, expectCanvas: false },
  { name: 'connections', route: '/#/connections', expectShell: true, expectCanvas: false },
  { name: 'connection-detail', route: '/#/connections/%s', expectShell: true, expectCanvas: false },
  { name: 'points', route: '/#/points', expectShell: true, expectCanvas: false },
  { name: 'point-import', route: '/#/points/import', expectShell: true, expectCanvas: false },
  { name: 'realtime', route: '/#/realtime', expectShell: true, expectCanvas: false },
  { name: 'history', route: '/#/history', expectShell: true, expectCanvas: false },
  { name: 'screens', route: '/#/screens', expectShell: true, expectCanvas: false },
  { name: 'imports', route: '/#/imports', expectShell: true, expectCanvas: false },
  { name: 'screen-versions', route: '/#/screens/versions', expectShell: true, expectCanvas: false },
  { name: 'screen-versions-detail', route: '/#/screens/%s/versions', expectShell: true, expectCanvas: false },
  { name: 'screen-edit', route: '/#/screens/%s/edit', expectShell: false, expectCanvas: true },
  { name: 'runtime', route: '/view/%s', expectShell: false, expectCanvas: true },
  { name: 'settings-general', route: '/#/settings/general', expectShell: true, expectCanvas: false },
  { name: 'settings-historian', route: '/#/settings/historian', expectShell: true, expectCanvas: false },
  { name: 'settings-limits', route: '/#/settings/limits', expectShell: true, expectCanvas: false },
  { name: 'settings-status', route: '/#/settings/status', expectShell: true, expectCanvas: false },
  { name: 'settings-logs', route: '/#/settings/logs', expectShell: true, expectCanvas: false },
  { name: 'settings-backup', route: '/#/settings/backup', expectShell: true, expectCanvas: false },
  { name: 'settings-security', route: '/#/settings/security', expectShell: true, expectCanvas: false },
]

test.describe('ui redesign screenshots', () => {
  // 源：ui_redesign_screenshots 的 seed（连接+6 测点+启动+已发布画面+2 个空画面）
  test.beforeAll(async () => {
    const runtime = loadRuntime()
    const cookie = `session=${runtime.session}`
    const base = runtime.baseURL
    const csrf = runtime.csrf
    const conn = await api(base, cookie, csrf, '/connections', { name: SS_CONN_NAME, description: PREFIX + '验收用仿真连接', protocol: 'simulator', options: {} })
    if (conn.status !== 200 && conn.status !== 201) throw new Error(`创建连接失败: ${conn.status}`)
    ssConnId = conn.data.id
    for (let idx = 0; idx < SS_POINT_CODES.length; idx++) {
      const point = await api(base, cookie, csrf, '/points', {
        connectionId: ssConnId, code: SS_POINT_CODES[idx], name: SS_POINT_NAMES[idx],
        unit: SS_POINT_UNITS[idx], type: 'float64', scanMs: 1000, historyMode: 'interval', historyMs: 10000,
        source: { kind: 'constant', value: 1.0 },
      })
      if (point.status !== 200 && point.status !== 201) throw new Error(`创建测点失败: ${point.status}`)
    }
    await api(base, cookie, csrf, `/connections/${ssConnId}/start`, {})
    ssScreenId = await createPublishedScreen(base, cookie, csrf, SS_SCREEN_NAME, SS_SCREEN_SLUG, SS_SCENE)
    for (const extra of SS_EXTRA_SCREENS) {
      const created = await api(base, cookie, csrf, '/screens', { name: extra.name, slug: extra.slug, mode: 'editable' })
      if (created.status !== 200 && created.status !== 201) throw new Error(`创建画面失败: ${created.status}`)
    }
  })

  for (const size of [{ width: 1440, height: 900 }, { width: 1280, height: 720 }]) {
    const key = `${size.width}x${size.height}`
    test.describe(key, () => {
      test.use({ viewport: { width: size.width, height: size.height } })

      for (const spec of MATRIX_PAGES) {
        test(`${key}-${spec.name}`, async ({ page }) => {
          const errors = watchPageErrors(page)
          const runtime = await useSession(page)
          const target = spec.route.includes('/view/') ? SS_SCREEN_SLUG
            : spec.name === 'connection-detail' ? ssConnId : ssScreenId
          const url = runtime.baseURL + (spec.route.includes('%s') ? spec.route.replace('%s', target) : spec.route)
          // 结构性性能检查：资源加载完成并到达 networkidle（不做波动阈值断言）。
          await page.goto(url, { waitUntil: 'networkidle', timeout: 30_000 })
          await page.waitForTimeout(500)
          const info = await page.evaluate(() => {
            const anchor = document.querySelector('.app-shell') ?? document.querySelector('.scene-editor') ?? document.querySelector('.viewer') ?? document.body
            const rect = anchor.getBoundingClientRect()
            return {
              hasAppShell: document.querySelectorAll('.app-shell').length > 0,
              hasErrorAlert: document.querySelectorAll('.alert.error').length > 0,
              textChars: document.body.innerText.length,
              geomArea: rect.width * rect.height,
              canvasData: Math.max(0, ...Array.from(document.querySelectorAll('canvas')).map((c: HTMLCanvasElement) => c.toDataURL().length)),
            }
          })
          await expect(info.hasAppShell, `${key}-${spec.name} 外壳可见性应与预期一致`).toBe(spec.expectShell)
          await expect(info.hasErrorAlert, `${key}-${spec.name} 不应出现错误横幅`).toBe(false)
          if (spec.name !== 'runtime') {
            await expect(info.textChars, `${key}-${spec.name} 页面应有内容`).toBeGreaterThan(20)
          } else {
            // A canvas-only published view need not contain DOM text. Its
            // rendered pixels and authorized version are the content contract.
            await expect(page.locator('.runtime')).toHaveAttribute('data-version', /^[0-9a-f]{32}$/)
            await expect(page.locator('main.runtime > header, .viewer-tools, .viewer-note, main.runtime > footer')).toHaveCount(0)
          }
          // 视觉基线待原厂截图对照：以下 DOM/画布不变量替代源脚本的逐页截图与像素基线。
          await expect(info.geomArea, `${key}-${spec.name} 主元素几何尺寸应大于 0`).toBeGreaterThan(0)
          if (spec.expectCanvas) {
            await page.locator('canvas').first().waitFor({ state: 'visible', timeout: 10_000 })
            const canvasData = await page.evaluate(() => Math.max(0, ...Array.from(document.querySelectorAll('canvas')).map((c: HTMLCanvasElement) => c.toDataURL().length)))
            await expect(canvasData, `${key}-${spec.name} 画布像素数据不应为空`).toBeGreaterThan(1000)
          }
          await expect(errors.join(''), `${key}-${spec.name} 不应有页面异常`).toBe('')
        })
      }
    })
  }
})
