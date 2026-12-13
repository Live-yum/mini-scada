// 全页爬取结构断言迁移自 scripts/browser_page_crawl_accept.py：
// seed/login 契约 + 遍历源脚本路由清单，断言标题/期望文案/主按钮/无错误横幅/无 pageerror。
// 名称/slug 前缀 crawl-。不迁截图落盘、console warning、像素与请求失败观测。
import { expect, test, type Page } from '@playwright/test'
import { loadRuntime, type E2ERuntime } from '../helpers/runtime'

const CONN_NAME = 'crawl-巡检仿真连接'
const SCREEN_EMPTY = { name: 'crawl-巡检空画面', slug: 'crawl-empty' }
const SCREEN_SIMPLE = { name: 'crawl-巡检简单画面', slug: 'crawl-simple' }

interface CrawlSeed {
  connection: { id: string; name: string }
  points: Array<{ id: string; code: string; name: string }>
  emptyScreen: { id: string; name: string; slug: string; version: number }
  simpleScreen: {
    id: string; name: string; slug: string; version: number
    publishedVersionId: string; objects: number
  }
}

interface PageItem {
  id: string
  group: string
  name: string
  path: string
  kind?: string
  tab?: string
  ready_sel: string
  title_sel?: string
  title_expect?: string
  /** 标题按前缀匹配（v3 起编辑器标题为「编辑画面：<画面名>」）。 */
  title_prefix?: boolean
  expect_texts: string[]
  expect_buttons: string[]
  settle_ms: number
  notes?: string[]
}

let runtime: E2ERuntime
let seed: CrawlSeed

async function api(
  path: string,
  body?: unknown,
  method?: string,
): Promise<{ status: number; data: any }> {
  const response = await fetch(runtime.baseURL + '/api/v1' + path, {
    method: method ?? (body === undefined ? 'GET' : 'POST'),
    headers: {
      Origin: runtime.baseURL,
      Cookie: `session=${runtime.session}`,
      ...(body !== undefined
        ? { 'Content-Type': 'application/json', 'X-CSRF-Token': runtime.csrf }
        : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  let payload: any = {}
  try {
    payload = await response.json()
  } catch {
    /* 空响应 */
  }
  return { status: response.status, data: payload.data ?? payload }
}

async function apiMust(path: string, body?: unknown, method?: string): Promise<any> {
  const result = await api(path, body, method)
  if (result.status >= 400) {
    throw new Error(`${method ?? (body === undefined ? 'GET' : 'POST')} ${path} 失败: ${result.status}`)
  }
  return result.data
}

// ensureConnection/ensurePoint 幂等创建：worker 重启导致 beforeAll 重跑时
// 409 不再冒泡为失败，而是复用同名/同 code 的既有记录。
async function ensureConnection(name: string, description: string): Promise<any> {
  const result = await api('/connections', { name, description, protocol: 'simulator', options: {} })
  if (result.status < 400) return result.data
  const list = await api('/connections?pageSize=100')
  const found = ((list.data as any)?.items ?? []).find((c: any) => c.name === name)
  if (!found) throw new Error(`创建连接 ${name} 失败且未找到既有连接: ${result.status}`)
  return found
}

async function ensurePoint(connectionId: string, code: string, name: string, type: string, source: unknown, deviceLabel?: string): Promise<any> {
  const body: any = { connectionId, code, name, unit: 'kPa', type, scanMs: 1000, historyMode: 'off', historyMs: 1000, source }
  if (deviceLabel) body.deviceLabel = deviceLabel
  const result = await api('/points', body)
  if (result.status < 400) return result.data
  const list = await api(`/points?pageSize=20&q=${encodeURIComponent(code)}`)
  const found = ((list.data as any)?.items ?? []).find((p: any) => p.code === code)
  if (!found) throw new Error(`创建测点 ${code} 失败且未找到既有测点: ${result.status}`)
  return found
}


async function ensureScreen(payload: { name: string; slug: string; mode: string }): Promise<any> {
  const result = await api('/screens', payload)
  if (result.status < 400) return result.data
  const list = await api('/screens?pageSize=100')
  const found = ((list.data as any)?.items ?? []).find((s: any) => s.slug === payload.slug)
  if (!found) throw new Error(`创建画面 ${payload.name} 失败且未找到既有画面: ${result.status}`)
  return found
}
function buildSimpleScene(pointId: string) {
  return {
    schemaVersion: 1,
    mode: 'editable',
    canvas: { width: 1280, height: 720, background: '#ffffff' },
    layers: [{ id: 'main', name: '主图层' }],
    assets: [],
    objects: [
      {
        id: 'bg', type: 'rect', layerId: 'main', z: 0,
        transform: [1, 0, 0, 1, 0, 0], geometry: { width: 1280, height: 720 },
        style: { fill: '#f8fafc' }, bindings: [], actions: [],
      },
      {
        id: 'box', type: 'rect', layerId: 'main', z: 1,
        transform: [1, 0, 0, 1, 120, 140], geometry: { width: 320, height: 180 },
        style: { fill: '#d9eafa', stroke: '#476b86', strokeWidth: 2 }, bindings: [], actions: [],
      },
      {
        id: 'label', type: 'text', layerId: 'main', z: 2,
        transform: [1, 0, 0, 1, 120, 380], geometry: { width: 520, height: 40, text: '巡检简单画面' },
        style: { fill: '#172b3a', fontSize: 26 },
        bindings: [{ property: 'text', op: 'identity', pointIds: [pointId] }], actions: [],
      },
      {
        id: 'dot', type: 'ellipse', layerId: 'main', z: 3,
        transform: [1, 0, 0, 1, 760, 220], geometry: { width: 140, height: 140 },
        style: { fill: '#e8f4ea', stroke: '#2f8f6b', strokeWidth: 2 }, bindings: [], actions: [],
      },
    ],
  }
}

function pageItems(): PageItem[] {
  // path 中的 {{connId}}/{{simpleId}}/{{emptyId}} 在用例内解析，避免收集期依赖 seed
  const items: PageItem[] = [
    {
      id: 'overview', group: '总览', name: '运行概览', path: '/#/overview',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '运行概览',
      expect_texts: ['采集连接', '测点总数', '历史数据库', '待补传历史', '快捷入口'],
      expect_buttons: ['刷新'], settle_ms: 700,
    },
    {
      id: 'connections', group: '连接', name: '连接列表', path: '/#/connections',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '连接管理',
      expect_texts: ['全部连接', '通道列表', '请选择一个通道'], expect_buttons: ['刷新', '新建连接'],
      settle_ms: 700,
    },
    {
      id: 'connection-detail', group: '连接', name: '连接详情（基本信息 tab）',
      path: '/#/connections/{{connId}}', ready_sel: '.pane-main .panel-head h2',
      title_sel: '.pane-main .panel-head h2', title_expect: CONN_NAME,
      expect_texts: ['基本信息', '点位', '实时数据', '实时日志', '状态记录', '连接 ID'],
      expect_buttons: ['测试', '编辑', '复制', '删除'], settle_ms: 900,
    },
    {
      id: 'points', group: '测点', name: '测点管理', path: '/#/points',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '测点管理',
      expect_texts: ['点表导入', '批量启用', '批量停用'], expect_buttons: ['搜索', '新增测点'],
      settle_ms: 700,
    },
    {
      id: 'points-import', group: '测点', name: '点表导入', path: '/#/points/import',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '点表导入',
      expect_texts: ['测点导入', '导入说明', '选择文件', '预览与逐行诊断'], expect_buttons: [],
      settle_ms: 700,
    },
    {
      id: 'realtime', group: '监测', name: '实时数据', path: '/#/realtime',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '实时数据',
      expect_texts: ['质量', '更新时间', '最后有效时间'], expect_buttons: ['刷新'],
      settle_ms: 900,
    },
    {
      id: 'history', group: '监测', name: '历史趋势', path: '/#/history',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '历史趋势',
      expect_texts: ['趋势组', '请在左侧选择趋势组'], expect_buttons: ['临时查询'],
      settle_ms: 900,
    },
    {
      id: 'devices', group: '数据接入', name: '设备视图', path: '/#/devices',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '设备视图',
      expect_texts: ['设备视图', '设备标签说明'], expect_buttons: ['刷新'], settle_ms: 700,
    },
    {
      id: 'screens', group: '组态', name: '画面管理', path: '/#/screens',
      ready_sel: '.app-shell', title_sel: 'h1', title_expect: '画面管理',
      expect_texts: ['画面目录', '全部画面', '新建图纸'], expect_buttons: ['新建图纸'],
      notes: ['画面目录的“管理文件夹”为默认折叠区，内部控件不计入可见文案断言。v3 起主标题为 visually-hidden h1，不在 .page-head 内。'],
      settle_ms: 900,
    },
    {
      id: 'versions-index', group: '组态', name: '版本与发布（索引）', path: '/#/screens/versions',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '版本与发布',
      expect_texts: ['选择画面', SCREEN_SIMPLE.name], expect_buttons: [],
      settle_ms: 900,
    },
    {
      id: 'versions-detail', group: '组态', name: '版本与发布（单画面）',
      path: '/#/screens/{{simpleId}}/versions',
      ready_sel: '.app-shell', title_sel: '.app-main h2',
      title_expect: '版本与发布：' + SCREEN_SIMPLE.name,
      expect_texts: ['只读分享令牌', '返回画面管理'], expect_buttons: ['发布草稿', '取消发布'],
      notes: ['选择画面后本页主标题为 h2“版本与发布：<画面名>”。'],
      settle_ms: 900,
    },
    {
      id: 'imports', group: '组态', name: '导入任务', path: '/#/imports',
      ready_sel: '.app-shell', title_sel: '.page-head h1', title_expect: '导入任务',
      expect_texts: ['导入预览', '选择文件', '准备导入'], expect_buttons: [],
      settle_ms: 700,
    },
    {
      id: 'editor-empty', group: '编辑器', name: '编辑器（空画面/无草稿）',
      path: '/#/screens/{{emptyId}}/edit', ready_sel: '.scene-editor',
      title_sel: 'h1', title_expect: '编辑画面：' + SCREEN_EMPTY.name, title_prefix: true,
      expect_texts: ['无草稿', '保存草稿', '发布草稿'], expect_buttons: ['保存草稿', '发布草稿'],
      settle_ms: 1200,
    },
    {
      id: 'editor-simple', group: '编辑器', name: '编辑器（简单草稿画面）',
      path: '/#/screens/{{simpleId}}/edit', ready_sel: '.scene-editor',
      title_sel: 'h1', title_expect: '编辑画面：' + SCREEN_SIMPLE.name, title_prefix: true,
      expect_texts: ['有草稿', '已发布', '保存草稿', '发布草稿'],
      expect_buttons: ['保存草稿', '发布草稿'], settle_ms: 1200,
    },
  ]
  const settings: Array<[string, string, string, string[]]> = [
    ['general', '基础设置', '保存时区', ['时区', '允许配置的范围']],
    ['historian', '历史数据库', '刷新状态', ['当前连接与健康状态', '历史保留策略']],
    ['limits', '采集与导入限制', '保存导入限制', ['导入上限', '有效值与生效方式', '采集限制']],
    ['status', '运行状态', '刷新状态', ['系统运行状态', '资源与原件回收（GC）']],
    ['logs', '日志', '刷新', ['管理操作记录']],
    ['backup', '备份恢复', '创建完整备份', ['在线备份任务', '能力范围与限制']],
    ['security', '管理员安全', '修改密码', ['修改管理员密码', '会话与账号说明']],
  ]
  for (const [section, title, button, extra] of settings) {
    items.push({
      id: 'settings-' + section, group: '设置', name: title,
      path: '/#/settings/' + section, ready_sel: '.app-shell',
      title_sel: '.page-head h1', title_expect: title,
      expect_texts: [title, ...extra], expect_buttons: [button], settle_ms: 900,
    })
  }
  items.push({
    id: 'runtime-score', group: '运行态', name: '运行态已发布画面',
    path: '/view/' + SCREEN_SIMPLE.slug, kind: 'runtime', ready_sel: '.runtime-scene .canvas canvas',
    title_sel: '', title_expect: '',
    expect_texts: [],
    expect_buttons: [], settle_ms: 1500,
    notes: ['成功运行态只有组态画面；设计者标题由画布绘制，不要求平台 DOM 标题或工具条。'],
  })
  const tabItems: Array<[string, string, string, string[], string[]]> = [
    ['connection-tab-points', '连接详情（点位 tab）', '点位', ['代码', '名称', '类型', '状态'], ['搜索']],
    ['connection-tab-realtime', '连接详情（实时数据 tab）', '实时数据', ['代码', '值', '质量', '接收时间', '最后有效时间'], ['搜索']],
    ['connection-tab-logs', '连接详情（实时日志 tab）', '实时日志', ['时间', '状态', '说明'], []],
    ['connection-tab-status', '连接详情（状态记录 tab）', '状态记录', ['当前运行状态', '点位数量', '最近状态变化'], []],
  ]
  for (const [tid, tname, tab, texts, buttons] of tabItems) {
    items.push({
      id: tid, group: '连接', name: tname, kind: 'conn-tab', tab,
      path: '/#/connections/{{connId}}', ready_sel: '.pane-main .panel-head h2',
      title_sel: '', title_expect: '',
      expect_texts: texts, expect_buttons: buttons, settle_ms: 800,
    })
  }
  return items
}

function resolvePath(path: string): string {
  return path
    .replace('{{connId}}', seed.connection.id)
    .replace('{{simpleId}}', seed.simpleScreen.id)
    .replace('{{emptyId}}', seed.emptyScreen.id)
}

async function applySession(page: Page) {
  await page.context().addCookies([
    { name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' },
  ])
}

async function waitTexts(page: Page, texts: string[], timeout = 15_000): Promise<boolean> {
  if (!texts.length) return true
  try {
    await page.waitForFunction(
      (ts: string[]) => {
        const body = (document.body && document.body.innerText) || ''
        return ts.every((t: string) => body.includes(t))
      },
      texts,
      { timeout },
    )
    return true
  } catch {
    return false
  }
}

async function missingTexts(page: Page, texts: string[]): Promise<string[]> {
  if (!texts.length) return []
  try {
    return await page.evaluate((ts: string[]) => {
      const body = (document.body && document.body.innerText) || ''
      return ts.filter((t: string) => !body.includes(t))
    }, texts)
  } catch {
    return [...texts]
  }
}

async function captureState(page: Page): Promise<any> {
  return page.evaluate(() => {
    const de = document.documentElement
    const main = document.querySelector('.app-main') || document.querySelector('main.runtime') || document.body
    const uniq = (arr: string[]) => [...new Set(arr.map((s: string) => (s || '').replace(/\s+/g, ' ').trim()).filter(Boolean))]
    const textOf = (el: Element | null) => (el ? ((el as HTMLElement).innerText || '').toString() : '')
    const visible = (el: Element) => {
      const r = el.getBoundingClientRect()
      const st = getComputedStyle(el)
      return r.width > 0 && r.height > 0 && st.visibility !== 'hidden' && st.display !== 'none'
    }
    const pick = (s: string) => Array.from(main.querySelectorAll(s)).filter(visible)
    const buttons = uniq(pick('button, a.link-button, a.outline.link-button').map(textOf)).slice(0, 200)
    const errorTexts = uniq(pick('.alert.error, [role="alert"]').map(textOf).filter((t: string) => t.length && t.length < 500)).slice(0, 10)
    const noticeTexts = uniq(pick('.alert.warning, .alert.success, .app-banner, .runtime-notices .warning, .scene-diagnostics').map(textOf).filter((t: string) => t.length && t.length < 500)).slice(0, 10)
    const h1s = Array.from(document.querySelectorAll('h1')).filter(visible)
    return {
      h1: textOf(h1s[0] || null).replace(/\s+/g, ' ').trim(),
      headings: uniq(pick('h1, h2, h3').map(textOf)).slice(0, 40),
      buttons,
      errorTexts,
      noticeTexts,
      canvasCount: document.querySelectorAll('canvas').length,
      bodySnippet: textOf(main).replace(/\s+/g, ' ').trim().slice(0, 1500),
      documentOverflowX: Math.max(0, de.scrollWidth - de.clientWidth),
    }
  })
}

async function assertPageStructure(page: Page, item: PageItem, problems: string[]) {
  if (item.ready_sel) {
    await page.waitForSelector(item.ready_sel, { state: 'visible', timeout: 25_000 })
  }
  const allTexts = [...new Set([...(item.title_expect ? [item.title_expect] : []), ...item.expect_texts])]
  await waitTexts(page, allTexts, 15_000)
  await page.waitForTimeout(item.settle_ms)

  const state = await captureState(page)
  let titleActual = ''
  if (item.title_sel) {
    try {
      titleActual = (await page.locator(item.title_sel).first().innerText()).trim()
    } catch {
      titleActual = ''
    }
  } else {
    titleActual = (state.h1 || '').trim()
  }
  if (item.title_expect) {
    const titleOk = item.title_sel
      ? (item.title_prefix ? titleActual.startsWith(item.title_expect) : titleActual === item.title_expect)
      : `${state.bodySnippet} ${state.headings.join(' ')}`.includes(item.title_expect)
    if (!titleOk) {
      problems.push(`TITLE expected=${item.title_expect}${item.title_prefix ? '（前缀）' : ''} actual=${titleActual || '<缺失>'}`)
    }
  }
  const missing = await missingTexts(page, item.expect_texts)
  if (missing.length) {
    problems.push('TEXT_MISSING 缺少: ' + missing.join('、'))
  }
  const missingButtons = item.expect_buttons.filter(
    (b: string) => !state.buttons.some((x: string) => x.includes(b)),
  )
  if (missingButtons.length) {
    problems.push('BUTTON_MISSING 缺少按钮文案: ' + missingButtons.join('、'))
  }
  if (state.errorTexts.length) {
    problems.push('ALERT_ERROR ' + JSON.stringify(state.errorTexts.slice(0, 5)))
  }
  if (state.documentOverflowX > 1) {
    problems.push(`OVERFLOW_X overflowX=${state.documentOverflowX}px`)
  }
  if (item.kind === 'runtime') {
    const runtimeDOM = await page.evaluate(() => ({
      shell: document.querySelectorAll('main.runtime > header, .viewer-tools, .viewer-note, main.runtime > footer').length,
      version: document.querySelector('main.runtime')?.getAttribute('data-version') ?? '',
      body: document.body.innerText,
    }))
    if (runtimeDOM.shell !== 0) problems.push(`RUNTIME_SHELL unexpectedNodes=${runtimeDOM.shell}`)
    if (!/^[0-9a-f]{32}$/.test(runtimeDOM.version)) problems.push('RUNTIME_VERSION 缺少已授权发布版本')
    for (const text of ['Mini SCADA', '只读运行画面', '管理控制台', '发布版本']) {
      if (runtimeDOM.body.includes(text)) problems.push('RUNTIME_CHROME ' + text)
    }
    if ((state.canvasCount || 0) < 1) {
      problems.push(`RUNTIME_CANVAS canvasCount=${state.canvasCount}`)
    }
    if (state.noticeTexts.length) {
      problems.push('RUNTIME_WARNING ' + JSON.stringify(state.noticeTexts.slice(0, 5)))
    }
  }
}

async function openConnectionForTab(page: Page, connId: string) {
  await page.goto(runtime.baseURL + '/#/connections/' + connId, { waitUntil: 'load', timeout: 45_000 })
  await page.waitForSelector('.pane-main .panel-head h2', { timeout: 30_000 })
  await page.waitForTimeout(700)
}

test.describe('page crawl', () => {
  test.describe.configure({ timeout: 90_000 })

  test.beforeAll(async () => {
    runtime = loadRuntime()
    const conn = await ensureConnection(CONN_NAME, '全页面巡检合成连接')
    const points: Array<{ id: string; code: string; name: string }> = []
    for (const [code, name, source] of [
      ['CRAWL.CONST', '巡检恒定值', { kind: 'constant', value: 42.5 }],
      ['CRAWL.SINE', '巡检正弦值', { kind: 'sine', offset: 50.0, amplitude: 10.0, periodMs: 3000 }],
      ['CRAWL.BOOL', '巡检开关量', { kind: 'bool', value: true, toggleMs: 0 }],
    ] as const) {
      const item = await ensurePoint(conn.id, code, name, code === 'CRAWL.BOOL' ? 'bool' : 'float64', source, 'crawl-巡检设备-A')
      points.push({ id: item.id, code, name })
    }
    const startStatus = await api(`/connections/${conn.id}/start`, {})
    if (startStatus.status >= 400) throw new Error('启动仿真连接失败: ' + startStatus.status)

    const emptyScreen = await ensureScreen({ name: SCREEN_EMPTY.name, slug: SCREEN_EMPTY.slug, mode: 'editable' })
    let simpleScreen = await ensureScreen({ name: SCREEN_SIMPLE.name, slug: SCREEN_SIMPLE.slug, mode: 'editable' })
    const scene = buildSimpleScene(points[0].id)
    if (!simpleScreen.publishedVersionId) {
      await apiMust(`/screens/${simpleScreen.id}/draft`, {
        expectedVersion: simpleScreen.version, scene,
      }, 'PUT')
      const screens = (await apiMust('/screens')).items as any[]
      const current = screens.find((s: any) => s.id === simpleScreen.id)
      await apiMust(`/screens/${simpleScreen.id}/publish`, {
        expectedVersion: current.version, confirmWarnings: true,
      })
    }
    const screens2 = (await apiMust('/screens')).items as any[]
    const simple = screens2.find((s: any) => s.id === simpleScreen.id)
    const empty = screens2.find((s: any) => s.id === emptyScreen.id)
    if (!simple?.publishedVersionId) throw new Error('发布后简单画面没有 publishedVersionId')
    if (empty?.draftVersionId) throw new Error('空画面不应有草稿')

    seed = {
      connection: { id: conn.id, name: CONN_NAME },
      points,
      emptyScreen: { id: empty.id, name: empty.name, slug: empty.slug, version: empty.version },
      simpleScreen: {
        id: simple.id, name: simple.name, slug: simple.slug, version: simple.version,
        publishedVersionId: simple.publishedVersionId, objects: scene.objects.length,
      },
    }
  })

  // —— 源脚本 seed/login 契约 ——
  test('seed.login 临时库管理员初始化 + API 登录', async () => {
    expect(runtime.session, 'session 就绪').toBeTruthy()
    expect(runtime.csrf, 'csrf 就绪').toBeTruthy()
  })

  test('seed.connection 合成仿真连接与测点', async () => {
    expect(seed.connection.id, '1 连接').toBeTruthy()
    expect(seed.points.length, '3 测点').toBe(3)
  })

  test('seed.screens 空画面/简单画面（含已发布版本）', async () => {
    expect(seed.emptyScreen.id, '空画面').toBeTruthy()
    expect(seed.simpleScreen.publishedVersionId, '简单画面已发布').toBeTruthy()
  })

  test('ui.login 浏览器 UI 登录（管理员）', async ({ page }) => {
    await page.goto(runtime.baseURL, { waitUntil: 'load' })
    await page.waitForSelector('.auth-card form', { timeout: 30_000 })
    await page.fill('input[autocomplete="username"]', 'admin')
    await page.fill('input[type="password"]', 'synthetic-playwright-e2e')
    await page.locator('.auth-card form button').first().click()
    await page.waitForSelector('.app-shell', { state: 'visible', timeout: 30_000 })
    expect(await page.locator('.app-shell').count(), '登录后 .app-shell 可见').toBe(1)
  })

  // —— 全页爬取结构检查（源脚本 page_items 路由清单，单主视口）——
  test.describe('structure', () => {
    for (const item of pageItems()) {
      if (item.kind === 'conn-tab') continue
      test(`page:${item.id} ${item.group} / ${item.name}`, async ({ page }) => {
        await applySession(page)
        const errors: string[] = []
        page.on('pageerror', (exc) => errors.push(String(exc)))
        const problems: string[] = []
        await page.goto(runtime.baseURL + resolvePath(item.path), { waitUntil: 'load', timeout: 45_000 })
        await assertPageStructure(page, item, problems)
        if (errors.length) {
          problems.push('PAGE_ERROR ' + JSON.stringify(errors.slice(0, 5)))
        }
        expect(problems.join(' | '), `${item.id} 结构断言`).toBe('')
      })
    }

    for (const item of pageItems()) {
      if (item.kind !== 'conn-tab') continue
      test(`page:${item.id} ${item.group} / ${item.name}`, async ({ page }) => {
        await applySession(page)
        const errors: string[] = []
        page.on('pageerror', (exc) => errors.push(String(exc)))
        const problems: string[] = []
        await openConnectionForTab(page, seed.connection.id)
        await page.getByRole('tab', { name: item.tab!, exact: true }).first().click()
        await assertPageStructure(page, { ...item, ready_sel: '' }, problems)
        if (errors.length) {
          problems.push('PAGE_ERROR ' + JSON.stringify(errors.slice(0, 5)))
        }
        expect(problems.join(' | '), `${item.id} tab 结构断言`).toBe('')
      })
    }
  })
})
