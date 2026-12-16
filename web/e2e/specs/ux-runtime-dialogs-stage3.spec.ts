import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('已发布画面的图元选择与测点抽屉使用真模态、背景隔离和安全返焦', async ({ page }) => {
  const rt = loadRuntime(), base = new URL(rt.baseURL)
  expect(base.hostname).toBe('127.0.0.1')
  const call = async (path: string, method: 'POST' | 'PUT', data: object) => {
    const response = await fetch(base.origin + '/api/v1' + path, {
      method, headers: { Origin: base.origin, Cookie: 'session=' + rt.session, 'X-CSRF-Token': rt.csrf, 'Content-Type': 'application/json' },
      body: JSON.stringify(data),
    })
    expect(response.ok, method + ' ' + path).toBe(true)
    return (await response.json()).data
  }
  const suffix = Date.now().toString(36)
  const source = await call('/connections', 'POST', { name: '模态验收合成数据 ' + suffix, protocol: 'simulator', options: {} })
  const code = 'MODAL-POINT-' + suffix
  const point = await call('/points', 'POST', { connectionId: source.id, code, name: '合成压力读数', type: 'float64', unit: 'kPa', scanMs: 250, source: { kind: 'constant', value: 42 }, historyMode: 'off' })
  await call(`/connections/${source.id}/start`, 'POST', {})
  const width = 800, height = 600
  const shape = (id: string, x: number, y: number, w: number, h: number, fill: string) => ({
    id, type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, x, y], geometry: { width: w, height: h }, style: { fill },
  })
  const publish = async (slug: string, objects: object[]) => {
    const drawing = await call('/screens', 'POST', { slug, name: slug, mode: 'editable' })
    const url = '/screens/' + drawing.id
    await call(url + '/draft', 'PUT', { expectedVersion: drawing.version, scene: {
      schemaVersion: 1, mode: 'editable', canvas: { width, height, fit: 'contain', align: 'center', background: '#ffffff' },
      layers: [{ id: 'main' }], objects, assets: [],
    } })
    await call(url + '/publish', 'POST', { expectedVersion: drawing.version + 1, confirmWarnings: true })
    return drawing
  }
  try {
    const backplate = { ...shape('backplate', 0, 0, width, height, '#ffffff'), actions: [], bindings: [] }
    const other = await publish('ux-dialog-target-' + suffix, [backplate])
    const target = await publish('ux-dialog-source-' + suffix, [backplate, {
      ...shape('readout', 200, 160, 180, 100, '#1565c0'),
      actions: [{ type: 'navigate', trigger: 'click', targetScreenId: other.id }],
      bindings: [{ property: 'fill', op: 'rangeColor', pointIds: [point.id], params: {
        ranges: [{ min: 40, max: 44, color: '#1565c0' }], defaultColor: '#556677', unknownColor: '#252525',
      }, badPolicy: 'placeholder' }],
    }])
    const token = await call(`/screens/${target.id}/tokens`, 'POST', { expiresInHours: 1 })
    const reads: Array<string | null> = [], wrong: string[] = []
    const prefix = '/api/v1/runtime/' + target.slug + '/'
    page.on('request', req => {
      const url = new URL(req.url())
      if (url.pathname === prefix + 'point') reads.push(url.searchParams.get('objectId'))
      if (url.pathname === prefix + 'navigation' || (url.pathname.startsWith('/api/v1/') &&
          !url.pathname.startsWith(prefix) && url.pathname !== '/api/v1/auth/me')) wrong.push(url.pathname)
    })
    await page.setViewportSize({ width: 390, height: 844 })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto(`${base.origin}/view/${target.slug}#token=${token.token}`, { waitUntil: 'domcontentloaded' })
    const root = page.locator('main.runtime')
    await expect(root).toHaveAttribute('data-connection', 'live')
    const picture = root.getByRole('img', { name: '组态画面' })
    await expect(picture.locator('canvas').first()).toBeVisible()
    const pick = async () => {
      const box = (await picture.boundingBox())!
      await page.mouse.click(box.x + box.width * 280 / width, box.y + box.height * 200 / height)
    }
    const choice = page.getByRole('dialog', { name: '选择图元操作' })
    await pick()
    await expect(choice).toHaveAttribute('data-modal-size', 'small')
    await expect(choice.getByRole('button', { name: '取消' })).toBeFocused()
    expect(await choice.evaluate(el => el.matches(':modal'))).toBe(true)
    expect(await root.locator('.view-toggle').evaluate(el => {
      (el as HTMLElement).focus()
      return document.activeElement === el
    })).toBe(false)
    // When a selection begins inside the card, releasing on backdrop is not a dismissal.
    const heading = (await choice.getByRole('heading').boundingBox())!
    await page.mouse.move(heading.x + 5, heading.y + 6)
    await page.mouse.down()
    await page.mouse.move(4, 4)
    await page.mouse.up()
    await expect(choice).toBeVisible()
    await page.mouse.click(4, 4)
    await expect(choice).toHaveCount(0)
    await expect(root).toBeFocused()
    expect(reads).toEqual([])
    expect(wrong).toEqual([])

    await pick()
    await expect(choice.getByRole('button', { name: '取消' })).toBeFocused()
    await page.keyboard.press('Tab')
    const detailsButton = choice.getByRole('button', { name: '查看测点详情' })
    await expect(detailsButton).toBeFocused()
    await page.keyboard.press('Enter')
    const details = page.getByRole('dialog', { name: '测点详情' })
    await expect(choice).toHaveCount(0)
    await expect(details.getByRole('button', { name: '关闭', exact: true })).toBeFocused()
    await expect(details).toHaveAttribute('data-modal-variant', 'drawer')
    expect(await details.evaluate(el => el.matches(':modal'))).toBe(true)
    await expect(details.getByText(code, { exact: true })).toBeVisible()
    await expect(details.getByText('合成压力读数', { exact: true })).toBeVisible()
    expect(await details.locator('.runtime-point-drawer').evaluate(el => {
      const b = el.getBoundingClientRect()
      return Math.round(b.right) === innerWidth && b.width <= innerWidth && b.height <= innerHeight
    })).toBe(true)
    await page.keyboard.press('Escape')
    await expect(details).toHaveCount(0)
    await expect(root).toBeFocused()
    expect(reads).toEqual(['readout'])
    expect(wrong).toEqual([])
    await expect(picture.locator('canvas').first()).toBeVisible()
    expect((await page.context().cookies()).some(cookie => cookie.name === 'session')).toBe(false)
  } finally {
    await call(`/connections/${source.id}/stop`, 'POST', {})
  }
})
