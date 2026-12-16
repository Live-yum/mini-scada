import { expect, test, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

async function openEditor(page: Page) {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/screens/' + rt.screenId + '/edit')
  await expect(page.locator('.canvas-scroll canvas')).toBeVisible()
  return rt
}

test('从文件选择返回、确认一次上传与停止等待并非撤销草稿', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 772 })
  await openEditor(page)
  const opener = page.locator('.scada-editor-bar').getByRole('button', { name: '导入', exact: true })
  const dialog = page.getByRole('dialog', { name: '导入图纸' })
  let submits = 0, cancellations = 0
  await page.route('**/api/v1/screens/import-batch', async route => {
    expect(route.request().method()).toBe('POST')
    submits++
    await route.fulfill({ json: { data: { id: 'synthetic-stage3-wait' } } })
  })
  await page.route('**/api/v1/import-tasks/synthetic-stage3-wait', async route => {
    if (route.request().method() === 'DELETE') {
      cancellations++
      return route.fulfill({ status: 409, json: { error: { message: '模拟取消未确认' } } })
    }
    await route.fulfill({ json: { data: { id: 'synthetic-stage3-wait', status: 'running', stage: 'converting' } } })
  })
  async function selectDrawing() {
    const chooser = page.waitForEvent('filechooser')
    await opener.press('Enter')
    await (await chooser).setFiles({
      name: 'synthetic-stage3.json', mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({ schemaVersion: 1, canvas: { width: 100, height: 80 }, objects: [] })),
    })
    await expect(dialog).toBeVisible()
    await expect(dialog.getByLabel('导入模式')).toBeFocused()
    expect((await dialog.locator('.drawing-import').boundingBox())!.width).toBeLessThanOrEqual(390 - 32 + 1)
  }

  await selectDrawing()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(opener).toBeFocused()
  expect(submits).toBe(0)

  await selectDrawing()
  await dialog.getByRole('button', { name: '新建图纸', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect.poll(() => submits).toBe(1)
  await expect(page.getByRole('status').filter({ hasText: '正在导入：转换中' })).toContainText('不会撤销已生成的草稿')
  await page.getByRole('button', { name: '停止等待', exact: true }).press('Enter')
  await expect.poll(() => cancellations).toBe(1)
  await expect(page.getByRole('alert').filter({ hasText: '服务器导入结果未确认' })).toContainText('不要重复导入')
  expect(submits).toBe(1)
})

test('发布快照读取中可关闭，读取结束后回到原按钮且不重开预览', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 })
  const rt = await openEditor(page)
  const opener = page.locator('.scada-editor-bar').getByRole('button', { name: '预览发布快照', exact: true })
  const preview = page.getByRole('dialog', { name: '画面预览' })
  let fetching = 0
  let release!: () => void
  const resume = new Promise<void>(resolve => { release = resolve })
  await page.route('**/api/v1/runtime/' + rt.slug + '/scene', async route => {
    fetching++
    await resume
    await route.continue()
  })
  try {
    await opener.press('Enter')
    await expect.poll(() => fetching).toBe(1)
    await expect(preview.getByRole('status')).toHaveText('读取发布快照…')
    await expect(preview.getByRole('button', { name: '关闭画面预览' })).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(preview).toHaveCount(0)
    await expect(opener).toBeDisabled()
  } finally { release() }
  await expect(opener).toBeEnabled()
  await expect(opener).toBeFocused()
  await expect(preview).toHaveCount(0)
})
