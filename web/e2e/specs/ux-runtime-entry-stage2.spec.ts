import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('独立画面区分发布读取中、失败和恢复，恢复后不加载管理工作台', async ({ page }) => {
  const rt = loadRuntime()
  const origin = new URL(rt.baseURL)
  expect(origin.hostname).toBe('127.0.0.1')
  const issued = await fetch(`${origin.origin}/api/v1/screens/${rt.screenId}/tokens`, {
    method: 'POST',
    headers: { Origin: origin.origin, Cookie: `session=${rt.session}`, 'X-CSRF-Token': rt.csrf, 'Content-Type': 'application/json' },
    body: JSON.stringify({ expiresInHours: 1 }),
  })
  expect(issued.ok).toBe(true)
  const token: string = (await issued.json()).data.token
  expect(token).toMatch(/^[a-f0-9]{64}$/)
  const scoped = `/api/v1/runtime/${rt.slug}`
  const extraRequests: string[] = [], pageErrors: string[] = []
  const isScopedSocket = (u: URL) => u.protocol === 'ws:' && u.host === origin.host && u.pathname === `${scoped}/stream`
  page.on('pageerror', e => pageErrors.push(e.message))
  page.on('websocket', ws => {
    const u = new URL(ws.url())
    if (!isScopedSocket(u)) extraRequests.push(`WS ${u.pathname}`)
  })
  page.on('request', r => {
    const u = new URL(r.url())
    if (isScopedSocket(u)) return
    if (u.origin !== origin.origin ||
      (u.pathname.startsWith('/api/') && !u.pathname.startsWith(scoped + '/') && u.pathname !== '/api/v1/auth/me') ||
      (!['GET', 'HEAD'].includes(r.method()) && ![`${scoped}/exchange`, `${scoped}/renew`].includes(u.pathname))) {
      extraRequests.push(`${r.method()} ${u.pathname}`)
    }
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  let release = () => {}
  const held = new Promise<void>(done => { release = done })
  let sceneReads = 0
  await page.route(u => u.pathname === `${scoped}/scene`, async route => {
    if (++sceneReads === 1) {
      await held
      await route.fulfill({ status: 503, json: { error: { message: '合成：发布快照暂不可用' } } })
    } else await route.continue()
  })
  const picture = page.getByRole('img', { name: '组态画面' })
  try {
    await page.goto(`${origin.origin}/view/${rt.slug}#token=${token}`, { waitUntil: 'domcontentloaded' })
    const loading = page.getByRole('region', { name: '正在读取画面…' })
    await expect(loading.getByRole('status')).toBeVisible()
    await expect(loading.locator('.feedback-skeleton')).toBeVisible()
    await expect(picture).toHaveCount(0)
    await expect.poll(() => sceneReads).toBe(1)
    release()
    const failed = page.getByRole('region', { name: '暂时无法显示画面' })
    await expect(failed.getByRole('alert')).toHaveText('合成：发布快照暂不可用')
    await expect(failed.getByRole('heading')).toBeVisible()
    await expect(page.locator('main.runtime')).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(391)
    await expect(picture).toBeVisible({ timeout: 15_000 })
    await expect(page.locator('main.runtime')).toHaveAttribute('data-version', /^[a-f0-9]{32}$/)
    await expect(failed).toHaveCount(0)
    expect(sceneReads).toBe(2)
    await expect(page).not.toHaveURL(/#token/)
    await expect(page.locator('.app-shell')).toHaveCount(0)
    expect(extraRequests).toEqual([])
    expect(pageErrors).toEqual([])
  } finally { release() }
})
