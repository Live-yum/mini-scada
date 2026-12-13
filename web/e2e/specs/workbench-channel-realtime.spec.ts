import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('通道实时数据只刷新当前页，停用后旧值过期，状态变化重开可查', async ({ page }) => {
  test.setTimeout(90_000)
  const { baseURL: base, session, csrf } = loadRuntime()
  async function api(path: string, method = 'GET', body?: unknown) {
    const res = await fetch(base + '/api/v1' + path, {
      method, headers: { Cookie: 'session=' + session, Origin: base, 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const j = await res.json()
    expect(res.ok, method + ' ' + path + ' ' + JSON.stringify(j)).toBe(true)
    return j.data
  }

  const run = Date.now().toString(36)
  const channel = await api('/connections', 'POST', { name: '实时通道回归 ' + run, protocol: 'simulator', options: {} })
  const url = '/connections/' + channel.id
  const code = 'LIVE.' + run
  const point = await api('/points', 'POST', {
    connectionId: channel.id, code, name: '压力样本', type: 'float64', unit: 'kPa',
    scanMs: 250, historyMode: 'off', source: { kind: 'constant', value: 42.5 },
  })
  try {
    await api(url + '/start', 'POST', {})
    await page.context().addCookies([{ name: 'session', value: session, domain: '127.0.0.1', path: '/' }])
    const valueCalls: string[][] = []
    const browserLifecycle: string[] = []
    page.on('request', request => {
      if (request.url().endsWith('/api/v1/values/latest')) valueCalls.push(request.postDataJSON().pointIds)
      if (request.method() === 'POST' && /\/connections\/[^/]+\/(start|stop|restart)$/.test(request.url())) browserLifecycle.push(request.url())
    })
    await page.goto(base + '/#' + url + '?channelTab=realtime')
    const tab = (name: string) => page.getByRole('tab', { name, exact: true })
    const row = page.getByRole('row').filter({ hasText: code })
    await expect(row.getByRole('cell').nth(2)).toHaveText('42.5 kPa', { timeout: 25_000 })
    await expect(row.getByRole('cell').nth(3)).toHaveText('正常（仿真）', { timeout: 25_000 })
    await expect(page.getByText('自动刷新 · 3 秒', { exact: true })).toBeVisible()
    await expect(page.getByText(/^最后更新：/)).toBeVisible()
    for (let i = 0; i < 10; i++) {
      await tab('点位').click()
      await tab('实时数据').click()
    }
    await tab('点位').click()
    const inactive = valueCalls.length
    await page.waitForTimeout(3400)
    expect(valueCalls).toHaveLength(inactive)
    await tab('实时数据').click()
    const refresh = page.getByRole('button', { name: '立即刷新' })
    await expect(refresh).toBeEnabled()
    const before = valueCalls.length
    const response = page.waitForResponse(r => r.url().endsWith('/api/v1/values/latest') && r.ok())
    await refresh.click()
    await response
    expect(valueCalls.length).toBeGreaterThan(before)
    expect(valueCalls.length).toBeGreaterThan(0)
    expect(valueCalls.every(ids => ids.length === 1 && ids[0] === point.id)).toBe(true)

    await api(url + '/stop', 'POST', {})
    await refresh.click()
    await expect(page.getByText('通道未连接，缓存值仅供参考')).toBeVisible({ timeout: 20_000 })
    await expect(row.getByRole('cell').nth(2)).toHaveText('42.5 kPa')
    await expect(row.getByRole('cell').nth(3)).toHaveText('过期（仿真）')

    await tab('状态记录').click()
    const timeline = page.getByRole('table', { name: '状态变化时间线' })
    await expect(timeline.getByRole('cell', { name: '已连接', exact: true }).first()).toBeVisible({ timeout: 15_000 })
    const connected = timeline.getByRole('row').filter({ has: page.getByRole('cell', { name: '采样正常', exact: true }) }).first()
    await expect(connected.getByRole('cell').first()).not.toHaveText('—')
    const eventId = await connected.getAttribute('id')
    expect(eventId).toMatch(/^channel-event-/)
    await expect(timeline.getByRole('cell', { name: '连接中', exact: true }).first()).toBeVisible()
    await tab('实时日志').click()
    await expect(page.getByText('记录通道状态事件，不是测点历史。')).toBeVisible()
    await tab('状态记录').click()
    await expect(page).toHaveURL(/channelTab=status/)
    await page.reload()
    await expect(timeline.locator('[id="' + eventId + '"]')).toBeVisible({ timeout: 25_000 })
    expect(browserLifecycle).toEqual([])
  } finally {
    await api(url + '/stop', 'POST', {})
  }
})
