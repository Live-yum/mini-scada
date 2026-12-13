import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test.use({ viewport: { width: 1280, height: 720 } })

test('登录页分栏、键盘输入与登录流程', async ({ page }, info) => {
  const runtime = loadRuntime()
  await page.goto(runtime.baseURL + '/#/overview')
  await expect(page.getByRole('heading', { name: '账号登录' })).toBeVisible()
  const left = await page.locator('.auth-art').boundingBox()
  const form = await page.locator('.auth-card').boundingBox()
  expect(left?.width).toBe(640)
  expect(form?.width).toBe(360)
  expect(form?.x).toBeCloseTo(780, 0)
  await expect(page.getByRole('button', { name: '登录', exact: true })).toBeDisabled()
  await page.screenshot({ path: info.outputPath('login.png') })
  await page.getByLabel('用户名').fill('admin')
  await page.getByLabel('密码', { exact: true }).fill('synthetic-playwright-e2e')
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await expect(page.locator('.app-shell')).toBeVisible()
})

test('窄屏登录表单可见', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(loadRuntime().baseURL + '/#/overview')
  await expect(page.getByLabel('用户名')).toBeVisible()
  await expect(page.getByLabel('密码', { exact: true })).toBeVisible()
  await expect(page.locator('.auth-art')).toBeHidden()
})
