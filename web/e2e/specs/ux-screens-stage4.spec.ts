import { expect, test, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

async function authenticated(page: Page) {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  return rt
}

function latch() {
  let release!: () => void
  return { pause: new Promise<void>(resolve => { release = resolve }), release: () => release() }
}

test('窄屏目录→移动只关最内层，挂起或版本冲突不重复写', async ({ page }, info) => {
  const rt = await authenticated(page)
  await page.setViewportSize({ width: 390, height: 844 })
  const folderName = '合成移动源 ' + info.project.name
  const targetName = '合成移动目标 ' + info.project.name
  const makeFolder = async (name: string) => {
    const response = await fetch(rt.baseURL + '/api/v1/screens/folders', { method: 'POST', headers: {
      Origin: rt.baseURL, Cookie: 'session=' + rt.session, 'X-CSRF-Token': rt.csrf, 'Content-Type': 'application/json',
    }, body: JSON.stringify({ name, parentId: '' }) })
    expect(response.ok).toBe(true)
    return (await response.json()).data
  }
  const source = await makeFolder(folderName), target = await makeFolder(targetName)
  const control = latch()
  const writes: unknown[] = []
  await page.route('**/api/v1/screens/folders/' + source.id, async route => {
    if (route.request().method() !== 'PATCH') return route.fallback()
    writes.push(route.request().postDataJSON())
    await control.pause
    await route.fulfill({ status: 409, json: { error: { message: '合成版本冲突' } } })
  })
  await page.goto(rt.baseURL + '/#/screens')
  const directory = page.getByRole('button', { name: '目录管理', exact: true })
  await directory.press('Enter')
  const main = page.getByRole('dialog', { name: '目录管理' })
  const name = main.getByLabel('新文件夹名称')
  await expect(name).toBeFocused()
  const action = main.getByRole('row', { name: new RegExp(folderName) }).getByRole('button', { name: '移动', exact: true })
  await action.press('Enter')
  const move = page.getByRole('dialog', { name: '移动文件夹' })
  const destination = move.getByLabel('目标目录')
  await expect(destination).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(move).toBeHidden()
  await expect(action).toBeFocused()
  await action.press('Enter')
  await destination.selectOption(target.id)
  try {
    await move.getByRole('button', { name: '确定移动', exact: true }).press('Enter')
    await expect.poll(() => writes.length).toBe(1)
    await expect(move.getByRole('button', { name: '正在移动…', exact: true })).toBeDisabled()
    await page.keyboard.press('Escape')
    await expect(move).toBeVisible()
    await move.locator('form').evaluate((form: HTMLFormElement) => form.requestSubmit())
    expect(writes).toHaveLength(1)
  } finally { control.release() }
  await expect(move.getByRole('alert')).toContainText('请关闭、刷新列表后重新选择')
  await expect(move.getByRole('button', { name: '确定移动', exact: true })).toBeDisabled()
  expect(writes).toEqual([{ parentId: target.id, expectedVersion: source.version }])
  await page.keyboard.press('Escape')
  await expect(move).toBeHidden()
  await expect(action).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(main).toBeHidden()
  await expect(directory).toBeFocused()
})

test('同一导入页 A→B→C：读旧请求或失败时没有旧批次写入口', async ({ page }) => {
  const rt = await authenticated(page)
  const a = 'a1'.repeat(16), b = 'b2'.repeat(16), c = 'c3'.repeat(16), missing = 'd4'.repeat(16)
  const delayed = latch(), staleFinished = latch(), heldWrite = latch(), heldCatalog = latch()
  let bStarted = false, writeStarted = false, catalogStarted = false, catalogReleased = false
  const items = [a, b, c, missing].map(id => ({ id, kind: 'zip', createdMs: 1, status: 'staged', version: 1 }))
  const writes: string[] = []
  page.on('request', req => {
    if (req.method() !== 'GET' && new URL(req.url()).pathname.startsWith('/api/v1/imports')) writes.push(req.method())
  })
  await page.route(url => url.pathname === '/api/v1/screens', async route => {
    if (route.request().method() !== 'GET' || catalogStarted) return route.fallback()
    catalogStarted = true
    await heldCatalog.pause
    catalogReleased = true
    await route.continue()
  })
  await page.route(url => url.pathname === '/api/v1/imports', route => route.fulfill({ json: { data: { items } } }))
  await page.route('**/api/v1/imports/' + c + '/cancel', async route => {
    writeStarted = true
    await heldWrite.pause
    await route.fulfill({ status: 409, json: { error: { message: '合成批次状态已变化' } } })
  })
  await page.route(url => items.some(item => url.pathname === '/api/v1/imports/' + item.id), async route => {
    const id = new URL(route.request().url()).pathname.split('/').at(-1)!
    if (id === b) { bStarted = true; await delayed.pause }
    if (id === missing) return route.fulfill({ status: 404, json: { error: { message: '指定的合成批次不存在' } } })
    await route.fulfill({ json: { data: { id, version: 1, kind: 'zip', status: 'staged', screens: [{
      id: id, sourcePath: '合成批次图纸 ' + id.slice(0, 8), name: '合成图纸', objectCount: 0, diagnostics: [],
      scene: { schemaVersion: 1, mode: 'editable', canvas: { width: 100, height: 80 }, objects: [], layers: [{ id: 'main' }], assets: [] },
    }] } } }).catch(() => {}) // Superseded read can already be aborted.
    if(id===b)staleFinished.release()
  })
  const stage = page.getByRole('region', { name: '暂存预览' })
  const switchBatch = (id: string) => page.getByRole('region', { name: '暂存批次' }).getByRole('button', { name: new RegExp(id.slice(0, 8)) })
  const commit = page.getByRole('button', { name: '确认创建草稿（整批）' })
  try {
    await page.goto(rt.baseURL + '/#/imports')
    await expect(page.getByRole('heading', { name: '导入任务', exact: true })).toBeVisible()
    await expect.poll(() => catalogStarted).toBe(true)
    await page.evaluate(id => { location.hash = '/imports/' + id }, a)
    await expect.poll(() => new URL(page.url()).hash).toBe('#/imports/' + a)
    await expect(stage).toContainText(a.slice(0, 8))
    await expect(commit).toBeDisabled()
    expect(catalogReleased).toBe(false)
    expect(writes).toEqual([])
  } finally { heldCatalog.release() }
  await expect(commit).toBeEnabled()
  try {
    await switchBatch(b).click()
    await expect.poll(() => bStarted).toBe(true)
    await expect(page.getByRole('status').filter({ hasText: '正在读取指定的暂存批次' })).toBeVisible()
    await expect(stage).toHaveCount(0)
    await expect(commit).toHaveCount(0)
    await switchBatch(c).click()
    await expect(stage).toContainText(c.slice(0, 8))
  } finally { delayed.release() }
  await staleFinished.pause
  await expect.poll(() => new URL(page.url()).hash).toBe('#/imports/' + c)
  await expect(stage).toContainText(c.slice(0, 8))
  await expect(stage.getByRole('link', { name: '下载原始导入文件' })).toHaveAttribute('href', '/api/v1/imports/' + c + '/original')
  expect(writes).toEqual([])
  try {
    await stage.getByRole('button', { name: '取消暂存', exact: true }).click()
    await expect.poll(() => writeStarted).toBe(true)
    await page.evaluate(id => { location.hash = '/imports/' + id }, missing)
    await expect(page.getByRole('status').filter({ hasText: '当前导入操作仍在处理' })).toBeVisible()
    await expect.poll(() => new URL(page.url()).hash).toBe('#/imports/' + c)
    await expect(stage).toContainText(c.slice(0, 8))
  } finally { heldWrite.release() }
  await expect(page.getByRole('alert').filter({ hasText: '合成批次状态已变化' })).toBeVisible()
  await switchBatch(missing).click()
  await expect(page.getByRole('alert').filter({ hasText: '指定的合成批次不存在' })).toBeVisible()
  await expect(stage).toHaveCount(0)
  await expect(commit).toHaveCount(0)
  expect(writes).toEqual(['POST'])
})

test('版本 ZIP 单一入口可返回原画面，缺失 ID 不显示其他画面操作', async ({ page }) => {
  const rt = await authenticated(page)
  const versions = '/screens/' + rt.screenId + '/versions'
  await page.goto(rt.baseURL + '/#' + versions)
  const link = page.getByRole('link', { name: '前往回导版本 ZIP' })
  await expect(link).toHaveCount(1)
  await expect(page.getByRole('button', { name: '暂存回导版本' })).toHaveCount(0)
  await link.press('Enter')
  const upload = page.getByRole('region', { name: '回导版本 ZIP', exact: true })
  await expect(upload.getByRole('heading', { name: '回导版本 ZIP' })).toBeFocused()
  await expect(upload.getByRole('button', { name: '选择版本 ZIP', exact: true })).toHaveCount(1)
  await upload.getByRole('link', { name: '返回原画面版本与发布' }).press('Enter')
  await expect.poll(() => new URL(page.url()).hash).toBe('#' + versions)
  await expect(page.getByRole('button', { name: '发布草稿', exact: true })).toBeVisible()

  const missing = 'f9'.repeat(16)
  await page.evaluate(id => { location.hash = '/screens/' + id + '/versions' }, missing)
  await expect(page.getByRole('button', { name: '重新读取指定画面' })).toBeVisible()
  await expect(page.getByRole('button', { name: '发布草稿', exact: true })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: '选择画面' })).toHaveCount(0)
  await page.goto(rt.baseURL + '/#/screens/' + missing + '/edit')
  await expect(page.getByRole('button', { name: '保存草稿', exact: true })).toBeDisabled()
  await expect(page.locator('.editor-feedback').getByRole('alert').getByRole('link', { name: '返回画面管理', exact: true })).toBeVisible()
  await expect(page.locator('.canvas-scroll canvas')).toHaveCount(0)
})

test('版本索引后台读取不阻断链接，跨画面只应用最新读取，发布仍锁定切换', async ({ page }, info) => {
  const rt = await authenticated(page)
  const headers = { Origin: rt.baseURL, Cookie: 'session=' + rt.session, 'X-CSRF-Token': rt.csrf, 'Content-Type': 'application/json' }
  const name = '版本并发验收 ' + info.project.name
  const created = await fetch(rt.baseURL + '/api/v1/screens', { method: 'POST', headers,
    body: JSON.stringify({ name, slug: 'version-reads-' + info.project.name + '-' + Date.now().toString(36), mode: 'editable' }) })
  expect(created.ok).toBe(true)
  const latest = (await created.json()).data
  const saved = await fetch(rt.baseURL + '/api/v1/screens/' + latest.id + '/draft', { method: 'PUT', headers,
    body: JSON.stringify({ expectedVersion: latest.version, scene: { schemaVersion: 1, mode: 'editable',
      canvas: { width: 100, height: 80 }, objects: [], layers: [{ id: 'main' }], assets: [] } }) })
  expect(saved.ok).toBe(true)
  const seedResponse=await fetch(rt.baseURL+'/api/v1/screens/'+rt.screenId,{headers})
  expect(seedResponse.ok).toBe(true)
  const seed=(await seedResponse.json()).data
  const previousPath = '/screens/' + rt.screenId + '/versions'
  const latestPath = '/screens/' + latest.id + '/versions'
  const indexRead = latch(), previousRead = latch(), staleReadFinished = latch(), publishWrite = latch()
  let indexPending = false, previousReads = 0, writes = 0
  await page.route('**/api/v1/screens/folders', async route => {
    indexPending = true
    await indexRead.pause
    await route.continue().catch(() => {})
  })
  await page.route('**/api/v1/screens/' + rt.screenId, async route => {
    if (++previousReads === 1) {
      await previousRead.pause
      await route.continue().catch(() => {})
      staleReadFinished.release()
    }else await route.continue()
  })
  await page.route('**/api/v1/screens/' + latest.id + '/publish', async route => {
    expect(route.request().method()).toBe('POST')
    writes++
    await publishWrite.pause
    await route.fulfill({ status: 409, json: { error: { message: '合成发布请求未提交' } } })
  })
  try {
    await page.goto(rt.baseURL + '/#/screens/versions')
    await expect.poll(() => indexPending).toBe(true)
    await page.locator('a[href="#' + previousPath + '"]').press('Enter')
    await expect.poll(() => new URL(page.url()).hash).toBe('#' + previousPath)
    await expect.poll(() => previousReads).toBe(1)
    await expect(page.getByRole('status').filter({ hasText: '正在读取指定画面' })).toBeVisible()
    await expect(page.getByRole('button', { name: '发布草稿', exact: true })).toHaveCount(0)
    await page.evaluate(path => { location.hash = path }, latestPath)
    const heading = page.getByRole('heading', { name: '版本与发布：' + name, exact: true })
    await expect(heading).toBeVisible()
    indexRead.release()
    previousRead.release()
    await staleReadFinished.pause
    await expect(heading).toBeVisible()

    await page.getByRole('button', { name: '发布草稿', exact: true }).press('Enter')
    await expect.poll(() => writes).toBe(1)
    await page.evaluate(path => { location.hash = path }, previousPath)
    await expect.poll(() => new URL(page.url()).hash).toBe('#' + latestPath)
    await expect.poll(() => previousReads).toBe(1)
    await expect(heading).toBeVisible()
    publishWrite.release()
    await expect(page.getByRole('alert').filter({ hasText: '合成发布请求未提交' })).toBeVisible()

    await page.evaluate(path => { location.hash = path }, previousPath)
    await expect.poll(() => previousReads).toBe(2)
    await expect(page.getByRole('heading', { name: '版本与发布：' + seed.name, exact: true })).toBeVisible()
    await page.evaluate(() => { location.hash = '/screens/versions' })
    await expect(page.getByRole('heading', { name: '选择画面', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: '发布草稿', exact: true })).toHaveCount(0)
  } finally {
    indexRead.release()
    previousRead.release()
    publishWrite.release()
  }
  expect(writes).toBe(1)
})
