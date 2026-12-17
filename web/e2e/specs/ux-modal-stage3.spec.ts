import { expect, test, type Locator, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'
import { appearanceKey } from '../../src/shared/presentation/appearance'

const designs = ['blueprint', 'grove', 'aurora', 'folio', 'graphite']
const modes = ['light', 'dark']
const sizes = [{ width: 1920, height: 1080 }, { width: 1280, height: 720 }, { width: 390, height: 844 }]
const source = () => loadRuntime()
const go = (page: Page, path: string) => page.goto(source().baseURL + '/#' + path, { waitUntil: 'domcontentloaded' })
const editorPath = () => '/screens/' + source().screenId + '/edit'
function draftWrites(page: Page) {
  const writes: string[] = []
  page.on('request', r => {
    if (!['GET', 'HEAD', 'OPTIONS'].includes(r.method()) && new URL(r.url()).pathname.includes('/draft')) writes.push(r.method())
  })
  return writes
}

test.beforeEach(async ({ page }) => {
  const origin = new URL(source().baseURL).origin
  expect(new URL(origin).hostname).toBe('127.0.0.1')
  await page.context().addCookies([{ name: 'session', value: source().session, domain: '127.0.0.1', path: '/' }])
  await page.context().route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin === origin || url.protocol === 'data:' || url.protocol === 'blob:') return route.fallback()
    return route.abort('blockedbyclient')
  })
})

async function nativeModal(dialog: Locator) {
  await expect(dialog).toBeVisible()
  expect(await dialog.evaluate(el => el instanceof HTMLDialogElement && el.open && el.matches(':modal'))).toBe(true)
}

async function preset(dialog: Locator, size: 'small' | 'medium' | 'large') {
  const widths = { small: 420, medium: 600, large: 920 }
  await expect(dialog).toHaveAttribute('data-modal-size', size)
  const measured = await dialog.evaluate(el => parseFloat(getComputedStyle(el).getPropertyValue('--app-modal-width')))
  expect(measured, size + ' preset card cap').toBe(widths[size])
}

async function bounded(card: Locator, viewport: { width: number; height: number }) {
  const box = await card.boundingBox()
  expect(box).not.toBeNull()
  expect(box!.x).toBeGreaterThanOrEqual(-1)
  expect(box!.y).toBeGreaterThanOrEqual(-1)
  expect(box!.x + box!.width).toBeLessThanOrEqual(viewport.width + 1)
  expect(box!.y + box!.height).toBeLessThanOrEqual(viewport.height + 1)
}

async function paint(locator: Locator, ring = false) {
  return locator.evaluate(async (node, outline) => {
    const context = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!
    const decode = (color: string) => {
      context.clearRect(0, 0, 1, 1)
      context.fillStyle = 'transparent'
      context.fillStyle = color
      context.fillRect(0, 0, 1, 1)
      const rgba = context.getImageData(0, 0, 1, 1).data
      return [rgba[0], rgba[1], rgba[2], rgba[3] / 255]
    }
    const over = (upper: number[], under: number[]) => {
      const alpha = upper[3] + under[3] * (1 - upper[3])
      return alpha ? [0, 1, 2].map(i => (upper[i] * upper[3] + under[i] * under[3] * (1 - upper[3])) / alpha).concat(alpha) : [0, 0, 0, 0]
    }
    const chain: Element[] = []
    for (let current: Element | null = node; current; current = current.parentElement) chain.push(current)
    chain.forEach(el => void getComputedStyle(el).backgroundColor)
    const transitions = new Set(chain.flatMap(el => el.getAnimations()).filter(a =>
      a instanceof CSSTransition && /color|opacity|background/.test(a.transitionProperty)))
    await Promise.allSettled([...transitions].map(a => a.finished))

    const selected = getComputedStyle(node), levels: number[][] = []
    let solid = Number(selected.opacity) === 1
    for (let el: Element | null = outline && parseFloat(selected.outlineOffset) >= 0 ? node.parentElement : node; el; el = el.parentElement) {
      const css = getComputedStyle(el)
      solid &&= css.backgroundImage === 'none' && Number(css.opacity) === 1
      const rgba = decode(css.backgroundColor)
      levels.push(rgba)
      if (rgba[3] === 1) break
    }
    const background = levels.reduceRight((below, layer) => over(layer, below), [255, 255, 255, 1])
    const foreground = over(decode(outline ? selected.outlineColor : selected.color), background)
    const light = (rgb: number[]) => [0.2126, 0.7152, 0.0722].reduce((result, weight, i) => {
      const c = rgb[i] / 255
      return result + weight * (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
    }, 0)
    const a = light(foreground), b = light(background)
    return { solid, ratio: (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
      focus: node.matches(':focus-visible'), outline: selected.outlineStyle, width: parseFloat(selected.outlineWidth) }
  }, ring)
}

test('A17 画面设置三屏宽与五主题日夜：文本、真焦点、边界、合法遮罩和减少动态', async ({ page }) => {
  test.setTimeout(100_000)
  const writes = draftWrites(page)
  await go(page, editorPath())
  const opener = page.locator('.doc-tab-settings')
  const dialog = page.getByRole('dialog', { name: '画面设置', exact: true })
  const card = dialog.locator(':scope > .modal-card')
  const width = dialog.getByRole('spinbutton', { name: '画布宽度', exact: true })
  const height = dialog.getByRole('spinbutton', { name: '画布高度', exact: true })
  const cancel = dialog.getByRole('button', { name: '取消', exact: true })
  const heading = dialog.getByRole('heading', { name: '画面设置', exact: true })
  const apply = dialog.getByRole('button', { name: '应用', exact: true })
  for (const viewport of sizes) {
    await page.setViewportSize(viewport)
    await opener.press('Enter')
    await nativeModal(dialog)
    await preset(dialog, 'small')
    await expect(width).toBeFocused()
    await page.keyboard.press('Tab')
    await expect(height).toBeFocused()
    await page.keyboard.press('Shift+Tab')
    await expect(width).toBeFocused()
    await opener.evaluate(el => (el as HTMLElement).focus())
    await expect(width).toBeFocused()
    for (const design of designs) for (const mode of modes) {
      await page.evaluate(({ key, value }) => {
        localStorage.setItem(key, value)
        dispatchEvent(new StorageEvent('storage', { key, newValue: value, storageArea: localStorage }))
      }, { key: appearanceKey, value: design + ':' + mode })
      await expect(page.locator('html')).toHaveAttribute('data-ui-theme', design)
      await expect(page.locator('html')).toHaveAttribute('data-ui-mode', mode)
      const label = `${viewport.width}px ${design}/${mode}`
      const [title, button, ring] = await Promise.all([paint(heading), paint(apply), paint(width, true)])
      for (const text of [title, button]) {
        expect(text.solid, label + ' text on a plain surface').toBe(true)
        expect(text.ratio, label + ' text').toBeGreaterThanOrEqual(4.5)
      }
      expect(ring, label + ' actual keyboard focus').toMatchObject({ solid: true, focus: true, outline: 'solid' })
      expect(ring.width, label + ' outline width').toBeGreaterThanOrEqual(2)
      expect(ring.ratio, label + ' outline ratio').toBeGreaterThanOrEqual(3)
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(viewport.width + 1)
    }
    await bounded(card, viewport)
    expect((await card.boundingBox())!.width).toBeLessThanOrEqual(421)
    await bounded(cancel, viewport)
    await expect(cancel).toBeInViewport({ ratio: 1 })
    await expect(apply).toBeInViewport({ ratio: 1 })
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(opener).toBeFocused()
  }

  await page.setViewportSize(sizes[0])
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await opener.press('Enter')
  await nativeModal(dialog)
  const reduced = await dialog.evaluate(el => [getComputedStyle(el), getComputedStyle(el, '::backdrop'), getComputedStyle(el.querySelector(':scope > .modal-card')!)]
    .flatMap(s => (s.animationDuration + ',' + s.transitionDuration).split(',').map(parseFloat)))
  expect(reduced.every(duration => duration === 0)).toBe(true)
  const point = (await heading.boundingBox())!
  await page.mouse.move(point.x + point.width / 2, point.y + point.height / 2)
  await page.mouse.down()
  await page.mouse.move(8, 8)
  await page.mouse.up()
  await nativeModal(dialog) // inside → outside drag cannot masquerade as a backdrop click.
  await page.mouse.click(8, 8) // both pointer edges are genuinely on the backdrop.
  await expect(dialog).toBeHidden()
  await expect(opener).toBeFocused()
  expect(writes).toEqual([])
})

test('A03/A04 原生嵌套：窄屏底栏、Tab/反向边界、逐层 Escape 与非模态反例', async ({ page }) => {
  const writes = draftWrites(page)
  await page.setViewportSize(sizes[1])
  await go(page, editorPath())
  await page.locator('.object-row[data-object-id="box"]').click()
  const inspector = page.getByRole('complementary', { name: '检查器' })
  const entry = inspector.getByRole('group', { name: '图元颜色' }).getByRole('button', { name: '绑定填充颜色', exact: true })
  await entry.press('Enter')
  // Use an explicit HTML locator because a lower native modal becomes inert.
  const outer = page.locator('dialog[aria-label="数据绑定"]')
  await nativeModal(outer)
  await preset(outer, 'large')
  expect((await outer.locator(':scope > .modal-card').boundingBox())!.width).toBeLessThanOrEqual(921)
  await expect(outer.getByRole('button', { name: '关闭数据绑定' })).toBeFocused()
  const picker = outer.getByRole('button', { name: '测点选择', exact: true })
  await picker.press('Enter')
  const inner = page.getByRole('dialog', { name: '点位选择', exact: true })
  await nativeModal(inner)
  // This legacy picker has its own .chooser widths, not a direct .modal-card.
  await preset(inner, 'large')
  expect(await page.locator('dialog:modal').count()).toBe(2)
  const safe = inner.getByRole('button', { name: '关闭点位选择' })
  await expect(safe).toBeFocused()
  await picker.evaluate(el => (el as HTMLElement).focus())
  await expect(safe).toBeFocused()
  for (const [width, height] of [[360, 640], [390, 844]]) {
    const viewport = { width, height }
    await page.setViewportSize(viewport)
    await bounded(inner.locator('.chooser'), viewport)
    await bounded(inner.getByRole('button', { name: '取消', exact: true }), viewport)
    await expect(inner.getByRole('button', { name: '取消', exact: true })).toBeInViewport({ ratio: 1 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width + 1)
  }
  for (const key of ['Tab', 'Shift+Tab']) {
    for (let i = 0; i < 7; i++) {
      await page.keyboard.press(key)
      // Native dialog may legitimately yield focus to browser chrome (no
      // active in-document element), but never to the background/parent form.
      expect(await inner.evaluate(dialog => {
        const active = document.activeElement
        return !active || active === document.body || active === document.documentElement || dialog.contains(active)
      }), key).toBe(true)
    }
  }
  await safe.focus()
  await page.keyboard.press('Escape')
  await expect(inner).toBeHidden()
  await nativeModal(outer)
  await expect(picker).toBeFocused()
  await page.setViewportSize(sizes[1])
  await page.keyboard.press('Escape')
  await expect(outer).toBeHidden()
  await expect(entry).toBeFocused()
  expect(writes).toEqual([])

  await go(page, '/overview')
  const appearance = page.getByRole('button', { name: '外观设置', exact: true })
  await appearance.press('Enter')
  const popover = page.locator('#appearance-menu')
  await expect(popover).toBeVisible()
  expect(await popover.evaluate(el => el.matches(':popover-open') && !el.matches(':modal'))).toBe(true)
  const behind = page.locator('a.overview-stat').first()
  await behind.focus()
  await expect(behind).toBeFocused()
})

test('A18 仅模拟在途恢复：阻止关闭和重复提交，错误回到安全可重试状态', async ({ page }) => {
  await page.setViewportSize(sizes[1])
  const id = 'a'.repeat(32)
  const requests: unknown[] = []
  let release: () => void = () => {}
  const deferred = new Promise<void>(resolve => { release = resolve })
  await page.route('**/api/v1/backups', route => route.fulfill({ json: { data: { total: 1, items: [{
    id, status: 'completed', kind: 'full', createdMs: 1800000000000, sizeBytes: 128,
  }] } } }))
  await page.route(url => /^\/api\/v1\/backups\/[^/]+\/restore$/.test(url.pathname), async route => {
    if (!new URL(route.request().url()).pathname.endsWith('/' + id + '/restore')) return route.abort()
    requests.push(route.request().postDataJSON())
    await deferred
    await route.fulfill({ status: 409, json: { error: { message: '合成恢复请求被拒绝' } } })
  })
  try {
    await go(page, '/settings/backup')
    const opener = page.getByRole('button', { name: '恢复到新目录', exact: true })
    await opener.press('Enter')
    const dialog = page.getByRole('dialog', { name: '恢复备份到新目录', exact: true })
    await nativeModal(dialog)
    await preset(dialog, 'medium')
    expect((await dialog.locator(':scope > .modal-card').boundingBox())!.width).toBeCloseTo(600, 0)
    const close = dialog.getByRole('button', { name: '关闭', exact: true })
    await expect(close).toBeFocused()
    await dialog.getByRole('textbox', { name: /恢复目标目录/ }).fill('/synthetic-gate/never-written')
    await dialog.getByRole('checkbox', { name: /我已停止应用/ }).check()
    await dialog.getByRole('button', { name: '确认恢复', exact: true }).press('Enter')
    await expect.poll(() => requests.length).toBe(1)
    await expect(dialog.getByRole('button', { name: '提交中…', exact: true })).toBeDisabled()
    await expect(close).toBeDisabled()
    await page.keyboard.press('Escape')
    await nativeModal(dialog)
    await page.mouse.click(8, 8)
    await nativeModal(dialog)
    await page.keyboard.press('Enter')
    expect(requests).toEqual([{ destination: '/synthetic-gate/never-written', confirmStopped: true }])
    release()
    await expect(dialog.getByRole('alert')).toBeVisible()
    await expect(dialog.getByRole('button', { name: '确认恢复', exact: true })).toBeEnabled()
    await dialog.getByRole('button', { name: '取消', exact: true }).press('Escape')
    await expect(dialog).toBeHidden()
    await expect(opener).toBeFocused()
  } finally {
    release()
  }
})

test('绑定弹窗关闭遇到桌面布局未更新时仍返回原按钮', async ({ page }) => {
  await page.addInitScript(() => {
    const state = { blockedWidth: 0 }
    ;(window as unknown as { __resizeTurn: typeof state }).__resizeTurn = state
    window.addEventListener('resize', event => {
      if (window.innerWidth === state.blockedWidth) event.stopImmediatePropagation()
    }, true)
  })
  const writes = draftWrites(page)
  await page.setViewportSize(sizes[1])
  await go(page, editorPath())
  await page.locator('.object-row[data-object-id="box"]').click()
  const entry = page.getByRole('complementary', { name: '检查器' })
    .getByRole('button', { name: '绑定填充颜色', exact: true })
  const original = await entry.elementHandle()
  await entry.press('Enter')
  const outer = page.locator('dialog[aria-label="数据绑定"]')
  await nativeModal(outer)
  await page.setViewportSize(sizes[2])
  await expect(page.locator('#editor-panel-right')).toBeHidden()
  expect(await original!.evaluate(node => node.isConnected && !node.getClientRects().length)).toBe(true)

  // Reproduce Escape reaching the already-wide viewport one render before
  // the editor processes the resize. Only this browser test defers the event;
  // dialog closing, Vue rendering and focus restoration are real.
  await outer.evaluate((dialog, wide) => {
    const state = (window as unknown as { __resizeTurn: { blockedWidth: number } }).__resizeTurn
    state.blockedWidth = wide
    dialog.addEventListener('cancel', () => {
      requestAnimationFrame(() => {
        state.blockedWidth = 0
        window.dispatchEvent(new Event('resize'))
      })
    }, { once: true, capture: true })
  }, sizes[1].width)
  await page.setViewportSize(sizes[1])
  expect(await original!.evaluate(node => ({width:window.innerWidth, originalConnected:node.isConnected, visible:node.getClientRects().length>0}))).toEqual({width:sizes[1].width, originalConnected:true, visible:false})
  await page.keyboard.press('Escape')
  await expect(outer).toBeHidden()
  await expect(entry).toBeVisible()
  await expect.poll(() => original!.evaluate(node => ({
    activeTag: document.activeElement?.tagName,
    activeLabel: document.activeElement?.getAttribute('aria-label'),
    originalConnected: node.isConnected,
    originalVisible: node.getClientRects().length > 0,
    originalFocused: document.activeElement === node,
  })), { timeout: 3000 }).toEqual({
    activeTag: 'BUTTON', activeLabel: '绑定填充颜色',
    originalConnected: true, originalVisible: true, originalFocused: true,
  })
  expect(writes).toEqual([])
})
