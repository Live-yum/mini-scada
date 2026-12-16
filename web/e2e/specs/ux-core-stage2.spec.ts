import { expect, test, type BrowserContext, type Locator, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'
import { appearanceKey } from '../../src/shared/presentation/appearance'

const designs = ['blueprint', 'grove', 'aurora', 'folio', 'graphite'] as const
const modes = ['light', 'dark'] as const
const dimensions = [{ width: 1920, height: 1080 }, { width: 1280, height: 720 }, { width: 390, height: 844 }]

async function restrictTraffic(context: BrowserContext, origin: string) {
  expect(new URL(origin).hostname).toBe('127.0.0.1')
  const attempts: string[] = []
  await context.route('**/*', route => {
    const destination = new URL(route.request().url())
    if (destination.origin === origin || destination.protocol === 'data:' || destination.protocol === 'blob:') return route.fallback()
    attempts.push(destination.origin)
    return route.abort('blockedbyclient')
  })
  const socketOrigin = origin.replace(/^http/, 'ws')
  await context.routeWebSocket(url => url.origin !== socketOrigin, socket => {
    attempts.push('non-loopback websocket')
    return socket.close({ code: 1008, reason: 'isolated acceptance' })
  })
  return attempts
}

function observeErrors(page: Page, errors: string[], simulatingOffline = () => false) {
  const safe = (value: string) => value.replace(/(?:https?|wss?):[^\s'"]+/g, '[loopback]').slice(0, 240)
  page.on('pageerror', error => errors.push(safe(error.message)))
  page.on('console', message => {
    if (message.type() !== 'error') return
    const text = message.text()
    if (simulatingOffline() && /^(?:Failed to load resource:|WebSocket connection to )/.test(text) &&
      /net::ERR_(?:INTERNET_DISCONNECTED|NETWORK_CHANGED)\b/.test(text)) return
    errors.push(safe(text))
  })
}

type Surface = 'text' | 'ring'
async function probe(locator: Locator, surface: Surface) {
  return locator.evaluate(async (node, sample) => {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 1
    const ctx = canvas.getContext('2d', { willReadFrequently: true })!
    const rgba = (value: string) => {
      ctx.clearRect(0, 0, 1, 1)
      ctx.fillStyle = 'transparent'
      ctx.fillStyle = value
      ctx.fillRect(0, 0, 1, 1)
      const p = ctx.getImageData(0, 0, 1, 1).data
      return [p[0], p[1], p[2], p[3] / 255]
    }
    const over = (front: number[], back: number[]) => {
      const alpha = front[3] + back[3] * (1 - front[3])
      return alpha ? [0, 1, 2].map(i => (front[i] * front[3] + back[i] * back[3] * (1 - front[3])) / alpha).concat(alpha)
        : [0, 0, 0, 0]
    }
    // Flush styles, then await only real color transitions on the sampled
    // surface and its ancestors; no sleeps, unrelated animation or gradients.
    const chain: Element[] = []
    for (let el: Element | null = node; el; el = el.parentElement) chain.push(el)
    chain.forEach(el => void getComputedStyle(el).backgroundColor)
    const transitions = new Set(chain.flatMap(el => el.getAnimations()).filter(a =>
      a instanceof CSSTransition && /color|opacity|background/.test(a.transitionProperty)))
    await Promise.allSettled([...transitions].map(t => t.finished))

    const style = getComputedStyle(node)
    const inset = Number.parseFloat(style.outlineOffset) < 0
    let solid = Number(style.opacity) === 1
    const layers: number[][] = []
    for (let el: Element | null = sample === 'ring' && !inset ? node.parentElement : node; el; el = el.parentElement) {
      const painted = getComputedStyle(el)
      solid &&= painted.backgroundImage === 'none' && Number(painted.opacity) === 1
      const background = rgba(painted.backgroundColor)
      layers.push(background)
      if (background[3] === 1) break
    }
    const back = layers.reduceRight((below, layer) => over(layer, below), [255, 255, 255, 1])
    const ink = over(rgba(sample === 'ring' ? style.outlineColor : style.color), back)
    const lum = (channels: number[]) => [0.2126, 0.7152, 0.0722].reduce((result, weight, i) => {
      const v = channels[i] / 255
      return result + weight * (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)
    }, 0)
    const a = lum(ink), b = lum(back)
    return {
      solid, inset, ratio: (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
      focus: node.matches(':focus-visible'), outline: style.outlineStyle, width: Number.parseFloat(style.outlineWidth),
    }
  }, surface)
}

async function keyboardFocus(page: Page, locator: Locator) {
  await page.bringToFront()
  await locator.focus()
  await page.keyboard.press('Shift+Tab')
  await page.keyboard.press('Tab')
  await expect(locator).toBeFocused()
  await expect(locator).toHaveCSS('outline-style', 'solid')
}

test('核心工作区三屏宽 × 五主题日夜：真实文字和内外焦点对比，无全页溢出或草稿写入', async ({ page, context }) => {
  test.setTimeout(110_000)
  const rt = loadRuntime(), origin = new URL(rt.baseURL).origin
  const external = await restrictTraffic(context, origin)
  await context.addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  const data = await context.newPage()
  const editor = await context.newPage()
  const screens = [page, data, editor]
  const errors: string[] = []
  screens.forEach(tab => observeErrors(tab, errors))
  const writes: string[] = []
  context.on('request', request => {
    const path = new URL(request.url()).pathname
    if (!['GET', 'HEAD', 'OPTIONS'].includes(request.method()) && path.includes('/draft')) writes.push(request.method())
  })
  const open = (tab: Page, path: string) => tab.goto(origin + '/#' + path, { waitUntil: 'domcontentloaded' })
  await Promise.all([open(page, '/overview'), open(data, '/realtime'), open(editor, '/screens/' + rt.screenId + '/edit')])
  const kpi = page.locator('a.overview-stat').first()
  const dataToggle = data.getByRole('group', { name: '数据来源' }).getByRole('button', { name: '实时', exact: true })
  const canvasSettings = editor.locator('.doc-tab-settings')
  const representatives = [kpi.locator('small'), data.locator('.monitor-table table thead th').first(), canvasSettings]
  const focusTargets = [kpi, dataToggle, canvasSettings]
  const labels = ['overview KPI', 'monitoring table/segmented control', 'editor settings control']
  await Promise.all(representatives.map(item => expect(item).toBeVisible()))
  await expect(editor.locator('.editor-center .canvas-stage canvas').first()).toBeVisible()

  for (const viewport of dimensions) {
    await Promise.all(screens.map(tab => tab.setViewportSize(viewport)))
    for (const [i, tab] of screens.entries()) await keyboardFocus(tab, focusTargets[i])
    for (const design of designs) {
      for (const mode of modes) {
        // Stage 1 exercises the real radio controls. Here one persisted change
        // drives all three actual workbenches through the same Storage handler,
        // preserving the keyboard focus on the samples under test.
        await page.evaluate(({ key, value }) => {
          const oldValue = localStorage.getItem(key)
          localStorage.setItem(key, value)
          window.dispatchEvent(new StorageEvent('storage', { key, oldValue, newValue: value, storageArea: localStorage }))
        }, { key: appearanceKey, value: design + ':' + mode })
        await Promise.all(screens.map(async tab => {
          await expect(tab.locator('html')).toHaveAttribute('data-ui-theme', design)
          await expect(tab.locator('html')).toHaveAttribute('data-ui-mode', mode)
        }))
        for (const [i, tab] of screens.entries()) {
          // Inspect keyboard styling on the foreground tab. Browser-specific
          // inactive-window focus painting is not a contrast failure.
          await tab.bringToFront()
          const label = `${viewport.width}px ${design}/${mode} ${labels[i]}`
          const [ink, ring, width] = await Promise.all([
            probe(representatives[i], 'text'), probe(focusTargets[i], 'ring'),
            tab.evaluate(() => document.documentElement.scrollWidth),
          ])
          // Intentionally only plain representative surfaces. Engineering
          // canvas pixels, decorative gradients and local scroll areas aren't inferred.
          expect(ink.solid, label + ' solid text surface').toBe(true)
          expect(ink.ratio, label + ' text').toBeGreaterThanOrEqual(4.5)
          expect(ring, label + ' visible focus').toMatchObject({ solid: true, focus: true, outline: 'solid' })
          expect(ring.inset, label + ' correct inside/outside reference').toBe(i === 1)
          expect(ring.width, label + ' outline width').toBeGreaterThanOrEqual(2)
          expect(ring.ratio, label + ' outline contrast').toBeGreaterThanOrEqual(3)
          expect(width, label + ' document only').toBeLessThanOrEqual(viewport.width + 1)
        }
      }
    }
  }

  await Promise.all(screens.map(tab => tab.emulateMedia({ reducedMotion: 'reduce' })))
  for (const [i, subject] of focusTargets.entries()) {
    const times = await subject.evaluate(el => {
      const css = getComputedStyle(el)
      return `${css.transitionDuration},${css.animationDuration}`.split(',').map(s => Number.parseFloat(s))
    })
    expect(times.every(time => time === 0), labels[i] + ' reduced motion').toBe(true)
  }
  await editor.bringToFront()
  await canvasSettings.press('Enter')
  const dialog = editor.getByRole('dialog', { name: '画面设置', exact: true })
  await expect(dialog).toBeVisible()
  await editor.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(canvasSettings).toBeFocused()
  expect(writes).toEqual([])
  expect(errors).toEqual([])
  expect(external).toEqual([])
  await data.close()
  await editor.close()
})

test('独立只读画面真实绘制、离线恢复，且没有管理授权、入口或写请求', async ({ browser }) => {
  const rt = loadRuntime(), origin = new URL(rt.baseURL).origin
  const view = await browser.newContext({ viewport: dimensions[2], reducedMotion: 'reduce', serviceWorkers: 'block' })
  try {
    const external = await restrictTraffic(view, origin)
    expect((await view.cookies()).some(cookie => cookie.name === 'session')).toBe(false)
    const page = await view.newPage()
    const errors: string[] = []
    let simulatingOffline = false
    observeErrors(page, errors, () => simulatingOffline)
    const prefix = '/api/v1/runtime/' + encodeURIComponent(rt.slug) + '/'
    const requests: { method: string; path: string }[] = []
    const permission = (method: string, path: string) => path.startsWith(prefix) &&
      (['GET', 'HEAD', 'OPTIONS'].includes(method) ||
        method === 'POST' && [prefix + 'exchange', prefix + 'renew'].includes(path))
    // Record attempted requests even if blocked. Do not let a defective viewer
    // perform a management operation merely to make the test observe it.
    await view.route(url => url.origin === origin && url.pathname.startsWith('/api/v1/'), route => {
      const req = route.request()
      return permission(req.method(), new URL(req.url()).pathname) ? route.fallback() : route.abort('blockedbyclient')
    })
    page.on('request', request => {
      const path = new URL(request.url()).pathname
      if (path.startsWith('/api/v1/')) requests.push({ method: request.method(), path })
    })
    const exchanged = page.waitForResponse(r => new URL(r.url()).pathname === prefix + 'exchange' && r.ok())
    await page.goto(rt.viewURL, { waitUntil: 'domcontentloaded' })
    await exchanged
    await expect.poll(() => new URL(page.url()).hash).toBe('')
    const runtime = page.locator('.runtime')
    const picture = runtime.getByRole('img', { name: /组态画面|只读运行画面/ }).locator('canvas').first()
    await expect(picture).toBeVisible()
    await expect.poll(() => picture.evaluate((canvas: HTMLCanvasElement) => {
      const ctx = canvas.getContext('2d')
      if (!ctx || !canvas.width || !canvas.height) return 0
      const colors = new Set<string>()
      for (let y = 1; y <= 7; y++) for (let x = 1; x <= 7; x++) {
        const pixel = ctx.getImageData(Math.floor(canvas.width * x / 8), Math.floor(canvas.height * y / 8), 1, 1).data
        if (pixel[3]) colors.add(Array.from(pixel).join(','))
      }
      return colors.size
    })).toBeGreaterThan(1)
    await expect(runtime).toHaveAttribute('data-connection', 'live')
    await expect(page.locator('.app-shell')).toHaveCount(0)
    await expect(page.getByRole('navigation', { name: '工作台入口' })).toHaveCount(0)
    expect((await view.cookies()).some(cookie => cookie.name === 'session')).toBe(false)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(dimensions[2].width + 1)

    simulatingOffline = true
    await view.setOffline(true)
    await expect(runtime).not.toHaveAttribute('data-connection', 'live')
    const offline = runtime.locator('.runtime-notices [data-tone="unavailable"]').first()
    await expect(offline).toBeVisible()
    await expect(picture).toBeVisible()
    await view.setOffline(false)
    await expect(runtime).toHaveAttribute('data-connection', 'live')
    await expect(offline).toHaveCount(0)
    await expect(picture).toBeVisible()
    simulatingOffline = false

    expect(errors).toEqual([])
    expect(requests.filter(request => !request.path.startsWith(prefix))).toEqual([])
    expect(requests.filter(({ method, path }) => !permission(method, path))).toEqual([])
    expect(external).toEqual([])
  } finally {
    await view.close()
  }
})
