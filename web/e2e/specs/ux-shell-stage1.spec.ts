import { expect, test, type Locator, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

const designs = ['blueprint', 'grove', 'aurora', 'folio', 'graphite'] as const
const modes = ['light', 'dark'] as const
const widths = [{ width: 1920, height: 1080 }, { width: 1280, height: 720 }, { width: 390, height: 844 }]
const origin = () => new URL(loadRuntime().baseURL).origin
const overview = (page: Page) => page.getByRole('heading', { name: '运行概览', exact: true })
const main = (page: Page) => page.getByRole('main')
const refresh = (page: Page) => main(page).getByRole('button', { name: '刷新', exact: true })
const resourceTile = (page: Page) => main(page).locator('a.overview-stat').first()
const appearance = (page: Page) => page.getByRole('button', { name: '外观设置', exact: true })
const appearanceMenu = (page: Page) => page.getByRole('dialog', { name: '界面外观' })
const goto = (page: Page, path: string) => page.goto(origin() + '/#' + path, { waitUntil: 'domcontentloaded' })
async function signedIn(page: Page) {
  const rt = loadRuntime()
  const base = new URL(rt.baseURL)
  expect(base.hostname).toBe('127.0.0.1')
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: base.hostname, path: '/' }])
  const foreign: string[] = []
  await page.context().route('**/*', route => {
    const target = new URL(route.request().url())
    if (target.origin === base.origin || target.protocol === 'data:' || target.protocol === 'blob:') return route.fallback()
    foreign.push(target.origin)
    return route.abort('blockedbyclient')
  })
  return foreign
}

// Read rendered foregrounds, not theme tokens. Composite CSS color alpha against
// the actual ancestor surfaces. Fail rather than claim a contrast ratio for a
// gradient/image/opacity context this compact fixture does not measure.
async function contrast(locator: Locator, ring = false) {
  return locator.evaluate((node, measureRing) => {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 1
    const ctx = canvas.getContext('2d', { willReadFrequently: true })!
    const rgba = (color: string) => {
      ctx.clearRect(0, 0, 1, 1)
      ctx.fillStyle = 'transparent'
      ctx.fillStyle = color
      ctx.fillRect(0, 0, 1, 1)
      const d = ctx.getImageData(0, 0, 1, 1).data
      return [d[0], d[1], d[2], d[3] / 255]
    }
    const over = (front: number[], back: number[]) => {
      const a = front[3] + back[3] * (1 - front[3])
      return a ? [0, 1, 2].map(i => (front[i] * front[3] + back[i] * back[3] * (1 - front[3])) / a).concat(a)
        : [0, 0, 0, 0]
    }
    const style = getComputedStyle(node)
    const layers: number[][] = []
    let solid = Number(style.opacity) === 1
    for (let el: Element | null = measureRing ? node.parentElement : node; el; el = el.parentElement) {
      const s = getComputedStyle(el)
      solid &&= s.backgroundImage === 'none' && Number(s.opacity) === 1
      const raw = rgba(s.backgroundColor)
      layers.push(raw)
      if (raw[3] === 1) break
    }
    const back = layers.reduceRight((current, layer) => over(layer, current), [255, 255, 255, 1])
    const foreground = over(rgba(measureRing ? style.outlineColor : style.color), back)
    const lum = (channels: number[]) => [0.2126, 0.7152, 0.0722].reduce((sum, weight, i) => {
      const c = channels[i] / 255
      return sum + weight * (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
    }, 0)
    const a = lum(foreground), b = lum(back)
    return { solid, ratio: (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
      focusVisible: node.matches(':focus-visible'), outline: style.outlineStyle, width: parseFloat(style.outlineWidth) }
  }, ring)
}

test('外壳三屏宽 × 五主题日夜：实际文字对比度、键盘焦点和窄屏导航', async ({ page }) => {
  test.setTimeout(100_000)
  const external = await signedIn(page)
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await goto(page, '/overview')
  await expect(overview(page)).toBeVisible()
  for (const dimensions of widths) {
    await page.setViewportSize(dimensions)
    await appearance(page).click()
    const dialog = appearanceMenu(page)
    await expect(dialog).toBeVisible()
    for (const design of designs) {
      await dialog.locator(`input[value="${design}"]`).check()
      for (const mode of modes) {
        await dialog.locator(`input[value="${mode}"]`).check()
        await expect(page.locator('html')).toHaveAttribute('data-ui-theme', design)
        await expect(page.locator('html')).toHaveAttribute('data-ui-mode', mode)
        // The hero itself has decorative background layers; only sample the
        // solid resource panel/tile and the refresh button's own solid fill.
        for (const [key, element] of [
          ['heading', main(page).getByRole('heading', { name: '资源概览', exact: true })],
          ['body', resourceTile(page).locator('small')],
          ['action', refresh(page)],
        ] as const) {
          const reading = await contrast(element)
          const label = `${dimensions.width}px ${design}/${mode} ${key}`
          expect(reading.solid, label + ' uses measurable solid surfaces').toBe(true)
          expect(reading.ratio, label).toBeGreaterThanOrEqual(4.5)
        }
      }
    }
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(appearance(page)).toBeFocused()
    const link = resourceTile(page)
    await expect(link).toBeVisible()
    await link.focus()
    await page.keyboard.press('Shift+Tab')
    await page.keyboard.press('Tab')
    await expect(link).toBeFocused()
    const ring = await contrast(link, true)
    expect(ring).toMatchObject({ solid: true, focusVisible: true })
    expect(ring.outline).not.toBe('none')
    expect(ring.width).toBeGreaterThanOrEqual(2)
    expect(ring.ratio).toBeGreaterThanOrEqual(3)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(dimensions.width + 1)
  }
  const trigger = page.getByRole('button', { name: '展开菜单', exact: true })
  const measure = () => main(page).evaluate(el => Math.round(el.getBoundingClientRect().width))
  const before = await measure()
  await trigger.press('Enter')
  const navigation = page.getByRole('dialog', { name: '一级导航菜单' })
  await expect(navigation).toBeVisible()
  expect(await measure()).toBe(before)
  await page.keyboard.press('Escape')
  await expect(navigation).toBeHidden()
  await expect(trigger).toBeFocused()
  expect(await measure()).toBe(before)
  expect(errors).toEqual([])
  expect(external).toEqual([])
})

test('首屏加载、会话失败与重试，连接请求失败不显示成功状态', async ({ page }) => {
  const external = await signedIn(page)
  await page.setViewportSize(widths[2])
  let showFailure: () => void = () => {}
  const gate = new Promise<void>(resolve => { showFailure = resolve })
  const authSignal = '**/api/v1/auth/me'
  await page.route(authSignal, async route => {
    await gate
    await route.fulfill({ status: 503, json: { message: '合成：会话暂不可用' } })
  }, { times: 1 })
  try {
    await goto(page, '/overview')
    const loading = page.getByRole('region', { name: '正在连接服务…' })
    await expect(loading.getByRole('status')).toBeVisible()
    await expect(loading.locator('.feedback-skeleton')).toBeVisible()
    await expect(main(page)).toHaveCount(0)
  } finally { showFailure() }
  const failed = page.getByRole('region', { name: '会话恢复失败' })
  await expect(failed).toBeVisible()
  await expect(failed.getByRole('heading', { name: '无法进入工作台' })).toBeVisible()
  await expect(failed.getByRole('alert')).toBeVisible()
  await expect(main(page)).toHaveCount(0)
  const loaded = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/overview' && response.ok())
  await page.getByRole('button', { name: '重试连接' }).press('Enter')
  await loaded
  await expect(overview(page)).toBeVisible()
  await expect(refresh(page)).toBeEnabled()
  const eventPolls: string[] = []
  const observePoll = (request: import('@playwright/test').Request) => {
    const path = new URL(request.url()).pathname
    if (path === '/api/v1/overview' || path === '/api/v1/connections') eventPolls.push(path)
  }
  page.on('request', observePoll)
  try {
    await page.context().setOffline(true)
    await expect(page.getByRole('status').filter({ hasText: '浏览器网络已断开' })).toHaveAttribute('data-tone', 'unavailable')
    await page.context().setOffline(false)
    await expect(page.getByRole('status').filter({ hasText: '浏览器网络已恢复' })).toHaveAttribute('data-tone', 'info')
    expect(eventPolls).toEqual([])
  } finally {
    page.off('request', observePoll)
    await page.context().setOffline(false)
  }

  const refused = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/connections' && response.status() === 503)
  await page.route(url => url.pathname === '/api/v1/connections', route => route.fulfill({ status: 503, json: { message: '合成：连接暂不可用' } }))
  await goto(page, '/connections')
  await refused
  await expect(main(page).getByText(/连接列表读取失败/).filter({ visible: true }).first()).toBeVisible()
  await expect(main(page).getByRole('button', { name: '重试', exact: true }).filter({ visible: true }).first()).toBeEnabled()
  expect(external).toEqual([])
})

test('减少动态效果：原导航和直接进入合成画面编辑器仍可用', async ({ page }) => {
  const external = await signedIn(page)
  await page.setViewportSize(widths[0])
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await goto(page, '/overview')
  await expect(overview(page)).toBeVisible()
  const durations = await refresh(page).evaluate(el => {
    const s = getComputedStyle(el)
    return `${s.transitionDuration},${s.animationDuration}`.split(',').map(x => parseFloat(x))
  })
  expect(durations.every(n => n === 0)).toBe(true)
  const navigation = page.locator('#rail-primary-nav')
  await navigation.getByRole('link', { name: '可视化', exact: true }).press('Enter')
  await expect(page).toHaveURL(/#\/screens$/)
  await expect(main(page).getByRole('heading', { name: '画面管理', exact: true })).toBeAttached()
  const writes: string[] = []
  page.on('request', request => {
    if (!['GET', 'HEAD', 'OPTIONS'].includes(request.method()) && new URL(request.url()).pathname.includes('/draft')) writes.push(request.method())
  })
  await goto(page, '/screens/' + loadRuntime().screenId + '/edit')
  await expect(page.locator('.scene-editor .canvas-stage canvas').first()).toBeVisible()
  expect(writes).toEqual([])
  expect(external).toEqual([])
})
