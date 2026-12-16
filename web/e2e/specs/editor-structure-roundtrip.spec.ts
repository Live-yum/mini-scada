import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('组合解组、撤销重做与画布布局保存后刷新保持一致', async ({ page }) => {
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
    schemaVersion: 1, mode: 'editable', canvas: { width: 640, height: 480, background: '#11223380' },
    layers: [{ id: 'main' }], assets: [],
    objects: [
      { id: 'group-transform', type: 'group', layerId: 'main', z: 0, transform: [0, 1, -1, 0, 300, 40],
        geometry: { width: 0, height: 0 }, style: { opacity: 0.5 }, bindings: [], actions: [] },
      { id: 'child-rect', type: 'rect', layerId: 'main', parentId: 'group-transform', z: 1, transform: [1, 0, 0, 1, 10, 20],
        geometry: { width: 100, height: 60 }, style: { fill: '#0077bb', opacity: 0.8 }, bindings: [], actions: [] },
    ],
  }
  const created = await api('/screens', 'POST', { name: '编辑器结构往返验证', slug: 'editor-structure-' + Date.now().toString(36), mode: 'editable' })
  const root = `/screens/${created.id}`
  await api(root + '/draft', 'PUT', { expectedVersion: created.version, scene })
  await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(base + '/#' + root + '/edit')
  await expect(page.locator('.scene-editor')).toBeVisible()
  const groupRow = page.locator('.object-row[data-object-id="group-transform"]')
  await groupRow.click()
  await page.locator('.tool-menu summary').filter({ hasText: /^编辑$/ }).click()
  await page.getByRole('button', { name: '解组', exact: true }).click()
  await expect(groupRow).toHaveCount(0)
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await expect(groupRow).toBeVisible()
  await page.getByRole('button', { name: '重做', exact: true }).click()
  await expect(groupRow).toHaveCount(0)

  await page.getByRole('button', { name: '画面设置', exact: true }).click()
  const settings = page.getByRole('dialog', { name: '画面设置', exact: true })
  await expect(settings.getByLabel('画面适配', { exact: true })).toHaveValue('contain')
  await expect(settings.getByLabel('画面对齐', { exact: true })).toHaveValue('center')
  await settings.getByLabel('画面适配', { exact: true }).selectOption('none')
  await settings.getByLabel('画面对齐', { exact: true }).selectOption('top-left')
  await settings.getByLabel('超出画面', { exact: true }).selectOption('hidden')
  await settings.getByRole('button', { name: '应用', exact: true }).click()
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(root + '/draft')).scene.canvas.fit).toBe('none')

  const saved = await api(root + '/draft')
  expect(saved.scene.canvas).toEqual({ width: 640, height: 480, background: '#11223380', fit: 'none', align: 'top-left', overflow: 'hidden' })
  expect(saved.scene.objects).toHaveLength(1)
  expect(saved.scene.objects[0].id).toBe('child-rect')
  expect(saved.scene.objects[0].parentId).toBeUndefined()
  expect(saved.scene.objects[0].transform).toEqual([0, 1, -1, 0, 280, 50])
  expect(saved.scene.objects[0].style.opacity).toBe(0.4)

  await page.reload()
  await expect(page.locator('.object-row[data-object-id="child-rect"]')).toBeVisible()
  await expect(groupRow).toHaveCount(0)
  await page.getByRole('button', { name: '画面设置', exact: true }).click()
  await expect(settings.getByLabel('画面适配', { exact: true })).toHaveValue('none')
  await expect(settings.getByLabel('画面对齐', { exact: true })).toHaveValue('top-left')
  await expect(settings.getByLabel('超出画面', { exact: true })).toHaveValue('hidden')
  await settings.getByRole('button', { name: '取消', exact: true }).click()
})
