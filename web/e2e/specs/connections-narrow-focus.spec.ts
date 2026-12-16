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

test('390px 与 360px：连接表单焦点、详情标签的键盘与深链保持可用', async ({ page }) => {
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
    const detailNonce = await page.evaluate(() => {
      document.documentElement.dataset.detailNonce = 'reused-route'
      return document.documentElement.dataset.detailNonce
    })
    await basic.focus()
    await expect(basic).toBeFocused()
    await expect(tabs.locator('button[role=tab][tabindex="0"]')).toHaveCount(1)
    await page.keyboard.press('Tab')
    await expect(page.getByRole('tabpanel',{name:'基本信息',exact:true})).toBeFocused()
    await page.keyboard.press('Shift+Tab')
    await expect(basic).toBeFocused()
    for (const name of ['点位', '实时数据', '实时日志', '状态记录']) {
      await page.keyboard.press('ArrowRight')
      const current=tabs.getByRole('tab',{name,exact:true})
      await expect(current).toBeFocused()
      await expect(current).toHaveAttribute('aria-selected','false')
      await expect(basic).toHaveAttribute('aria-selected','true')
      expect(await clippedFields(tabs, 'button[role=tab]'), width + 'px ' + name).toEqual([])
    }
    await page.keyboard.press('Home')
    await expect(basic).toBeFocused()
    await page.keyboard.press('End')
    const status=tabs.getByRole('tab',{name:'状态记录',exact:true})
    await expect(status).toBeFocused()
    await page.keyboard.press('Space')
    await expect(status).toHaveAttribute('aria-selected','true')
    await expect(page).toHaveURL(/channelTab=status/)
    await expect(page.getByRole('tabpanel',{name:'状态记录',exact:true})).toBeVisible()
    await page.keyboard.press('ArrowLeft')
    const logs=tabs.getByRole('tab',{name:'实时日志',exact:true})
    await expect(logs).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(logs).toHaveAttribute('aria-selected','true')
    await expect(page.getByRole('tabpanel',{name:'实时日志',exact:true})).toBeVisible()
    // Reuse the same mounted connection component with incoming route state.
    await page.evaluate(id => { location.hash = '/connections/'+id+'?channelTab=points&pointsQ=synthetic&treeQ=%E4%BB%BF%E7%9C%9F' },connection)
    expect(await page.evaluate(()=>document.documentElement.dataset.detailNonce)).toBe(detailNonce)
    await expect(tabs.getByRole('tab',{name:'点位',exact:true})).toHaveAttribute('aria-selected','true')
    const panel=page.getByRole('tabpanel',{name:'点位',exact:true})
    await expect(panel.getByLabel('搜索本连接点位代码或名称')).toHaveValue('synthetic')
    await expect(page.getByRole('searchbox',{name:'搜索连接名称、分组或备注'})).toHaveValue('仿真')
  }
})
