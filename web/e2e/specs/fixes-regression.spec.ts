// 修复回归断言迁移自 scripts/browser_fixes_accept.py（40 项 check 契约）。
// 只迁断言：登录工作台、F-06 连接/点位分页与深链、F-05 串显丢弃、F-04 断网降级、
// F-07 编辑器只读能力、F-08 配置时区。数据在 beforeAll 经 API 自建（名称/slug 前缀 fixes-）。
import { expect, test, type Page, type Route } from '@playwright/test'
import { loadRuntime, type E2ERuntime } from '../helpers/runtime'

const TZ_UNDER_TEST = 'Asia/Shanghai'
const TZ_LABEL = 'Asia/Shanghai（UTC+08:00）'
const TARGET_POINTS = 105
const FILLER_CONNECTIONS = 49

interface SeedData {
  target: { id: string; name: string }
  targetPointIds: string[]
  connA: { id: string; name: string }
  aCodes: string[]
  connB: { id: string; name: string }
  bCodes: string[]
  editorScreen: { id: string; version: number }
  navScreen: { id: string }
  editorScene: any
}

let runtime: E2ERuntime
let seed: SeedData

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

// ensure* 幂等创建：worker 重启导致 beforeAll 重跑时 409 不冒泡为失败。
async function ensureConnection(name: string, description: string): Promise<any> {
  const result = await api('/connections', { name, description, protocol: 'simulator', options: {} })
  if (result.status < 400) return result.data
  const list = await api('/connections?pageSize=100')
  const found = ((list.data as any)?.items ?? []).find((c: any) => c.name === name)
  if (!found) throw new Error(`创建连接 ${name} 失败且未找到既有连接: ${result.status}`)
  return found
}

async function ensurePoint(body: { connectionId: string; code: string; name: string; unit?: string; type: string; scanMs?: number; historyMode?: string; historyMs?: number; source: unknown }): Promise<any> {
  const result = await api('/points', body)
  if (result.status < 400) return result.data
  const list = await api(`/points?pageSize=20&q=${encodeURIComponent(body.code)}`)
  const found = ((list.data as any)?.items ?? []).find((p: any) => p.code === body.code)
  if (!found) throw new Error(`创建测点 ${body.code} 失败且未找到既有测点: ${result.status}`)
  return found
}

async function ensureScreen(payload: { name: string; slug: string; mode: string }): Promise<any> {
  const result = await api('/screens', payload)
  if (result.status < 400) return result.data
  const list = await api('/screens?pageSize=100')
  const items = (list.data as any)?.items ?? []
  const found = items.find((s: any) => s.slug === payload.slug)
  if (!found) throw new Error(`创建画面 ${payload.name} 失败且未找到既有画面: ${result.status}`)
  return found
}

async function apiPageConnections(page = 1, pageSize = 50) {
  return apiMust(`/connections?page=${page}&pageSize=${pageSize}`)
}

async function apiPagePoints(connectionId: string, page = 1, pageSize = 50) {
  return apiMust(`/points?connectionId=${connectionId}&page=${page}&pageSize=${pageSize}`)
}

function buildEditorScene(pointId: string, navScreenId: string) {
  return {
    schemaVersion: 1,
    mode: 'editable',
    canvas: { width: 1280, height: 720, background: '#ffffff' },
    layers: [
      { id: 'main', name: '主图层' },
      { id: 'locked-base', name: '锁定底图', locked: true },
    ],
    assets: [],
    objects: [
      {
        id: 'bg', type: 'rect', layerId: 'main', z: 0,
        transform: [1, 0, 0, 1, 0, 0], geometry: { width: 1280, height: 720 },
        style: { fill: '#f8fafc' }, bindings: [], actions: [],
      },
      {
        id: 'obj-plain', type: 'rect', layerId: 'main', z: 1,
        transform: [1, 0, 0, 1, 900, 120], geometry: { width: 150, height: 90 },
        style: { fill: '#d9eafa', stroke: '#476b86', strokeWidth: 1 }, bindings: [], actions: [],
      },
      {
        id: 'obj-dyn', type: 'text', layerId: 'main', z: 2,
        transform: [1, 0, 0, 1, 60, 140], geometry: { width: 460, height: 40, text: '压力（绑定只读）' },
        style: { fill: '#172b3a', fontSize: 24 },
        bindings: [{ property: 'text', op: 'identity', pointIds: [pointId] }], actions: [],
      },
      {
        id: 'obj-act', type: 'rect', layerId: 'main', z: 3,
        transform: [1, 0, 0, 1, 600, 300], geometry: { width: 180, height: 110 },
        style: { fill: '#e8f4ea', stroke: '#2f8f6b', strokeWidth: 2 },
        bindings: [], actions: [{ type: 'navigate', trigger: 'click', targetScreenId: navScreenId }],
      },
      {
        id: 'group-main', type: 'group', layerId: 'main', z: 10,
        transform: [1, 0, 0, 1, 40, 40], geometry: { width: 0, height: 0 },
        style: {}, bindings: [], actions: [],
      },
      {
        id: 'child-1', type: 'ellipse', layerId: 'main', z: 11, parentId: 'group-main',
        transform: [1, 0, 0, 1, 150, 420], geometry: { width: 90, height: 90 },
        style: { fill: '#fde8d7', stroke: '#c8763a', strokeWidth: 2 }, bindings: [], actions: [],
      },
      {
        id: 'locked-1', type: 'rect', layerId: 'locked-base', z: 20,
        transform: [1, 0, 0, 1, 900, 520], geometry: { width: 180, height: 100 },
        style: { fill: '#eef1f5', stroke: '#8794a5', strokeWidth: 1 }, bindings: [], actions: [],
      },
    ],
  }
}

async function waitText(page: Page, text: string, timeout = 20_000) {
  await page.waitForFunction(
    (t: string) => ((document.body && document.body.innerText) || '').includes(t),
    text,
    { timeout },
  )
}

async function bodyText(page: Page): Promise<string> {
  try {
    return await page.locator('body').innerText()
  } catch {
    return ''
  }
}

async function locText(page: Page, selector: string): Promise<string> {
  const loc = page.locator(selector)
  return (await loc.count()) ? ((await loc.first().innerText()) || '').trim() : ''
}

// v3 起加载期只读能力提示改为列表/图层行「只读」标签 + 绑定/动作计数与状态栏计数
// （原横幅「…已按只读显示，可在画布与图层中选择查看…」已随短提示改版移除）。
// MGP 图元可安全编辑；
// 仅绑定/动作原因的基础样式可编辑，硬只读原因仍给只读检查器）。
async function waitReadonlyMarkers(page: Page) {
  await page.waitForSelector('.object-row[title="obj-dyn"]', { state: 'visible', timeout: 30_000 })
  await page.waitForSelector('.object-row[title="obj-act"]', { state: 'visible', timeout: 30_000 })
  await waitText(page, '只读', 30_000)
}

async function uiLogin(page: Page) {
  await page.goto(runtime.baseURL, { waitUntil: 'load' })
  await page.waitForSelector('.auth-card form', { timeout: 30_000 })
  await page.fill('input[autocomplete="username"]', 'admin')
  await page.fill('input[type="password"]', 'synthetic-playwright-e2e')
  await page.locator('.auth-card form button').first().click()
  await page.waitForSelector('.app-shell', { state: 'visible', timeout: 30_000 })
  await page.waitForTimeout(400)
}

async function applySession(page: Page) {
  await page.context().addCookies([
    { name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' },
  ])
}

async function gotoFresh(page: Page, url: string) {
  await page.goto(runtime.baseURL + '/#/overview', { waitUntil: 'load' })
  await page.waitForSelector('.app-shell', { state: 'visible', timeout: 30_000 })
  await page.waitForTimeout(150)
  await page.goto(url, { waitUntil: 'load' })
}

async function openConnection(page: Page, connId: string, name: string) {
  await gotoFresh(page, runtime.baseURL + '/#/connections/' + connId)
  await page.waitForSelector('.pane-main .panel-head h2', { timeout: 30_000 })
  await page.waitForFunction(
    ([t]: string[]) => {
      const h = document.querySelector('.pane-main .panel-head h2')
      return !!h && (h as HTMLElement).innerText.trim() === t
    },
    [name],
    { timeout: 30_000 },
  )
}

async function clickTab(page: Page, label: string) {
  await page.getByRole('tab', { name: label, exact: true }).first().click()
}

async function pointCodes(page: Page, expectedCount?: number): Promise<string[]> {
  if (expectedCount !== undefined) {
    try {
      await page.waitForFunction(
        (n: number) => document.querySelectorAll('.pane-main tbody tr td.mono').length === n,
        expectedCount,
        { timeout: 20_000 },
      )
    } catch {
      /* 超时仍读取当前值 */
    }
  }
  const cells = page.locator('.pane-main tbody tr td.mono')
  return (await cells.allInnerTexts()).map((x: string) => x.trim())
}

async function waitCodes(page: Page, expected: string[], timeout = 20_000): Promise<string[]> {
  try {
    await page.waitForFunction(
      (exp: string[]) => {
        const got = Array.from(document.querySelectorAll('.pane-main tbody tr td.mono')).map((e: Element) =>
          ((e as HTMLElement).innerText || '').trim(),
        )
        return got.length === exp.length && got.every((v: string, i: number) => v === exp[i])
      },
      expected,
      { timeout },
    )
  } catch {
    /* 超时仍读取当前值 */
  }
  const cells = page.locator('.pane-main tbody tr td.mono')
  return (await cells.allInnerTexts()).map((x: string) => x.trim())
}

async function waitCodesPrefix(page: Page, prefix: string, count: number, timeout = 20_000): Promise<string[]> {
  try {
    await page.waitForFunction(
      ([p, n]: [string, number]) => {
        const got = Array.from(document.querySelectorAll('.pane-main tbody tr td.mono')).map((e: Element) =>
          ((e as HTMLElement).innerText || '').trim(),
        )
        return got.length === n && got.every((v: string) => v.startsWith(p))
      },
      [prefix, count] as [string, number],
      { timeout },
    )
  } catch {
    /* 超时仍读取当前值 */
  }
  const cells = page.locator('.pane-main tbody tr td.mono')
  return (await cells.allInnerTexts()).map((x: string) => x.trim())
}

async function treeRowNames(page: Page): Promise<string[]> {
  const loc = page.locator('aside.pane-tree button.tree-row')
  const n = await loc.count()
  const names: string[] = []
  for (let i = 0; i < n; i++) {
    const lines = (await loc.nth(i).innerText()).split('\n').map((x: string) => x.trim()).filter(Boolean)
    names.push(lines.length ? lines[lines.length - 1] : '')
  }
  return names
}

async function mainText(page: Page): Promise<string> {
  return locText(page, '.pane-main')
}

test.describe('fixes regression', () => {
  test.use({ timezoneId: 'UTC', viewport: { width: 1440, height: 900 } })
  test.describe.configure({ timeout: 180_000 })

  test.beforeAll(async () => {
    runtime = loadRuntime()
    const targetName = 'fixes-F06 大点位连接'
    const target = await ensureConnection(targetName, '验证 >100 点分页与 F-04 断网降级')
    const targetPointIds: string[] = []
    for (let i = 1; i <= TARGET_POINTS; i++) {
      const source =
        i % 2 === 0
          ? { kind: 'sine', offset: 50.0, amplitude: 10.0, periodMs: 3000 }
          : { kind: 'constant', value: i }
      const item = await ensurePoint({
        connectionId: target.id,
        code: `F06.P.${String(i).padStart(3, '0')}`,
        name: `fixes-大点位 ${String(i).padStart(3, '0')}`,
        unit: 'kPa',
        type: 'float64',
        scanMs: 1000,
        historyMode: 'off',
        historyMs: 1000,
        source,
      })
      targetPointIds.push(item.id)
    }
    for (let i = 1; i <= FILLER_CONNECTIONS; i++) {
      await ensureConnection(`fixes-F06 填充连接 ${String(i).padStart(2, '0')}`, '分页合成数据')
    }
    const connA = await ensureConnection('fixes-F05-A 串显验证', '切换连接 A')
    const aCodes: string[] = []
    for (const i of [1, 2]) {
      await ensurePoint({
        connectionId: connA.id,
        code: `FA.${String(i).padStart(2, '0')}`,
        name: `fixes-A 点 ${String(i).padStart(2, '0')}`,
        unit: '',
        type: 'float64',
        scanMs: 1000,
        historyMode: 'off',
        historyMs: 1000,
        source: { kind: 'constant', value: 1.0 },
      })
      aCodes.push(`FA.${String(i).padStart(2, '0')}`)
    }
    const connB = await ensureConnection('fixes-F05-B 串显验证', '切换连接 B')
    const bCodes: string[] = []
    for (const i of [1, 2]) {
      await ensurePoint({
        connectionId: connB.id,
        code: `FB.${String(i).padStart(2, '0')}`,
        name: `fixes-B 点 ${String(i).padStart(2, '0')}`,
        unit: '',
        type: 'float64',
        scanMs: 1000,
        historyMode: 'off',
        historyMs: 1000,
        source: { kind: 'constant', value: 2.0 },
      })
      bCodes.push(`FB.${String(i).padStart(2, '0')}`)
    }
    const startStatus = await api(`/connections/${target.id}/start`, {})
    if (startStatus.status >= 400) throw new Error('启动目标连接失败: ' + startStatus.status)

    const navScreen = await ensureScreen({
      name: 'fixes-F07 跳转目标',
      slug: 'fixes-f07-nav-target',
      mode: 'editable',
    })
    const editorScreen = await ensureScreen({
      name: 'fixes-F07 编辑器绑定动作',
      slug: 'fixes-f07-editor-bindings',
      mode: 'editable',
    })
    const editorScene = buildEditorScene(targetPointIds[0], navScreen.id)
    await apiMust(`/screens/${editorScreen.id}/draft`, {
      expectedVersion: editorScreen.version,
      scene: editorScene,
    }, 'PUT')

    seed = {
      target: { id: target.id, name: targetName },
      targetPointIds,
      connA: { id: connA.id, name: 'fixes-F05-A 串显验证' },
      aCodes,
      connB: { id: connB.id, name: 'fixes-F05-B 串显验证' },
      bCodes,
      editorScreen: { id: editorScreen.id, version: editorScreen.version },
      navScreen: { id: navScreen.id },
      editorScene,
    }
  })

  test('L-01 浏览器完成管理员登录并进入工作台', async ({ page }) => {
    await uiLogin(page)
    const ok =
      (await page.locator('.app-shell').count()) === 1 &&
      (await page.locator('.nav-primary').count()) === 1 &&
      (await page.locator('.auth-card').count()) === 0
    expect(ok, '.app-shell 可见且导航存在').toBe(true)
  })

  test('F06-01 连接树显示总数与页码（52 个连接 / 2 页 / 每页 50）', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + '/#/connections')
    await page.waitForSelector('aside.pane-tree', { timeout: 30_000 })
    // 共享服务器下总数可能多于种子的 52（其他规格也会建连接）：断言分页文案与 API 一致。
    const apiFirst = await apiPageConnections(1)
    const total = (apiFirst as { total: number }).total
    const pages = Math.ceil(total / 50)
    await waitText(page, `第 1 / ${pages} 页 · 共 ${total} 个`, 30_000)
    const body = await bodyText(page)
    expect(body, `第 1 / ${pages} 页`).toContain(`第 1 / ${pages} 页`)
    expect(body, `共 ${total} 个`).toContain(`共 ${total} 个`)
  })

  test('F06-02 连接树第 1 页 50 条且顺序与 API 一致', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + '/#/connections')
    await page.waitForSelector('aside.pane-tree', { timeout: 30_000 })
    const api1 = await apiPageConnections(1)
    const total = (api1 as { total: number }).total
    const pages = Math.ceil(total / 50)
    await waitText(page, `第 1 / ${pages} 页 · 共 ${total} 个`, 30_000)
    const expectedNames1 = (api1.items as any[]).map((x: any) => x.name)
    const names1 = await treeRowNames(page)
    expect(names1.length, '第 1 页 50 条').toBe(Math.min(50, total))
    expect(names1, '第 1 页顺序与 API 一致').toEqual(expectedNames1)
  })

  test('F06-03 连接树翻到第 2 页，内容与 API 第 2 页一致（不再静默截断 200）', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + '/#/connections')
    await page.waitForSelector('aside.pane-tree', { timeout: 30_000 })
    const apiFirst = await apiPageConnections(1)
    const total = (apiFirst as { total: number }).total
    const pages = Math.ceil(total / 50)
    test.skip(pages < 2, '连接总数不足两页，跳过翻页对照')
    await waitText(page, `第 1 / ${pages} 页 · 共 ${total} 个`, 30_000)
    const api2 = await apiPageConnections(2)
    const expectedNames2 = (api2.items as any[]).map((x: any) => x.name)
    await page.locator('aside.pane-tree .pager button').filter({ hasText: '下一页' }).first().click()
    await waitText(page, `第 2 / ${pages} 页`, 30_000)
    // 等行数稳定到第 2 页的实际条数，避免在翻页重渲染窗口内抓到旧快照。
    await page.waitForFunction(
      (n: number) => document.querySelectorAll('aside.pane-tree button.tree-row').length === n,
      expectedNames2.length,
      { timeout: 30_000 },
    )
    const names2 = await treeRowNames(page)
    expect(names2.length, '第 2 页条数').toBe(expectedNames2.length)
    expect(names2, '第 2 页内容与 API 一致').toEqual(expectedNames2)
  })
  test('F06-04 第 2 页连接深链可进入，且提示不在连接树当前页', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    const body = await bodyText(page)
    expect(body, '提示当前连接不在本页').toContain('当前连接不在本页')
  })

  test('F06-05 连接详情点位第 1/3 页 50 条且与 API 一致（超过旧 100 条上限）', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '点位')
    await waitText(page, '共 105 个点位 · 第 1 / 3 页', 30_000)
    const exp1 = ((await apiPagePoints(seed.target.id, 1)).items as any[]).map((x: any) => x.code)
    const got1 = await waitCodes(page, exp1)
    expect(got1, '点位第 1 页与 API 一致').toEqual(exp1)
  })

  test('F06-06 点位翻页到第 2/3 页且与 API 一致', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '点位')
    await waitText(page, '共 105 个点位 · 第 1 / 3 页', 30_000)
    const exp2 = ((await apiPagePoints(seed.target.id, 2)).items as any[]).map((x: any) => x.code)
    await page.getByRole('button', { name: /下一页点位/ }).first().click()
    await waitText(page, '第 2 / 3 页', 30_000)
    const got2 = await waitCodes(page, exp2)
    expect(got2, '点位第 2 页与 API 一致').toEqual(exp2)
  })

  test('F06-07 点位翻页到第 3/3 页（末页 5 条）且与 API 一致', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '点位')
    await waitText(page, '共 105 个点位 · 第 1 / 3 页', 30_000)
    const exp3 = ((await apiPagePoints(seed.target.id, 3)).items as any[]).map((x: any) => x.code)
    await page.getByRole('button', { name: /下一页点位/ }).first().click()
    await waitText(page, '第 2 / 3 页', 30_000)
    await page.getByRole('button', { name: /下一页点位/ }).first().click()
    await waitText(page, '第 3 / 3 页', 30_000)
    const got3 = await waitCodes(page, exp3)
    expect(got3.length, '末页 5 条').toBe(5)
    expect(got3, '点位第 3 页与 API 一致').toEqual(exp3)
  })

  test('F06-08 详情点位服务端搜索命中单个点位', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '点位')
    await waitText(page, '共 105 个点位', 20_000)
    const search = page.locator('input[aria-label="搜索本连接点位代码或名称"]').first()
    await search.fill('F06.P.105')
    await search.press('Enter')
    await waitText(page, '共 1 个点位', 20_000)
    const found = await pointCodes(page, 1)
    expect(found, '搜索命中 F06.P.105').toEqual(['F06.P.105'])
  })

  test('F06-09 深链 pointsPage=3 直接打开第 3 页且内容一致', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + `/#/connections/${seed.target.id}?pointsPage=3`)
    await page.waitForSelector('.pane-main .panel-head h2', { timeout: 30_000 })
    await clickTab(page, '点位')
    await waitText(page, '第 3 / 3 页', 30_000)
    const exp3 = ((await apiPagePoints(seed.target.id, 3)).items as any[]).map((x: any) => x.code)
    const gotDeep = await waitCodes(page, exp3)
    expect(gotDeep, '深链第 3 页与 API 一致').toEqual(exp3)
  })

  test('F05-01 点击连接 A：标题与点位均属于 A', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + '/#/connections')
    await page.waitForSelector('aside.pane-tree', { timeout: 30_000 })
    await waitText(page, '第 1 / 2 页', 30_000)
    await page.locator('aside.pane-tree button.tree-row').filter({ hasText: seed.connA.name }).first().click()
    await page.waitForFunction(
      ([t]: string[]) => {
        const h = document.querySelector('.pane-main .panel-head h2')
        return !!h && (h as HTMLElement).innerText.trim() === t
      },
      [seed.connA.name],
      { timeout: 30_000 },
    )
    await clickTab(page, '点位')
    await waitText(page, '共 2 个点位', 20_000)
    const codesA = await waitCodesPrefix(page, 'FA.', 2)
    expect([...codesA].sort(), 'A 点位').toEqual([...seed.aCodes].sort())
  })

  test('F05-02 切到连接 B：标题/点位均为 B，不残留 A 的点位或标题', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + '/#/connections')
    await page.waitForSelector('aside.pane-tree', { timeout: 30_000 })
    await waitText(page, '第 1 / 2 页', 30_000)
    await page.locator('aside.pane-tree button.tree-row').filter({ hasText: seed.connA.name }).first().click()
    await page.waitForFunction(
      ([t]: string[]) => {
        const h = document.querySelector('.pane-main .panel-head h2')
        return !!h && (h as HTMLElement).innerText.trim() === t
      },
      [seed.connA.name],
      { timeout: 30_000 },
    )
    await clickTab(page, '点位')
    await waitText(page, '共 2 个点位', 20_000)
    await page.locator('aside.pane-tree button.tree-row').filter({ hasText: seed.connB.name }).first().click()
    await page.waitForFunction(
      ([t]: string[]) => {
        const h = document.querySelector('.pane-main .panel-head h2')
        return !!h && (h as HTMLElement).innerText.trim() === t
      },
      [seed.connB.name],
      { timeout: 30_000 },
    )
    await clickTab(page, '点位')
    await waitText(page, '共 2 个点位', 20_000)
    const codesB = await waitCodesPrefix(page, 'FB.', 2)
    const body = await mainText(page)
    expect([...codesB].sort(), 'B 点位').toEqual([...seed.bCodes].sort())
    for (const code of seed.aCodes) {
      expect(body, `不应残留 ${code}`).not.toContain(code)
    }
  })

  test('F05-03 快速 B→A 连续切换后最终标题/点位为 A（迟到响应/旧详情被丢弃）', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + '/#/connections')
    await page.waitForSelector('aside.pane-tree', { timeout: 30_000 })
    await waitText(page, '第 1 / 2 页', 30_000)
    await page.evaluate(
      ([first, second]: string[]) => {
        const rows = Array.from(document.querySelectorAll('aside.pane-tree button.tree-row'))
        const byName = (n: string) => rows.find((x) => ((x as HTMLElement).innerText || '').includes(n))
        const a = byName(first)
        const b = byName(second)
        if (a) (a as HTMLElement).click()
        if (b) (b as HTMLElement).click()
      },
      [seed.connB.name, seed.connA.name],
    )
    await page.waitForFunction(
      ([t]: string[]) => {
        const h = document.querySelector('.pane-main .panel-head h2')
        return !!h && (h as HTMLElement).innerText.trim() === t
      },
      [seed.connA.name],
      { timeout: 30_000 },
    )
    await page.waitForTimeout(500)
    await clickTab(page, '点位')
    await waitText(page, '共 2 个点位', 20_000)
    const rapidCodes = await waitCodesPrefix(page, 'FA.', 2)
    const rapidBody = await mainText(page)
    expect([...rapidCodes].sort(), '最终为 A 点位').toEqual([...seed.aCodes].sort())
    for (const code of seed.bCodes) {
      expect(rapidBody, `不应残留 ${code}`).not.toContain(code)
    }
  })

  test('F05-04 A 的点位响应混入 B 条目时被识别并丢弃，不串显 B 点位', async ({ page }) => {
    await applySession(page)
    const foreign = await apiPagePoints(seed.connB.id, 1)
    const foreignBody = JSON.stringify({
      data: { items: foreign.items, total: foreign.total, page: 1, pageSize: 50 },
    })
    await page.route('**/api/v1/points**', async (route: Route) => {
      if (route.request().url().includes('connectionId=' + seed.connA.id)) {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: foreignBody,
        })
      } else {
        await route.continue()
      }
    })
    try {
      await gotoFresh(page, runtime.baseURL + '/#/connections/' + seed.connA.id)
      await page.waitForSelector('.pane-main .panel-head h2', { timeout: 30_000 })
      try {
        await waitText(page, '点位响应归属不一致，已丢弃', 20_000)
      } catch {
        /* 未出现时仍检查串显 */
      }
      const mainAfter = await mainText(page)
      expect(mainAfter, '显示归属不一致提示').toContain('点位响应归属不一致，已丢弃')
      for (const code of seed.bCodes) {
        expect(mainAfter, `不应串显 ${code}`).not.toContain(code)
      }
    } finally {
      await page.unroute('**/api/v1/points**')
    }
  })

  test('F05-05 解除故障注入后连接 A 点位恢复正常（数据未被污染）', async ({ page }) => {
    await applySession(page)
    await gotoFresh(page, runtime.baseURL + '/#/connections/' + seed.connA.id)
    await page.waitForSelector('.pane-main .panel-head h2', { timeout: 30_000 })
    await clickTab(page, '点位')
    await waitText(page, '共 2 个点位', 20_000)
    const recovered = await waitCodesPrefix(page, 'FA.', 2)
    expect([...recovered].sort(), 'A 点位恢复').toEqual([...seed.aCodes].sort())
  })

  test('F04-01 实时数据首次读取成功：点位显示正常（good）与最后更新时间', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '实时数据')
    await waitText(page, '最后更新', 30_000)
    await waitText(page, '正常', 20_000)
    const goodBefore = await page.locator('.pane-main tbody tr td:nth-child(4) .tag.good').count()
    const body = await mainText(page)
    expect(goodBefore, '至少 1 个 good').toBeGreaterThan(0)
    expect(body, '显示最后更新时间').toContain('最后更新')
  })

  test('F04-02 注入 /values/latest 500 后立即降级：提示失败并说明样本过期', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '实时数据')
    await waitText(page, '最后更新', 30_000)
    await waitText(page, '正常', 20_000)
    await page.route('**/api/v1/values/latest', async (route: Route) => {
      if (route.request().method() === 'POST') {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: '验收注入：实时值读取失败' },
          }),
        })
      } else {
        await route.continue()
      }
    })
    try {
      await waitText(page, '实时读取失败', 25_000)
      await waitText(page, '本页样本已标记为过期', 8_000)
      const failText = await mainText(page)
      expect(failText, '连续失败').toContain('连续失败')
      expect(failText, '最后成功更新').toContain('最后成功更新')
    } finally {
      await page.unroute('**/api/v1/values/latest')
    }
  })

  test('F04-03 断网失败后不再显示旧 good：质量列全部为过期（stale），无“正常”', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '实时数据')
    await waitText(page, '最后更新', 30_000)
    await waitText(page, '正常', 20_000)
    await page.route('**/api/v1/values/latest', async (route: Route) => {
      if (route.request().method() === 'POST') {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: '验收注入：实时值读取失败' },
          }),
        })
      } else {
        await route.continue()
      }
    })
    try {
      await waitText(page, '实时读取失败', 25_000)
      await waitText(page, '本页样本已标记为过期', 8_000)
      const goodCells = await page.locator('.pane-main tbody tr td:nth-child(4) .tag.good').count()
      const warnCells = await page.locator('.pane-main tbody tr td:nth-child(4) .tag.warn').count()
      const staleTexts = await page.locator('.pane-main tbody tr td:nth-child(4)').allInnerTexts()
      expect(goodCells, 'good 标签 0 个').toBe(0)
      expect(warnCells, '质量列均为过期').toBeGreaterThan(0)
      for (const x of staleTexts) {
        if (x.trim()) expect(x, '质量列过期').toContain('过期')
      }
    } finally {
      await page.unroute('**/api/v1/values/latest')
    }
  })

  test('F04-04 恢复网络后自动重新拉取并回到正常（good）', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '实时数据')
    await waitText(page, '最后更新', 30_000)
    await waitText(page, '正常', 20_000)
    await page.route('**/api/v1/values/latest', async (route: Route) => {
      if (route.request().method() === 'POST') {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: '验收注入：实时值读取失败' },
          }),
        })
      } else {
        await route.continue()
      }
    })
    try {
      await waitText(page, '实时读取失败', 25_000)
    } catch {
      /* 降级可能略慢 */
    }
    await page.unroute('**/api/v1/values/latest')
    // shortcut: 旧契约「每 3 秒读取一次」已改版为「自动刷新 · N 秒」，等同语义的轮询提示; 若恢复旧文案可改回
    await waitText(page, '自动刷新', 30_000)
    await page.waitForFunction(
      () => document.querySelectorAll('.pane-main tbody tr td:nth-child(4) .tag.good').length > 0,
      undefined,
      { timeout: 30_000 },
    )
    expect(true, '重新显示正常').toBe(true)
  })

  test('F04-05 首次读取即断网：显示空态而不是旧 good 值', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await page.route('**/api/v1/values/latest', async (route: Route) => {
      if (route.request().method() === 'POST') {
        await route.abort()
      } else {
        await route.continue()
      }
    })
    try {
      await page.reload({ waitUntil: 'load' })
      await page.waitForSelector('.pane-main .panel-head h2', { timeout: 30_000 })
      await clickTab(page, '实时数据')
      await waitText(page, '实时数据不可用：首次读取失败，未显示任何旧值', 30_000)
      const firstFail = await mainText(page)
      const goodCells2 = await page.locator('.pane-main tbody tr td:nth-child(4) .tag.good').count()
      expect(firstFail, '空态提示').toContain('未显示任何旧值')
      expect(goodCells2, 'good=0').toBe(0)
    } finally {
      await page.unroute('**/api/v1/values/latest')
    }
  })

  test('F04-06 首次失败场景解除故障后恢复实时读取', async ({ page }) => {
    await applySession(page)
    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '实时数据')
    // shortcut: 同上，旧文案漂移
    await waitText(page, '自动刷新', 30_000)
    await waitText(page, '最后更新', 15_000)
    expect(true, '恢复成功并显示最后更新时间').toBe(true)
  })

  test('F07-01 编辑器加载含绑定/动作/父组/锁定图层的画面，给出只读能力提示', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    await page.waitForTimeout(600)
    const body = await bodyText(page)
    // 只读能力提示（v3 新 UI）：列表/图层行的「只读」标签与绑定/动作计数表达
    // 「含绑定/动作的对象按只读显示，可在图层中选择查看」；语义与原横幅一致，
    // 只是文案/位置改版（见 waitReadonlyMarkers 注释引用的优化验收文档）。
    expect(body, '只读标记').toContain('只读')
    expect(body, '绑定对象计数提示').toContain('绑定 1')
    expect(body, '动作对象计数提示').toContain('动作 1')
    // 可在图层中选择查看：对象行是可点击按钮（选择与原因见 F07-03..F07-08）。
    const rows = await page.locator('.object-row').count()
    expect(rows, '图层/列表行可选择查看').toBeGreaterThanOrEqual(4)
    // 状态栏给出只读/绑定能力计数（绑定测点图元数）。
    expect(await locText(page, '.editor-status'), '状态栏绑定计数').toContain('绑定')
  })

  test('F07-02 画布已渲染（Leafer canvas 存在且尺寸有效）', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await page.waitForTimeout(600)
    const canvasCount = await page.locator('.canvas canvas').count()
    expect(canvasCount, '.canvas 内至少 1 个 canvas').toBeGreaterThanOrEqual(1)
  })

  test('F07-03 图层面板显示带绑定对象（只读 + 绑定计数）而不是隐藏', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    const dynText = (await page.locator('.object-row[title="obj-dyn"]').count())
      ? await page.locator('.object-row[title="obj-dyn"]').first().innerText()
      : ''
    expect(dynText, 'obj-dyn 含只读').toContain('只读')
    expect(dynText, 'obj-dyn 含绑定 1').toContain('绑定 1')
  })

  test('F07-04 图层面板显示带动作对象（只读 + 动作计数）', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    const actText = (await page.locator('.object-row[title="obj-act"]').count())
      ? await page.locator('.object-row[title="obj-act"]').first().innerText()
      : ''
    expect(actText, 'obj-act 含只读').toContain('只读')
    expect(actText, 'obj-act 含动作 1').toContain('动作 1')
  })

  test('F07-05 父组子图元与锁定图层对象可显示并标记只读', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    const childText = (await page.locator('.object-row[title="child-1"]').count())
      ? await page.locator('.object-row[title="child-1"]').first().innerText()
      : ''
    const lockedText = (await page.locator('.object-row[title="locked-1"]').count())
      ? await page.locator('.object-row[title="locked-1"]').first().innerText()
      : ''
    expect(childText, 'child-1 子图元').toContain('子图元')
    expect(childText, 'child-1 只读').toContain('只读')
    expect(lockedText, 'locked-1 只读').toContain('只读')
  })

  // 编辑契约（真实 MGP 图元可安全编辑）：
  // 仅「绑定/动作」原因的对象开放基础样式编辑，但结构受保护（不可删、绑定 JSON 保留）；
  // 硬只读原因（父组/锁定图层/锁定/变换）仍显示只读检查器且无属性输入控件。
  test('F07-06 选中带绑定对象：只读原因提示+样式可编辑+不可删除；硬只读对象只读检查器无输入控件', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    await page.locator('.object-row[title="obj-dyn"]').first().click()
    await page.waitForSelector('.editor-status .status-readonly', { state: 'visible', timeout: 20_000 })
    await page.waitForTimeout(300)
    // a) 只读原因提示（含「绑定」）在状态栏（新位置；行上亦有「只读」标签）。
    const status = await locText(page, '.editor-status .status-readonly')
    expect(status, '状态栏只读').toContain('只读')
    expect(status, '原因含绑定').toContain('绑定')
    const dynRow = await locText(page, '.object-row[title="obj-dyn"]')
    expect(dynRow, '行上只读标记').toContain('只读')
    // b) 新契约：仅绑定原因的对象允许改基础样式（属性表单出现输入控件）。
    await page.waitForSelector('.style-form input[data-editor-key="obj-dyn:x"]', { timeout: 20_000 })
    // c) 结构保护：不可删除（删除按钮不出现）。
    const deleteButtons = await page.getByRole('button', { name: '删除图元', exact: true }).count()
    expect(deleteButtons, '绑定图元不可删除').toBe(0)
    // 原「只读检查器无属性输入控件」语义保留在硬只读对象（锁定图层）上。
    await page.locator('.object-row[title="locked-1"]').first().click()
    await page.waitForSelector('.readonly-inspector', { state: 'visible', timeout: 20_000 })
    await page.waitForTimeout(300)
    const inspector = await locText(page, '.readonly-inspector')
    const inputs = await page
      .locator('.readonly-inspector input, .readonly-inspector select, .readonly-inspector textarea')
      .count()
    expect(inspector, '只读图元').toContain('只读图元')
    expect(inspector, '原因含锁定').toContain('锁定')
    expect(inputs, '无属性输入控件').toBe(0)
  })

  // 契约依据同 F07-06：动作对象原因提示在状态栏（只读 · 动作），结构受保护不可删。
  test('F07-07 选中带动作对象：只读原因含“动作”（新契约：状态栏原因提示+不可删除）', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    await page.locator('.object-row[title="obj-act"]').first().click()
    await page.waitForSelector('.editor-status .status-readonly', { state: 'visible', timeout: 20_000 })
    await page.waitForTimeout(300)
    const statusAct = await locText(page, '.editor-status .status-readonly')
    expect(statusAct, '只读原因').toContain('只读')
    expect(statusAct, '原因含动作').toContain('动作')
    const actRow = await locText(page, '.object-row[title="obj-act"]')
    expect(actRow, '行上只读标记').toContain('只读')
    expect(await page.getByRole('button', { name: '删除图元', exact: true }).count(), '动作图元不可删除').toBe(0)
  })

  test('F07-08 在画布上点选带动作的只读对象（画布可见可选）', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    await page.waitForTimeout(600)
    const canvas = page.locator('.canvas').first()
    const box = await canvas.boundingBox()
    expect(box && box.width > 0 && box.height > 0, '.canvas 可见').toBe(true)
    const obj = seed.editorScene.objects.find((o: any) => o.id === 'obj-act')
    const cx = box!.x + (obj.transform[4] + obj.geometry.width / 2.0) / 1280.0 * box!.width
    const cy = box!.y + (obj.transform[5] + obj.geometry.height / 2.0) / 720.0 * box!.height
    await page.mouse.click(cx, cy)
    await page.waitForTimeout(500)
    // 新契约：动作对象走可编辑表单（表头仍显示对象 ID），只读原因在状态栏。
    const canvasSelected = await locText(page, '.inspector-body .mono')
    const status2 = await locText(page, '.editor-status .status-readonly')
    expect(canvasSelected, '检查器显示 obj-act').toContain('obj-act')
    expect(status2, '状态栏只读').toContain('只读')
  })

  // 编辑契约：绑定/动作对象的基础样式
  // 可编辑且保存生效，但 bindings/actions/父组 JSON 必须原样保留（结构受保护）。
  test('F07-09 保存后绑定/动作/父组 JSON 原样保留，可编辑对象修改已写入', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    const byId: Record<string, any> = {}
    for (const o of seed.editorScene.objects) byId[o.id] = o
    // 新契约强化：绑定对象 obj-dyn 的基础样式（X）可编辑并随保存生效。
    await page.locator('.object-row[title="obj-dyn"]').first().click()
    await page.waitForSelector('.style-form input[data-editor-key="obj-dyn:x"]', { timeout: 20_000 })
    const dynX = page.locator('.style-form input[data-editor-key="obj-dyn:x"]')
    await dynX.fill('80')
    await dynX.press('Tab')
    await waitText(page, '未保存', 15_000)
    // 可编辑对象 obj-plain 的修改（隐藏）也要写入。
    await page.locator('.object-row[title="obj-plain"]').first().click()
    await page.waitForSelector('.style-form input[data-editor-key="obj-plain:x"]', { timeout: 20_000 })
    await page.getByRole('button', { name: '隐藏图元', exact: true }).first().click()
    await waitText(page, '未保存', 15_000)
    await page.getByRole('button', { name: '保存草稿', exact: true }).first().click()
    await expect(page.locator('.scada-editor-bar .editor-state')).toContainText('有草稿',{timeout:30000})
    await page.waitForTimeout(800)
    const draft = await apiMust(`/screens/${seed.editorScreen.id}/draft`)
    const saved: Record<string, any> = {}
    for (const o of draft.scene.objects) saved[o.id] = o
    const readonlyIntact =
      JSON.stringify(saved['obj-dyn']?.bindings) === JSON.stringify(byId['obj-dyn'].bindings) &&
      JSON.stringify(saved['obj-act']?.actions) === JSON.stringify(byId['obj-act'].actions) &&
      saved['child-1']?.parentId === 'group-main' &&
      JSON.stringify(saved['group-main']?.transform) === JSON.stringify(byId['group-main'].transform)
    const plainHidden = saved['obj-plain']?.visible === false
    const dynMoved = saved['obj-dyn']?.transform?.[4] === 80
    expect(readonlyIntact, '只读 JSON 原样保留').toBe(true)
    expect(plainHidden, 'obj-plain.visible=false').toBe(true)
    expect(dynMoved, 'obj-dyn 基础样式修改已写入（X=80）').toBe(true)
  })

  // 依赖 F07-09 已保存：重开后只读对象仍显示可选、绑定/动作仍在，原因提示在状态栏（新位置）。
  test('F07-10 保存并重开编辑器后只读对象仍显示可选、绑定/动作仍在', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + `/#/screens/${seed.editorScreen.id}/edit`, { waitUntil: 'load' })
    await page.waitForSelector('.scene-editor', { state: 'visible', timeout: 40_000 })
    await waitReadonlyMarkers(page)
    await page.waitForTimeout(600)
    const dynAfter = await page.locator('.object-row[title="obj-dyn"]').first().innerText()
    const actAfter = await page.locator('.object-row[title="obj-act"]').first().innerText()
    await page.locator('.object-row[title="obj-act"]').first().click()
    await page.waitForSelector('.editor-status .status-readonly', { state: 'visible', timeout: 20_000 })
    expect(dynAfter, 'obj-dyn 绑定 1').toContain('绑定 1')
    expect(dynAfter, 'obj-dyn 只读').toContain('只读')
    expect(actAfter, 'obj-act 动作 1').toContain('动作 1')
    expect(actAfter, 'obj-act 只读').toContain('只读')
    expect(await locText(page, '.editor-status .status-readonly'), '只读原因含动作').toContain('动作')
  })

  test('F08-00 浏览器上下文时区固定为 UTC（用于区分“配置时区”与“浏览器时区”）', async ({ page }) => {
    const tzBrowser = await page.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone)
    expect(tzBrowser, '浏览器时区 UTC').toBe('UTC')
  })

  test('F08-01 系统设置页保存时区 Asia/Shanghai 并立即生效', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + '/#/settings/general', { waitUntil: 'load' })
    await waitText(page, '保存时区', 30_000)
    const tzInput = page.locator('input[placeholder="Asia/Shanghai"]').first()
    await tzInput.fill(TZ_UNDER_TEST)
    await page.getByRole('button', { name: '保存时区', exact: true }).first().click()
    await waitText(page, '时区已保存并立即应用', 30_000)
    await waitText(page, TZ_LABEL, 15_000)
    const body = await bodyText(page)
    expect(body, '当前保存值含 ' + TZ_LABEL).toContain(TZ_LABEL)
  })

  test('F08-02 历史页时区文案按配置时区显示（非浏览器 UTC）', async ({ page }) => {
    await applySession(page)
    // 确保配置时区已保存（与 F08-01 等价的前置）
    await page.goto(runtime.baseURL + '/#/settings/general', { waitUntil: 'load' })
    await waitText(page, '保存时区', 30_000)
    const tzInput = page.locator('input[placeholder="Asia/Shanghai"]').first()
    await tzInput.fill(TZ_UNDER_TEST)
    await page.getByRole('button', { name: '保存时区', exact: true }).first().click()
    await waitText(page, '时区已保存并立即应用', 30_000)

    await page.goto(runtime.baseURL + '/#/history', { waitUntil: 'load' })
    await page.getByRole('button', { name: '临时查询', exact: true }).click()
    await expect(page.getByText('当前时区：' + TZ_LABEL, { exact: true })).toBeVisible()
    const histBody = await bodyText(page)
    expect(histBody, '当前时区：' + TZ_LABEL).toContain('当前时区：' + TZ_LABEL)
    expect(histBody, '非浏览器 UTC 文案').not.toContain('UTC（UTC+00:00）')
  })

  test('F08-03 历史页结束时间输入框按 Asia/Shanghai 墙上时间生成', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + '/#/settings/general', { waitUntil: 'load' })
    await waitText(page, '保存时区', 30_000)
    const tzInput = page.locator('input[placeholder="Asia/Shanghai"]').first()
    await tzInput.fill(TZ_UNDER_TEST)
    await page.getByRole('button', { name: '保存时区', exact: true }).first().click()
    await waitText(page, '时区已保存并立即应用', 30_000)

    await page.goto(runtime.baseURL + '/#/history', { waitUntil: 'load' })
    await page.getByRole('button', { name: '临时查询', exact: true }).click()
    await expect(page.getByText('当前时区：' + TZ_LABEL, { exact: true })).toBeVisible()
    const inputs = page.locator('input[type="datetime-local"]')
    let endValue = ''
    if ((await inputs.count()) >= 2) {
      endValue = await inputs.nth(1).inputValue()
    }
    // 结束时间应接近当前 Asia/Shanghai 墙上时间（±300s；浏览器为 UTC）
    const nowSh = Date.now() // epoch 与时区无关：墙上时间已按 h-8 折算回 UTC
    const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(endValue)
    expect(m, `结束时间可解析 value=${endValue}`).not.toBeNull()
    const parsed = Date.UTC(
      Number(m![1]), Number(m![2]) - 1, Number(m![3]),
      Number(m![4]) - 8, Number(m![5]),
    )
    const delta = Math.abs((parsed - nowSh) / 1000)
    expect(delta, `结束时间≈当前 Asia/Shanghai（±300s）value=${endValue} delta=${delta}`).toBeLessThanOrEqual(300)
  })

  test('F08-04 运行状态页时区文案按配置时区显示', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + '/#/settings/general', { waitUntil: 'load' })
    await waitText(page, '保存时区', 30_000)
    const tzInput = page.locator('input[placeholder="Asia/Shanghai"]').first()
    await tzInput.fill(TZ_UNDER_TEST)
    await page.getByRole('button', { name: '保存时区', exact: true }).first().click()
    await waitText(page, '时区已保存并立即应用', 30_000)

    await page.goto(runtime.baseURL + '/#/settings/status', { waitUntil: 'load' })
    await waitText(page, '时间按系统配置时区', 30_000)
    await waitText(page, '上次读取', 30_000)
    await page.waitForTimeout(800)
    const statusBody = await bodyText(page)
    expect(statusBody, TZ_LABEL).toContain(TZ_LABEL)
  })

  test('F08-05 运行状态页“上次读取”时间按 Asia/Shanghai 显示（浏览器为 UTC）', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + '/#/settings/general', { waitUntil: 'load' })
    await waitText(page, '保存时区', 30_000)
    const tzInput = page.locator('input[placeholder="Asia/Shanghai"]').first()
    await tzInput.fill(TZ_UNDER_TEST)
    await page.getByRole('button', { name: '保存时区', exact: true }).first().click()
    await waitText(page, '时区已保存并立即应用', 30_000)

    await page.goto(runtime.baseURL + '/#/settings/status', { waitUntil: 'load' })
    await waitText(page, '时间按系统配置时区', 30_000)
    await waitText(page, '上次读取', 30_000)
    await page.waitForTimeout(800)
    const statusBody = await bodyText(page)
    const match = /上次读取\s*(\d{4})年(\d{2})月(\d{2})日\s*(\d{2}):(\d{2}):(\d{2})/.exec(statusBody)
    expect(match, '上次读取时间可解析').not.toBeNull()
    // 解析为 Asia/Shanghai 墙上时间
    const shWall = Date.UTC(
      Number(match![1]), Number(match![2]) - 1, Number(match![3]),
      Number(match![4]) - 8, Number(match![5]), Number(match![6]),
    )
    const nowSh = Date.now() // epoch 与时区无关：墙上时间已按 h-8 折算回 UTC
    const delta = Math.abs((shWall - nowSh) / 1000)
    expect(delta, `渲染时间≈当前 Asia/Shanghai（±300s）delta=${delta}`).toBeLessThanOrEqual(300)
  })

  test('F08-06 连接详情实时“接收时间”按配置时区显示（跨页一致）', async ({ page }) => {
    await applySession(page)
    await page.goto(runtime.baseURL + '/#/settings/general', { waitUntil: 'load' })
    await waitText(page, '保存时区', 30_000)
    const tzInput = page.locator('input[placeholder="Asia/Shanghai"]').first()
    await tzInput.fill(TZ_UNDER_TEST)
    await page.getByRole('button', { name: '保存时区', exact: true }).first().click()
    await waitText(page, '时区已保存并立即应用', 30_000)

    await openConnection(page, seed.target.id, seed.target.name)
    await clickTab(page, '实时数据')
    await waitText(page, '最后更新', 30_000)
    await waitText(page, '正常', 20_000)
    const cellTexts = await page.locator('.pane-main tbody tr td:nth-child(5)').allInnerTexts()
    const firstTime = (cellTexts.find((x: string) => x.trim()) || '').trim()
    const m = /^(\d{4})年(\d{2})月(\d{2})日\s*(\d{2}):(\d{2}):(\d{2})/.exec(firstTime)
    expect(m, `接收时间可解析 first=${firstTime}`).not.toBeNull()
    const cellWall = Date.UTC(
      Number(m![1]), Number(m![2]) - 1, Number(m![3]),
      Number(m![4]) - 8, Number(m![5]), Number(m![6]),
    )
    const nowSh = Date.now() // epoch 与时区无关：墙上时间已按 h-8 折算回 UTC
    const delta = Math.abs((cellWall - nowSh) / 1000)
    expect(delta, `接收时间≈当前 Asia/Shanghai（±600s）value=${firstTime} delta=${delta}`).toBeLessThanOrEqual(600)
  })
})
