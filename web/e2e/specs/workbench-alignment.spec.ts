import { toolChanges } from '../helpers/editorToolPixels'
import { expect, test } from '@playwright/test'
import { fileURLToPath } from 'node:url'
import { loadRuntime } from '../helpers/runtime'

test('按文件格式提供有效的导入入口；MGP 转换只暂存，不创建草稿或发布', async ({ page }) => {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/imports')
  const picker = page.getByLabel('选择文件', { exact: true })
  await expect(picker).toBeEnabled()
  const convert = page.getByRole('button', { name: '转换并预览', exact: true })
  const inspect = page.getByRole('button', { name: '解析预览', exact: true })
  const fixture = fileURLToPath(new URL('../../../internal/mgp/testdata/fixtures/fixture_rect.mgp', import.meta.url))
  const writes: string[] = []
  page.on('request', req => {
    if (req.method() === 'POST' && req.url().includes('/api/v1/')) writes.push(new URL(req.url()).pathname)
  })
  await picker.setInputFiles({ name: 'screen.json', mimeType: 'application/json', buffer: Buffer.from('{}') })
  await expect(inspect).toBeEnabled()
  await expect(convert).toHaveCount(0)
  await picker.setInputFiles(fixture)
  await expect(inspect).toHaveCount(0)
  const staged = page.waitForResponse(r => r.url().endsWith('/api/v1/imports/stage') && r.request().method() === 'POST')
  await convert.click()
  expect((await staged).ok()).toBe(true)
  await expect(page.getByRole('heading', { name: '暂存预览' })).toBeVisible()
  await expect(page.getByText('提交仅生成草稿，不会发布。', { exact: false })).toBeVisible()
  await picker.setInputFiles([])
  await expect(page.getByRole('heading', { name: '暂存预览' })).toBeVisible()
  await page.getByLabel('冲突策略（逐画面提交）').selectOption('overwrite')
  await expect(page.getByRole('button', { name: '确认创建草稿（整批）' })).toBeDisabled()
  await expect(page.getByRole('button', { name: '逐画面提交（允许部分成功）' })).toBeEnabled()
  expect(writes).toEqual(['/api/v1/imports/stage'])
})

test('反向拖绘在松手前显示填色；自由管线退点和撤销不污染文档', async ({ page }) => {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/screens/' + rt.screenId + '/edit')
  const bar = page.getByRole('toolbar', { name: '组态编辑工具条' })
  const button = (name: string) => bar.getByRole('button', { name, exact: true })
  const status = page.locator('.editor-status')
  const canvas = page.locator('.editor-center .canvas canvas').first()
  await expect(canvas).toBeVisible()
  const original = await canvas.elementHandle()
  await page.getByLabel('自动保存草稿').uncheck()
  await button('矩形').click()
  const preview = page.locator('.placement-overlay')
  const b = (await preview.boundingBox())!
  const [w,h] = await preview.evaluate(el => [(el as HTMLElement).offsetWidth,(el as HTMLElement).offsetHeight])
  expect(w * .2).toBeGreaterThanOrEqual(150)
  expect(w * .2).toBeLessThan(180)
  const ink = await toolChanges(preview, [
    [w*.16-5,h*.26,1],[w*.16+5,h*.26,1],[w*.26,h*.26,1],[w*.36-5,h*.26,1],[w*.36+5,h*.26,1],
  ])
  await page.mouse.move(b.x + b.width * .36, b.y + b.height * .36)
  await page.mouse.down()
  await page.mouse.move(b.x + b.width * .16, b.y + b.height * .16, { steps: 4 })
  await ink([false,true,true,true,false])
  await expect(button('撤销')).toBeDisabled()
  await page.mouse.up()
  await expect(button('撤销')).toBeEnabled()
  await button('撤销').click()
  await expect(button('撤销')).toBeDisabled()

  await button('自由管道').click()
  await expect(status).toContainText('Backspace 退点')
  const overlay = page.locator('.pipe-tool-overlay')
  await overlay.click({ position: { x: 95, y: 100 } })
  await overlay.click({ position: { x: 145, y: 138 } })
  await expect(overlay).toHaveAttribute('data-waypoints','2')
  await page.keyboard.press('Backspace')
  await expect(overlay).toHaveAttribute('data-waypoints','1')
  await overlay.click({ position: { x: 165, y: 126 } })
  await page.keyboard.press('Enter')
  await expect(overlay).toHaveCount(0)
  await expect(button('撤销')).toBeEnabled()
  await button('撤销').click()
  await expect(button('撤销')).toBeDisabled()
  await button('自由管道').click()
  await overlay.click({ position: { x: 80, y: 90 } })
  await page.keyboard.press('Escape')
  await expect(overlay).toHaveCount(0)
  await expect(button('撤销')).toBeDisabled()
  expect(await canvas.evaluate((el, before) => el === before, original)).toBe(true)
})

test('组件目录两种入口到同一清单，切换图标保留组件目录与搜索', async ({ page }) => {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/screens/' + rt.screenId + '/edit')
  const panel = page.getByRole('complementary', { name: '资源面板' })
  const tab = (name: string) => panel.getByRole('tab', { name, exact: true })
  await tab('组件').click()
  await panel.getByRole('button', { name: '进入分类 管线与阀门' }).click()
  const path = panel.getByRole('group', { name: '当前组件路径' })
  const keys = () => panel.locator('[data-catalog-key]').evaluateAll(nodes => nodes.map(n => n.getAttribute('data-catalog-key')))
  await expect(path).toContainText('管线与阀门')
  expect(await keys()).toEqual(['valve', 'pipe', 'elbow'])
  await path.getByRole('button', { name: '返回组件根目录' }).click()
  await panel.getByRole('navigation', { name: '组件目录' }).getByRole('button', { name: '管线与阀门' }).click()
  expect(await keys()).toEqual(['valve', 'pipe', 'elbow'])
  const search = panel.getByPlaceholder('搜索内置组件')
  await search.fill('弯管')
  await expect(panel.locator('[data-catalog-key]')).toHaveCount(1)
  await tab('图标').click()
  await tab('组件').click()
  await expect(path).toContainText('管线与阀门')
  await expect(search).toHaveValue('弯管')
  expect(await keys()).toEqual(['elbow'])
  await search.clear()
  expect(await keys()).toEqual(['valve', 'pipe', 'elbow'])
})

test('鹰眼使用组合世界矩阵、忽略隐藏图元，拖动只更新视口框', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, body: unknown, method = 'POST') => {
    const r = await fetch(rt.baseURL + '/api/v1' + path, {
      method, headers: { Origin: rt.baseURL, Cookie: 'session=' + rt.session,
        'X-CSRF-Token': rt.csrf, 'Content-Type': 'application/json' }, body: JSON.stringify(body),
    })
    const json = await r.json()
    expect(r.ok, JSON.stringify(json)).toBe(true)
    return json.data
  }
  const s = await api('/screens', { name: '鹰眼组合验收', slug: 'minimap-parity', mode: 'editable' })
  const common = { layerId: 'main', z: 0, style: {}, bindings: [], actions: [] }
  const box = { ...common, type: 'rect', geometry: { width: 20, height: 10 },
    style: { fill: '#0077bb' }, transform: [1, 0, 0, 1, 10, 20] }
  await api('/screens/' + s.id + '/draft', { expectedVersion: s.version, scene: {
    schemaVersion: 1, mode: 'editable', canvas: { width: 800, height: 600 }, layers: [{ id: 'main' }], assets: [],
    objects: [
      { ...common, id: 'group', type: 'group', geometry: { width: 150, height: 100 }, transform: [0, 2, -2, 0, 260, 110] },
      { ...box, id: 'child', parentId: 'group' }, { ...box, id: 'hidden', visible: false },
    ],
  } }, 'PUT')
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/screens/' + s.id + '/edit')
  await page.getByRole('combobox', { name: '画布缩放比例' }).selectOption('200')
  await page.getByRole('tab', { name: '鹰眼', exact: true }).click()
  const mini = page.getByRole('img', { name: '画面鹰眼预览' })
  const shape = mini.locator('canvas')
  await expect(shape).toHaveCount(1)
  // World transform [0,2,-2,0,220,130] paints x=200..220 / y=130..170.
  // Verify the actual output rather than the old SVG's transform string.
  const colors = () => shape.evaluate((el: HTMLCanvasElement) => {
    const ctx = el.getContext('2d')!
    const sample = (x: number, y: number) => Array.from(ctx.getImageData(
      Math.floor(x * el.width / 800), Math.floor(y * el.height / 600), 1, 1).data)
    return [sample(210, 150), sample(20, 25), sample(190, 150), sample(230, 150)]
  })
  const expected = [[0, 119, 187, 255], [0, 0, 0, 0], [0, 0, 0, 0], [0, 0, 0, 0]]
  await expect.poll(colors).toEqual(expected)
  const shapeNode = await shape.elementHandle()
  const view = mini.locator('.mini-view')
  const r = (await view.boundingBox())!
  const scroll = () => page.locator('.canvas-scroll').evaluate(el => el.scrollLeft)
  const before = await scroll()
  await page.mouse.move(r.x + r.width / 2, r.y + r.height / 2)
  await page.mouse.down()
  expect(await scroll()).toBe(before)
  await page.mouse.move(r.x + r.width / 2 + 20, r.y + r.height / 2, { steps: 4 })
  await page.mouse.up()
  await expect.poll(scroll).toBeGreaterThan(before)
  expect(await shape.evaluate((el, initial) => el === initial, shapeNode)).toBe(true)
  expect(await colors()).toEqual(expected)
})
