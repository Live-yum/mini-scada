// 移动视口与动画性能断言迁移自 scripts/browser_mobile_perf_accept.py（13+ 项 check 契约）。
// RM-* 运行画面触屏 390×844；MG-* 管理页移动可读；PF-* 动画 5s 测量（阈值放宽 2 倍）。
// 易波动指标（JS 堆/long task）只记录不断言。名称/slug 前缀 mobile-。
import { expect, test, type Page, type CDPSession } from '@playwright/test'
import { createHash, randomUUID } from 'node:crypto'
import { loadRuntime, type E2ERuntime } from '../helpers/runtime'

const MOBILE = { width: 390, height: 844 }
const DESKTOP = { width: 1440, height: 900 }
const ANIM_BLINK_COUNT = 24
const ANIM_FLOW_COUNT = 8
const BLINK_INTERVAL_MS = 500
const FLOW_INTERVAL_MS = 120
const MEASURE_MS = 5000
const SCENE_WIDTH = 1280
const SCENE_HEIGHT = 720
// 源阈值 frames>=60 / 5s；按任务要求放宽 2 倍
const MIN_FRAMES_5S = 30

let runtime: E2ERuntime
let seed: {
  connection: { id: string; name: string }
  point: { id: string; code: string }
  screen: { id: string; slug: string; publishedVersionId: string }
}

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

function buildAnimScene(pointId: string) {
  const objects: any[] = [
    {
      id: 'bg', type: 'rect', layerId: 'main', z: 0,
      transform: [1, 0, 0, 1, 0, 0], geometry: { width: SCENE_WIDTH, height: SCENE_HEIGHT },
      style: { fill: '#f8fafc' }, bindings: [], actions: [],
    },
  ]
  for (let i = 0; i < ANIM_BLINK_COUNT; i++) {
    const x = 40 + (i % 6) * 200
    const y = 40 + Math.floor(i / 6) * 150
    objects.push({
      id: `blink-${String(i).padStart(2, '0')}`, type: 'rect', layerId: 'main', z: 1 + i,
      transform: [1, 0, 0, 1, x, y], geometry: { width: 120, height: 80 },
      style: { fill: '#f59e0b', stroke: '#92400e', strokeWidth: 2 },
      bindings: [{ property: 'blink', op: 'bool', pointIds: [pointId] }], actions: [],
    })
  }
  const points = [
    { x: 20, y: 680 }, { x: 300, y: 640 }, { x: 600, y: 700 },
    { x: 900, y: 640 }, { x: 1240, y: 690 },
  ]
  for (let i = 0; i < ANIM_FLOW_COUNT; i++) {
    objects.push({
      id: `flow-${String(i).padStart(2, '0')}`, type: 'polyline', layerId: 'main', z: 40 + i,
      transform: [1, 0, 0, 1, 0, i * 6],
      geometry: { points, closed: false },
      style: { stroke: '#3d8bfd', strokeWidth: 5, dashPattern: [8, 4] },
      bindings: [{ property: 'flow', op: 'bool', pointIds: [pointId] }], actions: [],
    })
  }
  return {
    schemaVersion: 1, mode: 'editable',
    // This synthetic performance scene explicitly fits its initial viewport;
    // other drawings (including legacy scenes) retain their own presentation.
    canvas: { width: SCENE_WIDTH, height: SCENE_HEIGHT, background: '#ffffff', fit: 'contain', align: 'top-left', overflow: 'auto' },
    layers: [{ id: 'main', name: '主图层' }], assets: [], objects,
  }
}

const PERF_INIT = `(() => {
  const p = {intervals: {}, counts: {}, longtasks: [], raf: [], canvasCreated: 0,
             errors: [], ltSupported: false, heapStart: null, measureStart: 0, touch: {start: 0, move: 0, end: 0, prevented: 0}};
  window.__perf = p;
  const si = window.setInterval;
  window.setInterval = function (cb, delay) {
    const key = String(delay);
    p.intervals[key] = (p.intervals[key] || 0) + 1;
    const wrapped = function () {
      p.counts[key] = (p.counts[key] || 0) + 1;
      try { return cb.apply(this, arguments); } catch (e) { p.errors.push(String(e)); throw e; }
    };
    return si.call(window, wrapped, delay);
  };
  try {
    if (PerformanceObserver.supportedEntryTypes && PerformanceObserver.supportedEntryTypes.indexOf('longtask') >= 0) {
      p.ltSupported = true;
      new PerformanceObserver(function (list) {
        for (const e of list.getEntries()) p.longtasks.push({startTime: e.startTime, duration: e.duration});
      }).observe({type: 'longtask', buffered: true});
    }
  } catch (e) { p.ltError = String(e); }
  document.addEventListener('DOMContentLoaded', function () {
    try {
      new MutationObserver(function (muts) {
        for (const m of muts) for (const n of m.addedNodes) if (n && n.nodeName === 'CANVAS') p.canvasCreated++;
      }).observe(document.body, {subtree: true, childList: true});
    } catch (e) { p.moError = String(e); }
  }, {once: true});
  window.addEventListener('error', function (ev) { p.errors.push(String(ev.message)); });
  window.addEventListener('unhandledrejection', function (ev) { p.errors.push('unhandledrejection:' + String(ev.reason)); });
})();`

const PERF_COLLECT = `(() => {
  const p = window.__perf;
  const deltas = [];
  for (let i = 1; i < p.raf.length; i++) deltas.push(p.raf[i] - p.raf[i - 1]);
  deltas.sort((a, b) => a - b);
  const q = f => deltas.length ? deltas[Math.min(deltas.length - 1, Math.floor(f * deltas.length))] : null;
  const lts = p.longtasks.slice();
  const heapEnd = performance.memory ? {used: performance.memory.usedJSHeapSize, total: performance.memory.totalJSHeapSize,
                                          limit: performance.memory.jsHeapSizeLimit} : null;
  return {
    frames: p.raf.length,
    frameDeltaP50: q(0.5), frameDeltaP95: q(0.95), frameDeltaP99: q(0.99),
    frameDeltaMax: deltas.length ? deltas[deltas.length - 1] : null,
    longTaskCount: lts.length,
    longTaskTotalMs: Math.round(lts.reduce((s, e) => s + e.duration, 0) * 10) / 10,
    longTaskMaxMs: lts.length ? Math.round(Math.max.apply(null, lts.map(e => e.duration)) * 10) / 10 : 0,
    longTasks: lts.slice(0, 20).map(e => ({startTime: Math.round(e.startTime), duration: Math.round(e.duration * 10) / 10})),
    ltSupported: p.ltSupported,
    counts: Object.assign({}, p.counts),
    intervals: Object.assign({}, p.intervals),
    canvasCreated: p.canvasCreated,
    heapStart: p.heapStart, heapEnd: heapEnd,
    hidden: document.hidden,
    errors: p.errors.slice(0, 10),
    visibilityState: document.visibilityState
  };
})();`

const TOUCH_COUNTER_INIT = `(() => {
  if (window.__touchCountersInstalled) return;
  window.__touchCountersInstalled = true;
  const c = window.__touchCounters || (window.__touchCounters = {start: 0, move: 0, end: 0, cancel: 0, prevented: 0});
  document.addEventListener('touchstart', () => { c.start++; }, {capture: true, passive: true});
  document.addEventListener('touchmove', () => { c.move++; }, {capture: true, passive: true});
  document.addEventListener('touchend', () => { c.end++; }, {capture: true, passive: true});
  document.addEventListener('touchcancel', () => { c.cancel++; }, {capture: true, passive: true});
  document.addEventListener('touchmove', (e) => { if (e.defaultPrevented) c.prevented++; }, {passive: true});
})();`

const SCROLL_STATE_JS = `(() => {
  const out = {};
  for (const sel of ['.viewer', '.scene-wrap', '.canvas']) {
    const e = document.querySelector(sel);
    out[sel] = e ? {scrollLeft: e.scrollLeft, scrollTop: e.scrollTop,
                    scrollWidth: e.scrollWidth, clientWidth: e.clientWidth,
                    scrollHeight: e.scrollHeight, clientHeight: e.clientHeight,
                    overflowX: getComputedStyle(e).overflowX} : null;
  }
  return out;
})()`

const ZOOM_STATE = '.runtime-scene'

const MG_COLLECT = `(() => {
  const doc = document.documentElement, vw = window.innerWidth;
  const main = document.querySelector('.app-main');
  const heading = document.querySelector('.app-main h1, .app-main h2');
  const alertTexts = [...document.querySelectorAll('[role="alert"]')].map(e => e.innerText.trim().slice(0, 140)).filter(Boolean).slice(0, 4);
  return {
    viewport: {w: vw, h: window.innerHeight, dpr: window.devicePixelRatio},
    docScrollWidth: doc.scrollWidth,
    heading: heading ? heading.innerText.trim().slice(0, 80) : '',
    alertTexts
  };
})()`

async function waitBodyText(page: Page, text: string, timeout = 20_000) {
  await page.waitForFunction(
    (t: string) => ((document.body && document.body.innerText) || '').includes(t),
    text,
    { timeout },
  )
}

async function applySession(page: Page) {
  await page.context().addCookies([
    { name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' },
  ])
}

async function runtimeZoom(page: Page): Promise<number> {
  return Number(await page.locator(ZOOM_STATE).getAttribute('data-zoom'))
}

async function enlargeRuntime(page: Page, steps = 15) {
  // The pure viewer has no always-visible toolbar. Ctrl+wheel is an existing
  // canvas interaction; use it to prepare an overflowing surface for drag tests.
  for (let i = 0; i < steps; i++) {
    await page.locator('.viewer').dispatchEvent('wheel', { deltaY: -100, ctrlKey: true, bubbles: true, cancelable: true })
  }
  await expect.poll(() => runtimeZoom(page)).toBeCloseTo(1.25**(steps/5),5)
}

async function assertPureViewer(page: Page) {
  await expect(page.locator('main.runtime > header, .viewer-tools, .viewer-note, .runtime > footer')).toHaveCount(0)
  const body = await page.locator('body').innerText()
  for (const text of ['Mini SCADA', '只读运行画面', '管理控制台', '发布版本', '触屏操作']) {
    expect(body, `成功画面不得出现管理文案 ${text}`).not.toContain(text)
  }
  await expect(page.getByRole('img', { name: '组态画面', exact: true }).locator('canvas').first()).toBeVisible()
}

async function pixelChangeObserved(page: Page, shots = 4, gapMs = 300): Promise<boolean> {
  const sigs: string[] = []
  for (let i = 0; i < shots; i++) {
    if (i) await page.waitForTimeout(gapMs)
    const buf = await page.screenshot()
    sigs.push(createHash('sha256').update(buf).digest('hex'))
  }
  return new Set(sigs).size > 1
}

async function cdpTouch(
  cdp: CDPSession,
  page: Page,
  kind: 'touchStart' | 'touchMove' | 'touchEnd',
  points: Array<{ x: number; y: number; id: number }>,
  methodState: { method: string; cdp: number; synthetic: number; cdpError: string },
) {
  if (methodState.method !== 'synthetic') {
    try {
      await cdp.send('Input.dispatchTouchEvent', {
        type: kind,
        touchPoints: points.map((p) => ({ x: p.x, y: p.y, id: p.id })),
      })
      methodState.cdp += 1
      methodState.method = methodState.method === '' ? 'cdp' : methodState.method
      return
    } catch (e: any) {
      methodState.cdpError = String(e).slice(0, 200)
      methodState.method = 'synthetic'
    }
  }
  await page.evaluate(
    ([k, pts]: [string, Array<{ x: number; y: number; id: number }>]) => {
      const target = document.querySelector('.viewer')
      if (!target) return
      const mk = (p: { x: number; y: number; id: number }) =>
        new Touch({ identifier: p.id, target: target as Element, clientX: p.x, clientY: p.y })
      const active = k === 'touchEnd' ? [] : pts.map(mk)
      const changed = pts.map(mk)
      target.dispatchEvent(
        new TouchEvent(k.toLowerCase(), {
          bubbles: true,
          cancelable: true,
          touches: active,
          targetTouches: active,
          changedTouches: changed,
        }),
      )
    },
    [kind, points] as [string, Array<{ x: number; y: number; id: number }>],
  )
  methodState.synthetic += 1
}

async function pinch(
  page: Page,
  cdp: CDPSession,
  center: [number, number],
  spreadFrom = 30,
  spreadTo = 110,
  steps = 6,
  methodState?: { method: string; cdp: number; synthetic: number; cdpError: string },
) {
  const ms = methodState ?? { method: '', cdp: 0, synthetic: 0, cdpError: '' }
  const [x, y] = center
  await cdpTouch(cdp, page, 'touchStart', [
    { x: x - spreadFrom, y, id: 1 },
    { x: x + spreadFrom, y, id: 2 },
  ], ms)
  for (let i = 1; i <= steps; i++) {
    const dx = spreadFrom + ((spreadTo - spreadFrom) * i) / steps
    await cdpTouch(cdp, page, 'touchMove', [
      { x: x - dx, y, id: 1 },
      { x: x + dx, y, id: 2 },
    ], ms)
  }
  await cdpTouch(cdp, page, 'touchEnd', [], ms)
}

async function singleDrag(
  page: Page,
  cdp: CDPSession,
  start: [number, number],
  delta: [number, number],
  steps = 8,
  methodState?: { method: string; cdp: number; synthetic: number; cdpError: string },
) {
  const ms = methodState ?? { method: '', cdp: 0, synthetic: 0, cdpError: '' }
  const [x, y] = start
  await cdpTouch(cdp, page, 'touchStart', [{ x, y, id: 1 }], ms)
  for (let i = 1; i <= steps; i++) {
    await cdpTouch(cdp, page, 'touchMove', [
      { x: x + (delta[0] * i) / steps, y: y + (delta[1] * i) / steps, id: 1 },
    ], ms)
  }
  await cdpTouch(cdp, page, 'touchEnd', [], ms)
}

async function openRuntimeView(page: Page) {
  await page.goto(runtime.baseURL + '/view/' + seed.screen.slug, { waitUntil: 'load' })
  await expect(page.locator('.runtime')).toHaveAttribute('data-connection', 'live', { timeout: 30_000 })
  await page.waitForSelector('.canvas canvas', { timeout: 30_000 })
}

function recordObservation(label: string, data: unknown) {
  // 易波动/观测项只记录，不断言
  test.info().annotations.push({ type: 'observe', description: `${label}: ${JSON.stringify(data).slice(0, 500)}` })
  console.log(`[observe] ${label}`, JSON.stringify(data))
}

test.describe('mobile perf', () => {
  test.describe.configure({ timeout: 180_000 })

  test.beforeAll(async () => {
    runtime = loadRuntime()
    // Playwright reruns this hook in a replacement worker after a failure.
    // Each invocation owns new fixtures; earlier data remains available for diagnosis.
    const suffix = randomUUID().replaceAll('-', '').slice(0, 12)
    const slug = `mobile-perf-anim-${suffix}`
    const conn = await apiMust('/connections', {
      name: `mobile-移动端动画验收仿真连接-${suffix}`,
      description: '触屏与动画性能验收合成连接',
      protocol: 'simulator',
      options: {},
    })
    const point = await apiMust('/points', {
      connectionId: conn.id,
      code: `ANIM.BLINK.FLOW.${suffix}`,
      name: `mobile-动画开关（常真）-${suffix}`,
      unit: '',
      type: 'bool',
      scanMs: 100,
      historyMode: 'off',
      historyMs: 1000,
      source: { kind: 'bool', value: true, toggleMs: 0 },
    })
    const scene = buildAnimScene(point.id)
    const screen = await apiMust('/screens', {
      name: `mobile-移动端动画性能验收画面-${suffix}`, slug, mode: 'editable',
    })
    await apiMust(`/screens/${screen.id}/draft`, {
      expectedVersion: screen.version, scene,
    }, 'PUT')
    const screens = (await apiMust('/screens')).items as any[]
    const current = screens.find((s: any) => s.id === screen.id)
    await apiMust(`/screens/${screen.id}/publish`, {
      expectedVersion: current.version, confirmWarnings: true,
    })
    const startStatus = await api(`/connections/${conn.id}/start`, {})
    if (startStatus.status >= 400) throw new Error('启动仿真连接失败: ' + startStatus.status)
    const screens2 = (await apiMust('/screens')).items as any[]
    const published = screens2.find((s: any) => s.id === screen.id)
    const version = published?.publishedVersionId || ''
    if (!version) throw new Error('发布后画面没有 publishedVersionId')

    let valuesOk = false
    for (let i = 0; i < 60; i++) {
      const result = await api(`/runtime/${slug}/values?version=${version}`)
      const items = result.status === 200 ? result.data?.items || [] : []
      if (items.length && items.every((item: any) => item.quality === 'good')) {
        valuesOk = true
        break
      }
      await new Promise((f) => setTimeout(f, 250))
    }
    if (!valuesOk) throw new Error('运行态样本未在 15s 内变为 good')

    seed = {
      connection: { id: conn.id, name: 'mobile-移动端动画验收仿真连接' },
      point: { id: point.id, code: 'ANIM.BLINK.FLOW' },
      screen: { id: published.id, slug, publishedVersionId: version },
    }
  })

  test.describe('runtime mobile', () => {
    test.use({
      viewport: MOBILE,
      hasTouch: true,
      isMobile: true,
      deviceScaleFactor: 2,
      timezoneId: 'UTC',
    })

    test('RM-01 390×844 发布画面加载：版本状态可验证且没有常驻管理外壳', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(1200)
      const canvasCount = await page.locator('.canvas canvas').count()
      await expect(page.locator('.runtime')).toHaveAttribute('data-version', seed.screen.publishedVersionId)
      expect(canvasCount, 'canvas≥1').toBeGreaterThanOrEqual(1)
      await assertPureViewer(page)
    })

    test('RM-02 运行画面在移动视口无横向溢出（页面宽度不超过视口）', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(800)
      const doc = await page.evaluate(() => ({
        sw: document.documentElement.scrollWidth,
        vw: window.innerWidth,
        body: document.body.scrollWidth,
      }))
      expect(doc.sw, 'documentElement.scrollWidth <= innerWidth+1').toBeLessThanOrEqual(doc.vw + 1)
      expect(doc.body, 'body.scrollWidth <= innerWidth+1').toBeLessThanOrEqual(doc.vw + 1)
    })

    test('RM-03 移动画布命中区域不被平台工具或管理层覆盖', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(800)
      const hits = await page.evaluate(() => {
        const host = document.querySelector('.canvas')!
        const r = host.getBoundingClientRect()
        const left = Math.max(0, r.left), top = Math.max(0, r.top)
        const right = Math.min(innerWidth, r.right), bottom = Math.min(innerHeight, r.bottom)
        return [[0.25, 0.25], [0.75, 0.25], [0.5, 0.75]].map(([x, y]) => {
          const hit = document.elementFromPoint(left + (right - left) * x, top + (bottom - top) * y)
          return { area: (right - left) * (bottom - top), canvasReceivesPointer: !!hit && (hit === host || host.contains(hit)) }
        })
      })
      recordObservation('OBS-RM-CANVAS-HITS', hits)
      for (const hit of hits) {
        expect(hit.area, '可见画布有面积').toBeGreaterThan(0)
        expect(hit.canvasReceivesPointer, '实际命中画布而非平台工具/遮罩').toBe(true)
      }
      await assertPureViewer(page)
    })

    test('RM-07 发布画面容器直接占满窗口，没有顶栏或底部占位', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(800)
      const bounds = await page.locator('.viewer').boundingBox()
      expect(bounds).toBeTruthy()
      expect(bounds!.x).toBeCloseTo(0, 0)
      expect(bounds!.y).toBeCloseTo(0, 0)
      expect(bounds!.width).toBeCloseTo(MOBILE.width, 0)
      expect(bounds!.height).toBeCloseTo(MOBILE.height, 0)
      await assertPureViewer(page)
    })

    test('RM-08 横竖屏变化后容器重新占满窗口，画布仍可见', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(800)
      for (const viewport of [{ width: MOBILE.height, height: MOBILE.width }, MOBILE]) {
        await page.setViewportSize(viewport)
        await expect.poll(async () => Math.round((await page.locator('.viewer').boundingBox())?.height ?? 0)).toBe(viewport.height)
        const bounds = await page.locator('.viewer').boundingBox()
        expect(bounds!.width).toBeCloseTo(viewport.width, 0)
        expect(bounds!.x).toBeCloseTo(0, 0)
        expect(bounds!.y).toBeCloseTo(0, 0)
        await assertPureViewer(page)
      }
    })

    test('RM-04 双指缩放：手势可改变缩放比例（>100%）且画布实际放大', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(1000)
      const cdp = await page.context().newCDPSession(page)
      const methodState = { method: '', cdp: 0, synthetic: 0, cdpError: '' }
      const vbox = await page.locator('.viewer').boundingBox()
      expect(vbox, '.viewer 可见').toBeTruthy()
      const center: [number, number] = [
        vbox!.x + vbox!.width / 2,
        vbox!.y + Math.min(vbox!.height / 2, 120),
      ]
      const zoomBefore = await runtimeZoom(page)
      const scrollBefore = await page.evaluate(SCROLL_STATE_JS)
      await pinch(page, cdp, center, 30, 110, 6, methodState)
      await page.waitForTimeout(500)
      const zoomAfter = await runtimeZoom(page)
      const scrollAfter = await page.evaluate(SCROLL_STATE_JS)
      const widthBefore = (scrollBefore as any)['.canvas']?.clientWidth || 0
      const widthAfter = (scrollAfter as any)['.canvas']?.clientWidth || 0
      recordObservation('OBS-RM-PINCH', { zoomBefore, zoomAfter, widthBefore, widthAfter, methodState })
      expect(zoomAfter, `缩放 >100% (${zoomBefore} -> ${zoomAfter})`).toBeGreaterThan(1)
      expect(widthAfter, `画布放大 ${widthBefore} -> ${widthAfter}`).toBeGreaterThan(widthBefore)
    })

    test('RM-09 运行画面动画在移动端实际运行：闪烁 500ms / 流动 120ms 定时器触发且画面像素随时间变化', async ({ page }) => {
      await applySession(page)
      await page.addInitScript(PERF_INIT)
      await openRuntimeView(page)
      await page.waitForTimeout(1000)
      const countersBefore = await page.evaluate(() => ({
        intervals: (window as any).__perf.intervals,
        counts: (window as any).__perf.counts,
      }))
      await page.waitForTimeout(1200)
      const countersAfter = await page.evaluate(() => ({
        intervals: (window as any).__perf.intervals,
        counts: (window as any).__perf.counts,
      }))
      const blinkDelta =
        ((countersAfter as any).counts[String(BLINK_INTERVAL_MS)] || 0) -
        ((countersBefore as any).counts[String(BLINK_INTERVAL_MS)] || 0)
      const flowDelta =
        ((countersAfter as any).counts[String(FLOW_INTERVAL_MS)] || 0) -
        ((countersBefore as any).counts[String(FLOW_INTERVAL_MS)] || 0)
      const pixelChanged = await pixelChangeObserved(page)
      recordObservation('OBS-RM-ANIM', { blinkDelta, flowDelta, pixelChanged, intervals: (countersAfter as any).intervals })
      expect(blinkDelta, 'blink 500ms 计数增加').toBeGreaterThan(0)
      expect(flowDelta, 'flow 120ms 计数增加').toBeGreaterThan(0)
      expect(pixelChanged, '画面像素随时间变化').toBe(true)
    })

    test('RM-05 单指拖动：手势后画布可见平移（外层 .viewer 或内层 .scene-wrap 滚动位置变化）', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(1000)
      await page.evaluate(TOUCH_COUNTER_INIT)
      await enlargeRuntime(page)
      await page.waitForTimeout(900)
      const cdp = await page.context().newCDPSession(page)
      const methodState = { method: '', cdp: 0, synthetic: 0, cdpError: '' }
      const dragBefore = await page.evaluate(SCROLL_STATE_JS)
      const vbox2 = await page.locator('.viewer').boundingBox()
      expect(vbox2, '.viewer 可见').toBeTruthy()
      const center2: [number, number] = [
        vbox2!.x + vbox2!.width / 2,
        vbox2!.y + Math.min(vbox2!.height / 2, 110),
      ]
      await singleDrag(page, cdp, center2, [-150, -80], 8, methodState)
      await page.waitForTimeout(600)
      const dragAfter = await page.evaluate(SCROLL_STATE_JS)
      const outerBefore = (dragBefore as any)['.viewer'] || {}
      const innerBefore = (dragBefore as any)['.scene-wrap'] || {}
      const outer = (dragAfter as any)['.viewer'] || {}
      const inner = (dragAfter as any)['.scene-wrap'] || {}
      const movedOuter =
        outer.scrollLeft !== outerBefore.scrollLeft || outer.scrollTop !== outerBefore.scrollTop
      const movedInner =
        inner.scrollLeft !== innerBefore.scrollLeft || inner.scrollTop !== innerBefore.scrollTop
      recordObservation('OBS-RM-DRAG', { movedOuter, movedInner, methodState, outer, inner })
      expect(movedOuter || movedInner, '拖动后滚动位置变化').toBe(true)
    })

    test('RM-06 刷新直链：手势缩放和滚动复位，发布版本及合法会话保留', async ({ page }) => {
      await applySession(page)
      await openRuntimeView(page)
      await page.waitForTimeout(1000)
      await enlargeRuntime(page)
      await page.waitForTimeout(900)
      await page.locator('.scene-wrap').evaluate(element => { element.scrollLeft = 120; element.scrollTop = 80 })
      await expect.poll(() => page.locator('.scene-wrap').evaluate(element => element.scrollLeft), { message: '刷新前已形成实际滚动偏移' }).toBeGreaterThan(0)
      await page.reload({ waitUntil: 'load' })
      await expect(page.locator('.runtime')).toHaveAttribute('data-connection', 'live')
      await expect(page.locator('.runtime')).toHaveAttribute('data-version', seed.screen.publishedVersionId)
      const zoomReset = await runtimeZoom(page)
      const resetState = await page.evaluate(SCROLL_STATE_JS)
      const viewer = (resetState as any)['.scene-wrap'] || {}
      expect(zoomReset, '缩放回到配置的初始 1 倍').toBe(1)
      expect(viewer.scrollLeft, '.scene-wrap.scrollLeft 归零').toBe(0)
      expect(viewer.scrollTop, '.scene-wrap.scrollTop 归零').toBe(0)
      await assertPureViewer(page)
    })
  })

  test.describe('management mobile', () => {
    test.use({
      viewport: MOBILE,
      hasTouch: true,
      isMobile: true,
      deviceScaleFactor: 2,
      timezoneId: 'UTC',
    })

    const mgPages: Array<{ key: string; route: string; expectText: string }> = [
      { key: 'overview', route: '/#/overview', expectText: '运行概览' },
      { key: 'connections', route: '/#/connections', expectText: '连接' },
      { key: 'screens', route: '/#/screens', expectText: '画面管理' },
    ]

    for (const mg of mgPages) {
      test(`MG-${mg.key}-01 管理页 ${mg.route} 在 390×844 可打开并渲染主内容`, async ({ page }) => {
        await applySession(page)
        await page.goto(runtime.baseURL + mg.route, { waitUntil: 'load' })
        await page.waitForSelector('.app-shell', { state: 'visible', timeout: 30_000 })
        let loaded = true
        try {
          await waitBodyText(page, mg.expectText, 20_000)
        } catch {
          loaded = false
        }
        await page.waitForTimeout(700)
        const data = await page.evaluate(MG_COLLECT)
        recordObservation(`OBS-MG-${mg.key}`, data)
        expect(loaded, `主文案 ${mg.expectText}`).toBe(true)
        expect(data.heading, '标题文本存在').not.toBe('')
        expect(data.alertTexts, '无 role=alert 错误').toEqual([])
      })
    }
  })

  test.describe('animation perf desktop', () => {
    test.use({ viewport: DESKTOP, deviceScaleFactor: 1, timezoneId: 'UTC' })

    test('PF-desktop-01 [desktop] 5s 内动画持续运行（闪烁/流动回调计数）', async ({ page }) => {
      await applySession(page)
      await page.addInitScript(PERF_INIT)
      await openRuntimeView(page)
      await page.waitForFunction(
        ([b, f]: string[]) => {
          const p = (window as any).__perf
          return p && p.counts && (p.counts[b] || 0) > 0 && (p.counts[f] || 0) > 0
        },
        [String(BLINK_INTERVAL_MS), String(FLOW_INTERVAL_MS)],
        { timeout: 30_000 },
      )
      await page.waitForTimeout(900)
      await page.evaluate(([ms]: number[]) => {
        const p = (window as any).__perf
        p.longtasks.length = 0
        p.counts = {}
        p.raf.length = 0
        p.canvasCreated = 0
        p.heapStart = performance.memory
          ? { used: (performance as any).memory.usedJSHeapSize, total: (performance as any).memory.totalJSHeapSize }
          : null
        p.measureStart = performance.now()
        ;(function loop(t: number) {
          p.raf.push(t)
          if (performance.now() - p.measureStart < ms) requestAnimationFrame(loop)
        })(performance.now())
      }, [MEASURE_MS])
      await page.waitForTimeout(MEASURE_MS + 350)
      const data = await page.evaluate(PERF_COLLECT)
      const blink = (data as any).counts[String(BLINK_INTERVAL_MS)] || 0
      const flow = (data as any).counts[String(FLOW_INTERVAL_MS)] || 0
      const pixelChanged = await pixelChangeObserved(page)
      recordObservation('OBS-PF-desktop', {
        blink, flow, pixelChanged,
        longTaskCount: (data as any).longTaskCount,
        longTaskTotalMs: (data as any).longTaskTotalMs,
        heapStart: (data as any).heapStart,
        heapEnd: (data as any).heapEnd,
        frames: (data as any).frames,
      })
      expect(blink, 'blink 回调触发').toBeGreaterThan(0)
      expect(flow, 'flow 回调触发').toBeGreaterThan(0)
      expect(pixelChanged, '画面像素随时间变化').toBe(true)
    })

    test('PF-desktop-02 [desktop] 5s 测量窗口内页面未崩溃、主线程未冻结（阈值×2）', async ({ page }) => {
      await applySession(page)
      await page.addInitScript(PERF_INIT)
      await openRuntimeView(page)
      await page.waitForFunction(
        ([b, f]: string[]) => {
          const p = (window as any).__perf
          return p && p.counts && (p.counts[b] || 0) > 0 && (p.counts[f] || 0) > 0
        },
        [String(BLINK_INTERVAL_MS), String(FLOW_INTERVAL_MS)],
        { timeout: 30_000 },
      )
      await page.waitForTimeout(900)
      await page.evaluate(([ms]: number[]) => {
        const p = (window as any).__perf
        p.longtasks.length = 0
        p.counts = {}
        p.raf.length = 0
        p.canvasCreated = 0
        p.measureStart = performance.now()
        ;(function loop(t: number) {
          p.raf.push(t)
          if (performance.now() - p.measureStart < ms) requestAnimationFrame(loop)
        })(performance.now())
      }, [MEASURE_MS])
      await page.waitForTimeout(MEASURE_MS + 350)
      const data = await page.evaluate(PERF_COLLECT)
      const alive = (await page.evaluate(() => 1 + 1)) === 2
      const frames = (data as any).frames
      recordObservation('OBS-PF-desktop-stability', {
        alive, frames,
        longTaskCount: (data as any).longTaskCount,
        longTaskMaxMs: (data as any).longTaskMaxMs,
        heapEnd: (data as any).heapEnd,
      })
      expect(alive, '页面可求值').toBe(true)
      // 源阈值 frames>=60，放宽 2 倍 → >=30
      expect(frames, `rAF 帧数 >= ${MIN_FRAMES_5S}（源 60，×2 放宽）`).toBeGreaterThanOrEqual(MIN_FRAMES_5S)
    })
  })

  test.describe('animation perf mobile', () => {
    test.use({
      viewport: MOBILE,
      hasTouch: true,
      isMobile: true,
      deviceScaleFactor: 2,
      timezoneId: 'UTC',
    })

    test('PF-mobile-01 [mobile] 5s 内动画持续运行（闪烁/流动回调计数）', async ({ page }) => {
      await applySession(page)
      await page.addInitScript(PERF_INIT)
      await openRuntimeView(page)
      await page.waitForFunction(
        ([b, f]: string[]) => {
          const p = (window as any).__perf
          return p && p.counts && (p.counts[b] || 0) > 0 && (p.counts[f] || 0) > 0
        },
        [String(BLINK_INTERVAL_MS), String(FLOW_INTERVAL_MS)],
        { timeout: 30_000 },
      )
      await page.waitForTimeout(900)
      await page.evaluate(([ms]: number[]) => {
        const p = (window as any).__perf
        p.longtasks.length = 0
        p.counts = {}
        p.raf.length = 0
        p.canvasCreated = 0
        p.heapStart = performance.memory
          ? { used: (performance as any).memory.usedJSHeapSize, total: (performance as any).memory.totalJSHeapSize }
          : null
        p.measureStart = performance.now()
        ;(function loop(t: number) {
          p.raf.push(t)
          if (performance.now() - p.measureStart < ms) requestAnimationFrame(loop)
        })(performance.now())
      }, [MEASURE_MS])
      await page.waitForTimeout(MEASURE_MS + 350)
      const data = await page.evaluate(PERF_COLLECT)
      const blink = (data as any).counts[String(BLINK_INTERVAL_MS)] || 0
      const flow = (data as any).counts[String(FLOW_INTERVAL_MS)] || 0
      const pixelChanged = await pixelChangeObserved(page)
      recordObservation('OBS-PF-mobile', {
        blink, flow, pixelChanged,
        longTaskCount: (data as any).longTaskCount,
        heapStart: (data as any).heapStart,
        heapEnd: (data as any).heapEnd,
        frames: (data as any).frames,
      })
      expect(blink, 'blink 回调触发').toBeGreaterThan(0)
      expect(flow, 'flow 回调触发').toBeGreaterThan(0)
      expect(pixelChanged, '画面像素随时间变化').toBe(true)
    })

    test('PF-mobile-02 [mobile] 5s 测量窗口内页面未崩溃、主线程未冻结（阈值×2）', async ({ page }) => {
      await applySession(page)
      await page.addInitScript(PERF_INIT)
      await openRuntimeView(page)
      await page.waitForFunction(
        ([b, f]: string[]) => {
          const p = (window as any).__perf
          return p && p.counts && (p.counts[b] || 0) > 0 && (p.counts[f] || 0) > 0
        },
        [String(BLINK_INTERVAL_MS), String(FLOW_INTERVAL_MS)],
        { timeout: 30_000 },
      )
      await page.waitForTimeout(900)
      await page.evaluate(([ms]: number[]) => {
        const p = (window as any).__perf
        p.longtasks.length = 0
        p.counts = {}
        p.raf.length = 0
        p.canvasCreated = 0
        p.measureStart = performance.now()
        ;(function loop(t: number) {
          p.raf.push(t)
          if (performance.now() - p.measureStart < ms) requestAnimationFrame(loop)
        })(performance.now())
      }, [MEASURE_MS])
      await page.waitForTimeout(MEASURE_MS + 350)
      const data = await page.evaluate(PERF_COLLECT)
      const alive = (await page.evaluate(() => 1 + 1)) === 2
      const frames = (data as any).frames
      recordObservation('OBS-PF-mobile-stability', {
        alive, frames,
        longTaskCount: (data as any).longTaskCount,
        longTaskMaxMs: (data as any).longTaskMaxMs,
        heapEnd: (data as any).heapEnd,
      })
      expect(alive, '页面可求值').toBe(true)
      expect(frames, `rAF 帧数 >= ${MIN_FRAMES_5S}（源 60，×2 放宽）`).toBeGreaterThanOrEqual(MIN_FRAMES_5S)
    })
  })
})
