import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('双击文本可在画布内编辑、取消和保存，锁定文本不能编辑', async ({ page }) => {
  const runtime = loadRuntime()
  const base = runtime.baseURL
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(base + '/api/v1' + path, {
      method,
      headers: { Cookie: `session=${runtime.session}`, Origin: base,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': runtime.csrf }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const payload = await response.json()
    expect(response.ok, `${method} ${path}: ${response.status}`).toBeTruthy()
    return payload.data ?? payload
  }
  const scene = {
    schemaVersion: 1, mode: 'editable', canvas: { width: 480, height: 300 },
    layers: [{ id: 'main' }], assets: [],
    objects: [
      { id: 'editable-label', type: 'text', layerId: 'main', z: 0, transform: [1, 0, 0, 1, 40, 50],
        geometry: { width: 270, height: 45, text: '在线监测' }, style: { fill: '#123456', fontSize: 24, fontFamily: '宋体' }, bindings: [], actions: [] },
      { id: 'locked-label', type: 'text', layerId: 'main', z: 1, locked: true, transform: [1, 0, 0, 1, 40, 125],
        geometry: { width: 270, height: 45, text: '已锁定' }, style: { fill: '#123456', fontSize: 24 }, bindings: [], actions: [] },
    ],
  }
  const created = await api('/screens', 'POST', { name: '画布文字验证', slug: 'inline-canvas-text', mode: 'editable' })
  const root = `/screens/${created.id}`
  await api(root + '/draft', 'PUT', { expectedVersion: created.version, scene })
  await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(base + '/#' + root + '/edit')
  const canvas = page.locator('.editor-center .canvas canvas').first()
  await expect(canvas).toBeVisible()
  const inline = page.getByRole('textbox', { name: '编辑画布文字' })
  const clickTextAt = async (y: number) => {
    // The drawing surface is padded and windowed; it is not the full
    // document coordinate system. Keep the click inside the actual label.
    const box = await page.locator('.canvas-sizer').boundingBox()
    if (!box) throw Error('画布边界不可用')
    await page.mouse.dblclick(box.x + box.width * 52 / 480, box.y + box.height * y / 300, { delay: 24 })
  }
  await clickTextAt(138)
  await expect(inline).toHaveCount(0)
  await clickTextAt(63)
  await expect(inline).toBeFocused()
  await expect(inline).toHaveValue('在线监测')
  await inline.fill('取消这一项')
  await inline.press('Escape')
  await expect(inline).toHaveCount(0)

  await clickTextAt(63)
  await expect(inline).toHaveValue('在线监测')
  await inline.fill('保存的中文')
  await inline.dispatchEvent('keydown', { key: 'Enter', isComposing: true })
  await expect(inline).toBeVisible()
  await inline.press('Enter')
  await expect(inline).toHaveCount(0)
  await expect(page.locator('input[data-editor-key="editable-label:text"]')).toHaveValue('保存的中文')
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => {
    const saved = await api(root + '/draft')
    return saved.scene.objects.find((object: any) => object.id === 'editable-label')?.geometry?.text
  }).toBe('保存的中文')
  const saved = await api(root + '/draft')
  const changed = saved.scene.objects.find((object: any) => object.id === 'editable-label')
  expect(changed.style).toEqual(scene.objects[0].style)
  expect(changed.transform).toEqual(scene.objects[0].transform)
})
