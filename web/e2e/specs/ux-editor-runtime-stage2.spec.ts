import { expect, test, type Locator, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

async function insideViewport(locator: Locator) {
  return locator.evaluate((el) => {
    const box = el.getBoundingClientRect()
    return box.width > 0 && box.height > 0 && box.left >= -1 && box.top >= -1
      && box.right <= document.documentElement.clientWidth + 1
      && box.bottom <= document.documentElement.clientHeight + 1
  })
}

async function editorPixels(canvas: Locator) {
  return canvas.evaluate((el: HTMLCanvasElement) => {
    const context = el.getContext('2d')!
    const view = el.getBoundingClientRect()
    const drawing = el.closest('.canvas-sizer')!.getBoundingClientRect()
    return [[.4, .45], [.73, .73]].map(([x, y]) => [...context.getImageData(
      Math.floor((drawing.x + drawing.width * x! - view.x) * el.width / view.width),
      Math.floor((drawing.y + drawing.height * y! - view.y) * el.height / view.height),
      1, 1).data])
  })
}

async function authenticate(page: Page) {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  return rt
}

function syntheticScreens(rt: ReturnType<typeof loadRuntime>) {
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(rt.baseURL + '/api/v1' + path, {
      method, headers: { Origin: rt.baseURL, Cookie: 'session=' + rt.session, 'X-CSRF-Token': rt.csrf,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    expect(response.ok, method + ' ' + path).toBe(true)
    return (await response.json()).data
  }
  const publish = async (slug: string, objects: unknown[], width: number, height: number) => {
    const doc = await api('/screens', 'POST', { name: slug, slug, mode: 'editable' })
    const path = '/screens/' + doc.id
    const scene = { schemaVersion: 1, mode: 'editable', layers: [{ id: 'main' }], assets: [],
      canvas: { width, height, background: '#ffffff', fit: 'none', align: 'top-left', overflow: 'auto' }, objects }
    await api(path + '/draft', 'PUT', { expectedVersion: doc.version, scene })
    await api(path + '/publish', 'POST', { expectedVersion: doc.version + 1, confirmWarnings: true })
    return api(path)
  }
  return { api, publish }
}

test('编辑器四档布局保留一个保存入口、诚实状态及键盘绘图与工程像素', async ({ page }, info) => {
  const rt = await authenticate(page)
  const { api, publish } = syntheticScreens(rt)
  const fixture = await publish('ux-editor-' + info.project.name + '-' + Date.now().toString(36), [
    { id: 'backplate', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 0, 0],
      geometry: { width: 800, height: 600 }, style: { fill: '#ffffff' }, bindings: [], actions: [] },
    { id: 'box', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 200, 200],
      geometry: { width: 320, height: 180 }, style: { fill: '#2f6fed' }, bindings: [], actions: [] },
  ], 800, 600)
  await page.setViewportSize({ width: 1920, height: 1080 })
  await page.goto(rt.baseURL + '/#/screens/' + fixture.id + '/edit')
  const header = page.locator('.scada-editor-bar')
  const save = header.getByRole('button', { name: '保存草稿', exact: true })
  const publisher = header.getByRole('button', { name: '发布草稿', exact: true })
  const draftSwitch = header.getByRole('button', { name: '切换已打开画面' })
  const state = header.locator('.editor-state')
  const tools = page.getByRole('toolbar', { name: '组态编辑工具条' })
  const canvas = page.locator('.canvas-sizer canvas')
  await expect(canvas).toBeVisible()
  await expect(state).toContainText('已发布')
  await expect(save).toHaveCount(1)
  await expect(save).toBeEnabled()
  await expect(publisher).toBeEnabled()
  for (const viewport of [
    { width: 1920, height: 1080 },
    { width: 1280, height: 720 },
    { width: 820, height: 900 },
    { width: 390, height: 844 },
  ]) {
    await page.setViewportSize(viewport)
    expect(await insideViewport(save), '保存入口在 ' + viewport.width).toBe(true)
    expect(await insideViewport(draftSwitch), '文档入口在 ' + viewport.width).toBe(true)
    expect(await insideViewport(state), '草稿状态在 ' + viewport.width).toBe(true)
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
    expect(await insideViewport(page.locator('.editor-status').getByRole('button', { name: /^警告/ }))).toBe(true)
    await expect(page.locator('.editor-status [role="status"]')).not.toContainText(/坐标|X /)
    await expect.poll(() => editorPixels(canvas)).toEqual([[47, 111, 237, 255], [255, 255, 255, 255]])

    const help = tools.getByLabel('编辑器操作说明')
    const ruler = tools.getByRole('button', { name: '标尺', exact: true })
    await help.focus()
    // Undo and redo remain disabled on this untouched fixture. The next
    // enabled button follows help both in the DOM and on the next visual row.
    await page.keyboard.press('Tab')
    await expect(ruler).toBeFocused()
    const a = (await help.boundingBox())!, b = (await ruler.boundingBox())!
    expect(b.y > a.y + 4 || (Math.abs(b.y - a.y) <= 4 && b.x > a.x)).toBe(true)
  }

  const preview = header.getByRole('button', { name: '预览发布快照', exact: true })
  await preview.focus()
  await page.keyboard.press('Enter')
  const dialog = page.getByRole('dialog', { name: '画面预览' })
  await expect(dialog).toBeVisible()
  await expect(dialog.locator('[data-preview-source]')).toContainText('已发布快照')
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)

  // Actual, isolated save: capture the revision during an ordinary pending
  // request, then allow that request to reach the server and verify readback.
  let writes = 0
  let release!: () => void
  const resume = new Promise<void>(resolve => { release = resolve })
  await page.route('**/api/v1/screens/' + fixture.id + '/draft', async route => {
    if (route.request().method() !== 'PUT') return route.fallback()
    writes++
    await resume
    await route.continue()
  })
  await header.getByRole('checkbox', { name: '自动保存草稿' }).uncheck()
  await tools.getByRole('button', { name: '矩形', exact: true }).press('Enter')
  await page.locator('.placement-overlay').click()
  await expect(state).toContainText('未保存')
  await expect(state).toContainText('已发布')
  await expect(publisher).toBeDisabled()
  await expect(save).toBeEnabled()
  expect(writes).toBe(0)
  try {
    await save.press('Enter')
    await expect.poll(() => writes).toBe(1)
    await expect(state).toContainText('处理中')
    await expect(save).toBeDisabled()
    await expect(publisher).toBeDisabled()
  } finally { release() }
  await expect(state).not.toContainText('处理中')
  await expect(state).not.toContainText('未保存')
  await expect(save).toBeEnabled()
  const readback = await api('/screens/' + fixture.id)
  expect(readback.version).toBe(fixture.version + 1)
  expect(readback.publishedVersionId).toBe(fixture.publishedVersionId)
  expect(writes).toBe(1)
})

test.describe('粗指针只读运行', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, deviceScaleFactor: 2, reducedMotion: 'reduce' })

  test('初始可发现的小工具不改变真实画布、邻近图元命中或只读导航', async ({ page }, info) => {
    const rt = await authenticate(page)
    const { publish } = syntheticScreens(rt)
    const slug = 'ux-tool-' + info.project.name + '-' + Date.now().toString(36)
    const target = await publish(slug + '-target', [], 390, 844)
    const source = await publish(slug, [
      // A full-size backplate keeps the runtime content bounds at the
      // published page origin rather than optimizing to the target rect.
      { id: 'backplate', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 0, 0],
        geometry: { width: 390, height: 844 }, style: { fill: '#ffffff' }, bindings: [], actions: [] },
      { id: 'window-control-neighbor', type: 'rect', layerId: 'main',
      transform: [1, 0, 0, 1, 255, 705], geometry: { width: 70, height: 70 }, style: { fill: '#1565c0' }, bindings: [],
      actions: [{ type: 'navigate', trigger: 'click', targetScreenId: target.id }] }], 390, 844)
    const navigation: Array<{ object: string | null; version: string | null; trigger: string | null }> = []
    page.on('request', request => {
      const url = new URL(request.url())
      if (url.pathname === '/api/v1/runtime/' + source.slug + '/navigation') navigation.push({
        object: url.searchParams.get('objectId'), version: url.searchParams.get('version'), trigger: url.searchParams.get('trigger'),
      })
    })
    await page.goto(rt.baseURL + '/view/' + source.slug)
    const viewer = page.locator('.runtime-scene')
    const overlay = viewer.locator('.view-controls')
    const toggle = viewer.getByRole('button', { name: '视图工具' })
    const group = viewer.getByRole('group', { name: '运行视图控制' })
    const canvasHost = viewer.locator('.viewer .canvas').first()
    const canvas = canvasHost.locator('canvas').first()
    await expect(canvas).toBeVisible()
    // Map the page's published coordinates into the actual, potentially
    // windowed Leafer raster. A rect can be translated within this host.
    const readWorld = [[286, 741], [8, 8]] as const
    const pixel = () => canvas.evaluate((node: HTMLCanvasElement, points) => {
      const raster = node.getBoundingClientRect()
      const drawing = node.closest('.canvas')!.getBoundingClientRect()
      const context = node.getContext('2d')!
      return points.map(([x, y]) => {
        const px = Math.floor((drawing.x + (x / 390) * drawing.width - raster.x) * node.width / raster.width)
        const py = Math.floor((drawing.y + (y / 844) * drawing.height - raster.y) * node.height / raster.height)
        return px >= 0 && px < node.width && py >= 0 && py < node.height
          ? [...context.getImageData(px, py, 1, 1).data] : null
      })
    }, readWorld)
    await expect.poll(pixel).toEqual([[21, 101, 192, 255], [255, 255, 255, 255]])
    await expect(overlay).toHaveCSS('opacity', '1')
    await expect(overlay).toHaveCSS('transition-duration', '0s')
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect((await toggle.boundingBox())!.height).toBeGreaterThanOrEqual(40)
    const before = await canvas.boundingBox()

    await toggle.tap()
    await expect(group).toBeVisible()
    await expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(await insideViewport(overlay)).toBe(true)
    const less = group.getByRole('button', { name: '缩小' })
    await toggle.focus()
    await page.keyboard.press('Tab')
    await expect(less).toBeFocused()
    await expect(less).toHaveCSS('outline-width', '2px')
    await less.press('Escape')
    await expect(toggle).toBeFocused()
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await expect(group).toBeHidden()

    await toggle.tap()
    await expect(group).toBeVisible()
    expect(await canvas.boundingBox()).toEqual(before)
    await expect.poll(pixel).toEqual([[21, 101, 192, 255], [255, 255, 255, 255]])
    expect(navigation).toEqual([])
    const drawing = (await canvasHost.boundingBox())!
    const control = (await overlay.boundingBox())!
    const hit = { x: drawing.x + drawing.width * 286 / 390, y: drawing.y + drawing.height * 741 / 844 }
    expect(hit.y).toBeLessThan(control.y - 8)
    const padding = { x: control.x + 2, y: control.y + control.height / 2 }
    expect(await page.evaluate((points) => points.map(({ x, y }) =>
      Boolean(document.elementFromPoint(x, y)?.closest('.viewer'))), [hit, padding])).toEqual([true, true])
    await page.touchscreen.tap(hit.x, hit.y)
    await expect(page).toHaveURL(new RegExp('/view/' + target.slug + '\\?version=' + target.publishedVersionId + '$'))
    // A single-click-only object uses the original, unqualified route.
    // Explicit trigger values are reserved for disambiguating two actions.
    expect(navigation).toEqual([{ object: 'window-control-neighbor', version: source.publishedVersionId, trigger: null }])
    await expect(page.getByRole('button', { name: '保存草稿', exact: true })).toHaveCount(0)
  })
})
