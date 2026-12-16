import { expect, test, type Locator } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

async function clippedFields(root: Locator, target: string) {
  return root.evaluate((parent, selector) => {
    const frame = parent.getBoundingClientRect()
    const left = Math.max(0, frame.left)
    const right = Math.min(innerWidth, frame.right)
    return Array.from(parent.querySelectorAll<HTMLElement>(selector))
      .filter(el => el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden')
      .flatMap(el => {
        const rect = el.getBoundingClientRect()
        return rect.left < left - 1 || rect.right > right + 1
          ? [(el.getAttribute('aria-label') || el.textContent || el.tagName).trim().slice(0, 40)]
          : []
      })
  }, target)
}

test('390px 与 360px 实际 Tab 顺序：连接表单完整、详情最后两项不被截断', async ({ page }) => {
  const { baseURL, session, csrf } = loadRuntime()
  const base = new URL(baseURL)
  expect(base.hostname).toBe('127.0.0.1')
  const create = await page.request.post(base.origin + '/api/v1/connections', {
    headers: { Origin: base.origin, Cookie: 'session=' + session, 'X-CSRF-Token': csrf },
    data: { name: '窄屏回归 · 软件仿真通道', protocol: 'simulator', options: {} },
  })
  expect(create.ok()).toBeTruthy()
  const connection = (await create.json()).data.id as string
  await page.context().addCookies([{ name: 'session', value: session, domain: '127.0.0.1', path: '/' }])

  for (const width of [390, 360]) {
    await page.setViewportSize({ width, height: 844 })
    await page.goto(base.origin + '/#/connections')
    const opener = page.getByRole('button', { name: '新建连接', exact: true })
    await opener.focus()
    await opener.press('Enter')
    const dialog = page.getByRole('dialog', { name: '新建连接', exact: true })
    const modalBody = dialog.locator('.modal-body')
    const protocol = dialog.locator('select').first()
    const fields = 'input,select,textarea'
    await expect(dialog).toBeVisible()
    await expect(protocol).toBeFocused()
    expect(await clippedFields(modalBody, fields), String(width) + '初始表单').toEqual([])
    await page.keyboard.press('Tab')
    await expect(dialog.getByRole('textbox', { name: '连接名称' })).toBeFocused()
    expect(await clippedFields(modalBody, fields), String(width) + '名称取得焦点后').toEqual([])
    await page.keyboard.press('Tab')
    await page.keyboard.press('Tab')
    await expect(dialog.getByLabel('备注', { exact: true })).toBeFocused()
    expect(await clippedFields(modalBody, fields), String(width) + '备注取得焦点后').toEqual([])
    // Only show each schema; never save it, browse nodes, or connect to a device.
    for (const kind of ['simulator', 'modbus_tcp', 'modbus_rtu', 'opcua', 'mqtt', 'http']) {
      await protocol.selectOption(kind)
      expect(await clippedFields(modalBody, fields), width + 'px ' + kind).toEqual([])
    }
    await page.keyboard.press('Escape')
    await expect(dialog).toHaveCount(0)
    await expect(opener).toBeFocused()

    await page.goto(base.origin + '/#/connections/' + connection)
    const tabs = page.getByRole('tablist', { name: '通道详情' })
    const basic = tabs.getByRole('tab', { name: '基本信息' })
    await basic.focus()
    await expect(basic).toBeFocused()
    for (const name of ['点位', '实时数据', '实时日志', '状态记录']) {
      await page.keyboard.press('Tab')
      await expect(tabs.getByRole('tab', { name, exact: true })).toBeFocused()
      expect(await clippedFields(tabs, 'button[role=tab]'), width + 'px ' + name).toEqual([])
      if (name === '实时日志' || name === '状态记录') {
        await page.keyboard.press('Enter')
        await expect(tabs.getByRole('tab', { name, exact: true })).toHaveAttribute('aria-selected', 'true')
      }
    }
  }
})
