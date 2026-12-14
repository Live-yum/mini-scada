import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('大型画面修改文字及坐标时保留画布，实际重绘并支持保存和撤销', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const res = await fetch(rt.baseURL + '/api/v1' + path, { method, headers: { Cookie: 'session=' + rt.session, Origin: rt.baseURL,
      ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf }) }, body: body === undefined ? undefined : JSON.stringify(body) })
    const json = await res.json(); expect(res.ok, JSON.stringify(json)).toBe(true); return json.data
  }
  const screen = await api('/screens', 'POST', { name: '文字局部更新', slug: 'inspector-text-repaint', mode: 'editable' })
  const path = '/screens/' + screen.id
  const objects = Array.from({ length: 1000 }, (_, i) => ({ id: 'r' + i, type: 'rect', layerId: 'main', z: i,
    transform: [1, 0, 0, 1, 10 + (i % 50) * 10, 140 + Math.floor(i / 50) * 10],
    geometry: { width: 6, height: 6 }, style: { fill: '#aabbbb' }, bindings: [], actions: [] }))
  objects.push({ id: 'label', type: 'text', layerId: 'main', z: 1000, transform: [1, 0, 0, 1, 30, 30],
    geometry: { width: 180, height: 36, text: '旧文字' } as any, style: { fill: '#111111', fontSize: 24 } as any, bindings: [], actions: [] })
  await api(path + '/draft', 'PUT', { expectedVersion: screen.version, scene: { schemaVersion: 1, mode: 'editable',
    canvas: { width: 600, height: 400, background: '#ffffff' }, layers: [{ id: 'main' }], assets: [], objects } })
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#' + path + '/edit')
  const host = page.locator('.editor-center .canvas').first(), surface = host.locator('canvas').first()
  await expect(surface).toBeVisible()
  await page.evaluate(() => document.fonts.ready)
  const box = await page.locator('.canvas-sizer').boundingBox(); expect(box).toBeTruthy()
  await page.mouse.click(box!.x + box!.width * 45 / 600, box!.y + box!.height * 42 / 400)
  const input = page.locator('input[data-editor-key="label:text"]')
  await expect(input).toHaveValue('旧文字')
  const before = await host.screenshot()
  await surface.evaluate(el => { (window as any).__originalSurface = el })
  await input.fill('新文字 123'); await input.blur()
  await expect.poll(async () => (await host.screenshot()).equals(before)).toBe(false)
  expect(await surface.evaluate(el => el === (window as any).__originalSurface)).toBe(true)
  const widthInput = page.locator('input[data-editor-key="label:width"]')
  await widthInput.fill('200'); await widthInput.blur()
  await expect(widthInput).toHaveValue('200')
  expect(await surface.evaluate(el => el === (window as any).__originalSurface)).toBe(true)
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await page.mouse.click(box!.x + box!.width * 45 / 600, box!.y + box!.height * 42 / 400)
  await expect(widthInput).toHaveValue('180')
  expect(await surface.evaluate(el => el === (window as any).__originalSurface)).toBe(true)
  const beforeMove = await host.screenshot()
  const x = page.locator('input[data-editor-key="label:x"]')
  await x.fill('70'); await x.blur()
  await expect.poll(async () => (await host.screenshot()).equals(beforeMove)).toBe(false)
  expect(await surface.evaluate(el => el === (window as any).__originalSurface)).toBe(true)
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(path + '/draft')).scene.objects.find((o: any) => o.id === 'label').geometry.text).toBe('新文字 123')
  expect((await api(path + '/draft')).scene.objects.find((o: any) => o.id === 'label').transform[4]).toBe(70)
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(path + '/draft')).scene.objects.find((o: any) => o.id === 'label').transform[4]).toBe(30)
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(path + '/draft')).scene.objects.find((o: any) => o.id === 'label').geometry.text).toBe('旧文字')
})
