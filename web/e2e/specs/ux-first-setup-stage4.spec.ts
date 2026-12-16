import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('首次设置的字节校验、在途防重复及刷新验权不丢原深链', async ({ page }) => {
  const rt = loadRuntime(), base = new URL(rt.baseURL)
  expect(base.hostname).toBe('127.0.0.1')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  let stateReads = 0, setupPosts = 0, loginPosts = 0
  let release: () => void = () => {}
  const held = new Promise<void>(resolve => { release = resolve })
  await page.route(url => url.pathname === '/api/v1/auth/me', route => {
    if (++stateReads === 1) return route.fulfill({ json: { data: { initialized: false, authenticated: false } } })
    return route.continue()
  })
  await page.route(url => url.pathname === '/api/v1/auth/setup', async route => {
    expect(route.request().method()).toBe('POST')
    const submitted = route.request().postDataJSON()
    expect(submitted).toEqual({ username: 'admin', password: '合成密码样例' })
    setupPosts++
    await held
    return route.fulfill({ status: 503, json: { error: { message: '合成：初始化状态未确认' } } })
  })
  page.on('request', req => {
    if (new URL(req.url()).pathname === '/api/v1/auth/login' && req.method() === 'POST') loginPosts++
  })
  const deep = base.origin + '/#/settings/security'
  try {
    await page.goto(deep, { waitUntil: 'domcontentloaded' })
    await expect(page.getByRole('heading', { name: '初始化管理员' })).toBeVisible()
    await expect(page.locator('.app-shell')).toHaveCount(0)
    const form = page.locator('.auth-card form')
    const name = form.getByLabel('用户名', { exact: true })
    const password = form.getByLabel('密码', { exact: true })
    const confirmation = form.getByLabel('确认密码', { exact: true })
    await name.fill('admin')
    await password.fill('不足额')
    await confirmation.fill('不足额')
    await confirmation.press('Enter')
    await expect(password).toBeFocused()
    await expect(password).toHaveAttribute('aria-invalid', 'true')
    await expect(page.getByRole('alert')).toHaveText('初始化密码需为 12 至 256 字节')
    expect(setupPosts + loginPosts).toBe(0)

    await password.fill('合成密码样例')
    await confirmation.press('Enter')
    await expect(confirmation).toBeFocused()
    await expect(confirmation).toHaveAttribute('aria-invalid', 'true')
    await expect(form.getByRole('status')).toHaveText('两次密码不一致')
    expect(setupPosts + loginPosts).toBe(0)

    await confirmation.fill('合成密码样例')
    await confirmation.press('Enter')
    await expect.poll(() => setupPosts).toBe(1)
    await expect(form).toHaveAttribute('aria-busy', 'true')
    await expect(password).toHaveAttribute('readonly', '')
    await expect(form.getByRole('button', { name: '处理中…' })).toBeDisabled()
    await confirmation.press('Enter')
    expect(setupPosts).toBe(1)
    release()
    await expect(page.getByRole('alert')).toHaveText('合成：初始化状态未确认')
    const recheck = page.getByRole('button', { name: '重新读取初始化状态' })
    await expect(recheck).toBeEnabled()
    await recheck.press('Enter')
    await expect(page.getByRole('heading', { name: '账号登录' })).toBeVisible()
    await expect(page).toHaveURL(deep)
    await expect(form.getByLabel('密码', { exact: true })).toHaveValue('')
    await expect(form.getByLabel('确认密码', { exact: true })).toHaveCount(0)
    expect([stateReads, setupPosts, loginPosts]).toEqual([2, 1, 0])
    await expect(page.locator('.app-shell')).toHaveCount(0)
  } finally { release() }
})
