import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('测点工作区在桌面和窄屏保持操作、分页和当前导航可见', async ({ page }, testInfo) => {
  const { baseURL, session, csrf } = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: session, domain: '127.0.0.1', path: '/' }])
  async function create(path: string, data: object) {
    const response = await page.request.post(baseURL + '/api/v1/' + path, {
      headers: { Origin: baseURL, 'X-CSRF-Token': csrf }, data,
    })
    expect(response.ok()).toBeTruthy()
    return (await response.json()).data
  }
  const key = Date.now().toString(36)
  const channel = await create('connections', { name: '循环水系统 ' + key, protocol: 'simulator', options: {} })
  await create('points', { connectionId: channel.id, code: 'PT.' + key, name: '出口压力', type: 'float64',
    unit: 'kPa', scanMs: 1000, historyMode: 'off', source: { kind: 'constant', value: 0 } })
  for (const width of [1440, 360]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto(baseURL + '/#/points?channelId=' + channel.id)
    await page.reload()
    const header = page.locator('.workbench-header')
    await expect(header.getByRole('heading', { name: '测点管理' })).toBeVisible()
    const pager = page.getByRole('group', { name: '测点列表分页' })
    await expect(pager.getByRole('status')).toContainText('共')
    await expect(pager.getByRole('button', { name: '上一页' })).toBeDisabled()
    for (const item of [header, header.getByRole('button', { name: '新增测点' }), pager,
      page.locator('#context-nav .nav-secondary-item.active')]) {
      await expect(item).toBeVisible()
      const box = (await item.boundingBox())!
      expect(box.x).toBeGreaterThanOrEqual(-1)
      expect(box.x + box.width).toBeLessThanOrEqual(width + 1)
    }
    await page.screenshot({ path: testInfo.outputPath('points-' + width + '.png') })
    if (width === 360) {
      const table = page.getByRole('region', { name: '测点列表滚动区' })
      expect((await table.boundingBox())!.y).toBeLessThan(600)
      await expect(page.locator('.batch-actions')).toBeHidden()
      const search = page.getByRole('button', { name: '搜索', exact: true })
      const input = page.getByLabel('搜索测点代码、名称或别名')
      expect(Math.abs((await input.boundingBox())!.y - (await search.boundingBox())!.y)).toBeLessThan(3)
      const select = page.getByLabel('本页全选')
      await select.check()
      await expect(page.getByRole('button', { name: '批量启用' })).toBeEnabled()
      await select.uncheck()
      await expect(page.locator('.batch-actions')).toBeHidden()
    }
  }
})
