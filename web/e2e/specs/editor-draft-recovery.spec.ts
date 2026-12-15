import { expect, test, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

// Two tabs with the same administrator session, real service and real
// optimistic version checks. Only the two explicitly named requests fail.
test('双页草稿冲突、提交前中断重试与写后核对失败均不会静默覆盖', async ({ page, context }) => {
  test.setTimeout(90_000)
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
    name: '双标签草稿恢复', slug: 'draft-tabs-' + Date.now().toString(36), mode: 'editable',
  })
  const root = '/screens/' + created.id
  const draft = root + '/draft'
  const detailURL = rt.baseURL + '/api/v1' + root
  const draftURL = detailURL + '/draft'
  const original = {
    schemaVersion: 1, mode: 'editable', canvas: { width: 800, height: 480, background: '#223355', fit: 'contain', align: 'center', overflow: 'hidden' },
    layers: [{ id: 'main' }], assets: [],
    objects: [{ id: 'anchor', type: 'rect', layerId: 'main', z: 0, transform: [1, 0, 0, 1, 25, 40],
      geometry: { width: 80, height: 40 }, style: { fill: '#0077bb' }, bindings: [], actions: [] }],
  }
  await api(draft, 'PUT', { expectedVersion: created.version, scene: original })
  const start = await api(root)
  const seed = (await api(draft)).scene
  const check = async (width: number, delta: number) => {
    expect((await api(root)).version).toBe(start.version + delta)
    expect((await api(draft)).scene).toEqual({ ...seed, canvas: { ...seed.canvas, width } })
  }
  const save = (tab: Page) => tab.getByRole('button', { name: '保存草稿', exact: true })
  const feedback = (tab: Page) => tab.locator('.editor-feedback [role="alert"]')
  const open = async (tab: Page) => {
    await tab.goto(rt.baseURL + '/#' + root + '/edit')
    await expect(tab.locator('.editor-center canvas').first()).toBeVisible()
    await tab.getByRole('checkbox', { name: '自动保存草稿' }).uncheck()
    await expect(save(tab)).toBeEnabled()
  }
  const width = async (tab: Page, from: number, to?: number) => {
    await tab.getByRole('button', { name: '画面设置', exact: true }).click()
    const modal = tab.getByRole('dialog', { name: '画面设置', exact: true })
    const input = modal.getByRole('spinbutton', { name: '画布宽度', exact: true })
    await expect(input).toHaveValue(String(from))
    if (to !== undefined) await input.fill(String(to))
    await modal.getByRole('button', { name: to === undefined ? '取消' : '应用', exact: true }).click()
    await expect(modal).toHaveCount(0)
  }
  const submit = async (tab: Page, expectedVersion: number, status: number) => {
    const reply = tab.waitForResponse(res => res.url() === draftURL && res.request().method() === 'PUT')
    await save(tab).click()
    const res = await reply
    expect(res.status()).toBe(status)
    expect(res.request().postDataJSON().expectedVersion).toBe(expectedVersion)
  }

  await context.addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  const other = await context.newPage()
  await open(page)
  await open(other)
  await width(page, 800, 840)
  await width(other, 800, 880)
  await submit(page, start.version, 200)
  await expect(save(page)).toBeEnabled()
  await check(840, 1)
  await submit(other, start.version, 409)
  await expect(feedback(other)).toContainText('本地修改未覆盖服务器')
  await expect(save(other)).toBeDisabled()
  await check(840, 1)

  // No request reached the server: the tab still has the unsaved change
  // and the exact original expectedVersion is usable on explicit retry.
  await width(page, 840, 920)
  await page.route(draftURL, route => route.abort('failed'), { times: 1 })
  const stopped = page.waitForEvent('requestfailed', req => req.url() === draftURL && req.method() === 'PUT')
  await save(page).click()
  expect((await stopped).postDataJSON().expectedVersion).toBe(start.version + 1)
  await expect(feedback(page)).toBeVisible()
  await expect(save(page)).toBeEnabled()
  await check(840, 1)
  await submit(page, start.version + 1, 200)
  await expect(save(page)).toBeEnabled()
  await check(920, 2)

  // The PUT succeeded, but the version readback was interrupted. Do not
  // issue a second write with an unverified version; a fresh tab reconciles.
  await width(page, 920, 960)
  await page.route(detailURL, route => route.abort('failed'), { times: 1 })
  await submit(page, start.version + 2, 200)
  await expect(feedback(page)).toContainText('草稿写入后无法核对最新版本')
  await expect(save(page)).toBeDisabled()
  await check(960, 3)
  const reopened = await context.newPage()
  await open(reopened)
  await width(reopened, 960)
  await check(960, 3)
  await expect(save(other)).toBeDisabled()
  console.log('[draft-recovery] 2 concurrent tabs, stale 409, pre-write retry, failed readback, reopened; exactly 3 commits')
})
