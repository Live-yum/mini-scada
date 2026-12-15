import { expect, test, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

const designs = ['blueprint', 'grove', 'aurora', 'folio', 'graphite']
const menu = (page: Page) => page.getByRole('dialog', { name: '界面外观' })
const toggle = (page: Page) => page.getByRole('button', { name: '外观设置', exact: true })
const choose = async (page: Page, name: string) => {
  const radio = menu(page).locator('input[value="' + name + '"]')
  await radio.check()
  await expect(radio).toBeChecked()
}
async function assertTheme(page: Page, theme: string, mode: string) {
  await expect(page.locator('html')).toHaveAttribute('data-ui-theme', theme)
  await expect(page.locator('html')).toHaveAttribute('data-ui-mode', mode)
  await expect(page.locator('html')).toHaveCSS('color-scheme', mode)
}

test('五种主题均支持日夜切换，控件可读且跨标签页同步', async ({ page, context }) => {
  test.setTimeout(100_000)
  const rt = loadRuntime()
  const errors: string[] = []
  page.on('pageerror', e => errors.push(e.message))
  await page.goto(rt.baseURL + '/#/overview')
  await expect(page.locator('.auth-card')).toBeVisible()
  await toggle(page).click()
  await choose(page, 'dark')
  await page.keyboard.press('Escape')
  await expect(menu(page)).toBeHidden()
  await context.addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.reload()
  await expect(page.locator('.overview-hero')).toBeVisible()
  await assertTheme(page, 'blueprint', 'dark')
  const peer = await context.newPage()
  await peer.goto(rt.baseURL + '/#/settings/general')
  await expect(peer.locator('.app-shell')).toBeVisible()
  await toggle(page).click()
  const seen = new Set<string>()
  for (const theme of designs) {
    await choose(page, theme)
    for (const mode of ['light', 'dark']) {
      await choose(page, mode)
      await assertTheme(page, theme, mode)
      await assertTheme(peer, theme, mode)
      const report = await page.evaluate(() => {
        const root = getComputedStyle(document.documentElement)
        const lum = (hex: string) => {
          if (hex.length === 4) hex = '#' + [...hex.slice(1)].map(c => c + c).join('')
          const rgb = [1, 3, 5].map(i => Number.parseInt(hex.slice(i, i + 2), 16) / 255)
            .map(n => n <= 0.04045 ? n / 12.92 : ((n + 0.055) / 1.055) ** 2.4)
          return rgb[0] * 0.2126 + rgb[1] * 0.7152 + rgb[2] * 0.0722
        }
        const value = (key: string) => root.getPropertyValue('--' + key).trim()
        const contrast = (a: string, b: string) => {
          const x = lum(value(a)), y = lum(value(b))
          return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
        }
        const dialog = document.querySelector('#appearance-menu')!
        return {
          pair: value('c-panel') + ':' + value('c-primary'),
          contrast: Math.min(contrast('c-text', 'c-panel'), contrast('c-muted', 'c-panel'), contrast('c-primary', 'c-panel'),
            contrast('c-primary', 'c-primary-soft'), contrast('ui-on-accent', 'c-primary'),
            ...['ok', 'bad', 'warn'].map(t => contrast('c-' + t, 'c-' + t + '-soft'))),
          overflow: dialog.scrollWidth - dialog.clientWidth,
          background: getComputedStyle(dialog).backgroundColor,
          expected: getComputedStyle(document.querySelector('.nav-secondary') ?? document.querySelector('.overview-stat')!).backgroundColor,
        }
      })
      expect(report.contrast, theme + ':' + mode).toBeGreaterThanOrEqual(4.5)
      expect(report.overflow).toBeLessThanOrEqual(1)
      expect(report.background).toBe(report.expected)
      seen.add(report.pair)
    }
  }
  expect(seen.size).toBe(10)
  await page.reload()
  await assertTheme(page, 'graphite', 'dark')
  await toggle(page).click()
  await page.emulateMedia({ colorScheme: 'light' })
  await choose(page, 'system')
  await assertTheme(page, 'graphite', 'light')
  await page.emulateMedia({ colorScheme: 'dark' })
  await assertTheme(page, 'graphite', 'dark')
  await menu(page).getByRole('button', { name: '恢复默认' }).click()
  await assertTheme(page, 'blueprint', 'light')
  await assertTheme(peer, 'blueprint', 'light')
  await page.keyboard.press('Escape')
  await expect(menu(page)).toBeHidden()
  expect(errors).toEqual([])
  console.log('[appearance] 5 themes x 2 modes; tested pairs >=4.5:1, cross-tab, reload, OS, reset PASS')
})

test('窄屏用键盘切换，浏览器限制保存时仍可用', async ({ page }) => {
  const rt = loadRuntime()
  await page.setViewportSize({width: 360, height: 640})
  await page.addInitScript(() => {
    const set = Storage.prototype.setItem
    Storage.prototype.setItem = function (key, value) {
      if (key === 'mini-scada.appearance.v1') throw new DOMException('quota', 'QuotaExceededError')
      return set.call(this, key, value)
    }
  })
  await page.goto(rt.baseURL + '/#/overview')
  await toggle(page).focus()
  await page.keyboard.press('Enter')
  const dialog = menu(page)
  await expect(dialog).toBeVisible()
  await dialog.locator('input[value="light"]').focus()
  await page.keyboard.press('ArrowRight')
  await assertTheme(page, 'blueprint', 'dark')
  await expect(dialog.getByRole('status')).toContainText('仅当前页面生效')
  await dialog.locator('input[value="blueprint"]').focus()
  await page.keyboard.press('ArrowDown')
  await assertTheme(page, 'grove', 'dark')
  await expect(dialog).toBeInViewport({ratio: 1})
  expect(await dialog.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  await page.keyboard.press('Escape')
  await expect(toggle(page)).toBeFocused()
  await page.reload()
  await assertTheme(page, 'blueprint', 'light')
})

test('编辑器换肤不写草稿、不丢未保存设置，也不改已发布画面的像素', async ({ page, context }) => {
  test.setTimeout(70_000)
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(rt.baseURL + '/api/v1' + path, {
      method,
      headers: {
        Origin: rt.baseURL, Cookie: 'session=' + rt.session,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf }),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    expect(response.ok, method + ' ' + path + ': ' + response.status).toBeTruthy()
    return (await response.json()).data
  }
  const created = await api('/screens', 'POST', {
    name: '外观隔离验证', slug: 'skin-' + Date.now().toString(36), mode: 'editable',
  })
  const root = '/screens/' + created.id
  const draft = root + '/draft'
  const original = {
    schemaVersion: 1, mode: 'editable', canvas: { width: 800, height: 480, background: '#223355', fit: 'contain', align: 'center', overflow: 'hidden' },
    layers: [{ id: 'main' }], assets: [],
    objects: [{ id: 'anchor', type: 'rect', layerId: 'main', z: 0, transform: [1, 0, 0, 1, 25, 40],
      geometry: { width: 80, height: 40 }, style: { fill: '#0077bb' }, bindings: [], actions: [] }],
  }
  await api(draft, 'PUT', { expectedVersion: created.version, scene: original })
  const width = async (tab: Page, from: number, to?: number) => {
    await tab.getByRole('button', { name: '画面设置', exact: true }).click()
    const modal = tab.getByRole('dialog', { name: '画面设置', exact: true })
    const input = modal.getByRole('spinbutton', { name: '画布宽度', exact: true })
    await expect(input).toHaveValue(String(from))
    if (to !== undefined) await input.fill(String(to))
    await modal.getByRole('button', { name: to === undefined ? '取消' : '应用', exact: true }).click()
    await expect(modal).toHaveCount(0)
  }
  const before = await api(draft)
  const viewer = await context.newPage()
  const management: string[] = []
  viewer.on('request', request => {
    const path = new URL(request.url()).pathname
    if (path.startsWith('/api/v1/') && !path.startsWith('/api/v1/runtime/')) management.push(path)
  })
  await viewer.goto(rt.viewURL)
  const live = viewer.locator('.viewer .canvas canvas').first()
  await expect(live).toBeVisible()
  const pixel = () => live.evaluate((node: HTMLCanvasElement) => {
    // Center of the fixed blue rectangle in the synthetic published screen.
    const ctx = node.getContext('2d')
    return ctx && Array.from(ctx.getImageData(node.width * 0.45, node.height * 0.48, 1, 1).data)
  })
  await expect.poll(pixel).toEqual([47, 111, 237, 255])
  const originalCanvas = await live.elementHandle()
  await context.addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#' + root + '/edit')
  await expect(page.locator('.editor-center canvas').first()).toBeVisible()
  await page.getByRole('checkbox', { name: '自动保存草稿' }).uncheck()
  const writes: string[] = []
  page.on('request', request => {
    if (new URL(request.url()).pathname.endsWith(draft) && request.method() !== 'GET') writes.push(request.method())
  })
  await width(page, 800, 864)
  await toggle(page).click()
  await choose(page, 'folio')
  await choose(page, 'dark')
  await assertTheme(page, 'folio', 'dark')
  await assertTheme(viewer, 'folio', 'dark')
  await page.keyboard.press('Escape')
  const activeTab = page.locator('.bottom-tabs button.active').first()
  await expect(activeTab).toBeVisible()
  expect(await activeTab.evaluate(el => {
    const style = getComputedStyle(el)
    const sample = document.createElement('span')
    sample.style.color = 'var(--ui-on-accent)'
    el.append(sample)
    const expected = getComputedStyle(sample).color
    sample.remove()
    return style.color === expected
  })).toBe(true)
  await width(page, 864)
  expect(await api(draft)).toEqual(before)
  expect(writes).toEqual([])
  await expect(viewer.locator('.app-shell, .appearance-picker')).toHaveCount(0)
  expect(await live.evaluate((el, old) => el === old, originalCanvas)).toBe(true)
  expect(await pixel()).toEqual([47, 111, 237, 255])
  expect(management).toEqual([])
  console.log('[appearance] editor dirty state retained, 0 draft writes; live canvas identity & pixels stable')
})
