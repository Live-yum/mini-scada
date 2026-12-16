import { expect, test } from '@playwright/test'
import { readFile } from 'node:fs/promises'
import { loadRuntime } from '../helpers/runtime'

test('设备分组筛选真实测点，趋势按所选测点和范围查询；无历史库时不绘制假曲线', async ({ page }, info) => {
  const rt = loadRuntime()
  async function api(path: string, body: object) {
    const response = await fetch(rt.baseURL + '/api/v1' + path, {
      method: 'POST', headers: { Cookie: 'session=' + rt.session, Origin: rt.baseURL,
        'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf },
      body: JSON.stringify(body),
    })
    const json = await response.json()
    expect(response.ok, path + ': ' + JSON.stringify(json).slice(0, 220)).toBeTruthy()
    return json.data
  }

  const tag = Date.now().toString()
  const conn = await api('/connections', { name: '数据监测-验收-' + tag, protocol: 'simulator', description: '浏览器验收', options: {} })
  async function makePoint(suffix: string, deviceLabel?: string) {
    const code = 'MON' + tag + suffix
    const created = await api('/points', { connectionId: conn.id, code, name: '验收压力', type: 'float64', unit: 'kPa',
      scanMs: 1000, historyMode: 'off', historyMs: 1000, source: { kind: 'constant', value: 24.8 }, ...(deviceLabel ? { deviceLabel } : {}) })
    return { id: created.id as string, code }
  }
  const deviceA = '泵站-A-' + tag, deviceB = '泵站-B-' + tag
  const a = await makePoint('A', deviceA), b = await makePoint('B', deviceB), c = await makePoint('C')
  await api('/connections/' + conn.id + '/start', {})
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.setViewportSize({width:1440,height:900})
  await page.goto(rt.baseURL + '/#/realtime')
  const trendArea = page.getByRole('region', { name: '趋势区域' })
  await expect(trendArea).toContainText('选择下方测点')
  const sidebar = page.getByRole('complementary', { name: '设备分组' })
  const deviceSelect=page.getByLabel('选择设备',{exact:true})
  await expect(sidebar).toBeVisible()
  await expect(deviceSelect).toHaveCount(0)
  expect(await sidebar.boundingBox()).toEqual({x:277,y:114,width:204,height:770})
  const chart = await trendArea.boundingBox()
  expect([chart!.x,chart!.y,chart!.width]).toEqual([505,114,919])
  expect(Math.round(chart!.height)).toBe(403)
  await page.getByRole('button',{name:'收起设备分组'}).click()
  await expect(sidebar).toBeHidden()
  await expect(deviceSelect).toBeVisible()
  await page.getByRole('button',{name:'展开设备分组'}).click()
  await page.getByRole('button',{name:'全屏',exact:true}).click()
  expect((await trendArea.boundingBox())!.width).toBe(1440)
  await expect(sidebar).toBeHidden()
  await expect(deviceSelect).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(sidebar).toBeVisible()
  await sidebar.getByRole('textbox', { name: '搜索设备名称' }).fill(deviceA)
  await sidebar.getByRole('button', { name: '搜索', exact: true }).click()
  await expect(sidebar.getByRole('button', { name: new RegExp(deviceA) })).toBeVisible()
  await expect(sidebar.getByRole('button', { name: new RegExp(deviceB) })).toHaveCount(0)
  await sidebar.getByRole('button', { name: new RegExp(deviceA) }).click()

  const table = page.locator('.monitor-table')
  const rowA = table.locator('tbody tr').filter({ hasText: a.code })
  await expect(rowA).toContainText('24.8')
  await expect(rowA).toContainText('仿真')
  await expect(table).not.toContainText(b.code)
  await expect(table).not.toContainText(c.code)

  await expect(deviceSelect).toHaveCount(0)
  await page.getByRole('button',{name:'收起设备分组'}).click()
  await expect(deviceSelect).toHaveValue(deviceA)
  await page.getByRole('button',{name:'展开设备分组'}).click()
  await expect(deviceSelect).toHaveCount(0)
  const splitter = page.getByRole('separator',{name:'调整趋势区域高度'})
  await splitter.press('ArrowDown')
  expect((await trendArea.boundingBox())!.height).toBeGreaterThan(chart!.height)
  await splitter.press('Enter')
  const type=page.getByLabel('测点类型',{exact:true})
  await type.selectOption('bool')
  await expect(table).toContainText('暂无测点')
  await type.selectOption('float64')
  await expect(rowA).toContainText('24.8')
  const quality = await rowA.locator('td').nth(5).boundingBox()
  const actions = await rowA.locator('td').last().boundingBox()
  expect(quality!.x + quality!.width).toBeLessThanOrEqual(actions!.x)
  await page.screenshot({path:info.outputPath('monitor.png')})
  await rowA.getByRole('button', { name: a.code + ' 趋势' }).click()
  const live = page.getByRole('region',{name:'测点实时趋势'})
  await expect(live.locator('canvas').first()).toBeVisible()
  await trendArea.getByRole('button',{name:'表格',exact:true}).click()
  await expect(live.locator('tbody')).toContainText('24.8')
  await trendArea.getByRole('button',{name:'暂停显示'}).click()
  await expect(trendArea).toContainText('已暂停')
  const exported = page.waitForEvent('download')
  await trendArea.getByRole('button',{name:'导出当前趋势样本'}).click()
  const csv=await readFile(await (await exported).path(), 'utf8')
  expect(csv).toContain(a.code)
  expect(csv).toContain('"24.8","kPa","good"')
  expect(csv).not.toContain(b.code)
  await trendArea.getByRole('button',{name:'恢复刷新'}).click()
  await trendArea.getByRole('button',{name:'图表',exact:true}).click()
  // The disposable test server deliberately has no IoTDB.
  const actualResponse = page.waitForResponse(res => res.url().endsWith('/api/v1/values/history') && res.request().method() === 'POST')
  await trendArea.getByRole('button',{name:'历史',exact:true}).click()
  const panel = page.getByRole('region', { name: '测点历史趋势' })
  await expect(trendArea).toContainText(a.code)
  const actual = await actualResponse
  expect(actual.status()).toBe(503)
  await expect(panel.getByRole('alert')).toContainText(/历史/)
  await expect(panel.locator('canvas')).toHaveCount(0)

  // Fixture only for exercising successful chart rendering without starting IoTDB.
  let query: { pointIds: string[]; start: string; end: string } | undefined
  await page.route('**/api/v1/values/history', async route => {
    query = route.request().postDataJSON()
    const timeMs = Date.parse(query!.end)
    await route.fulfill({ json: { data: { nextCursor: '', items: [{ pointId: a.id, samples: [
      {timeMs: timeMs - 120_000, value: 24.8, quality: 'good'},
      {timeMs: timeMs - 60_000, value: null, quality: 'bad'},
      {timeMs: timeMs - 30_000, value: 26.5, quality: 'good'},
    ] }] } } })
  })
  await panel.getByRole('button', { name: '15 分钟', exact: true }).click()
  await expect(panel.locator('canvas').first()).toBeVisible()
  expect(query?.pointIds).toEqual([a.id])
  expect(Date.parse(query!.end) - Date.parse(query!.start)).toBe(15 * 60_000)
  await panel.getByRole('button', { name: '重置缩放', exact: true }).click()
  const previousStart = query!.start
  await trendArea.getByRole('button',{name:'上一时段'}).click()
  await expect.poll(()=>query?.end).toBe(previousStart)
  await trendArea.getByLabel('开始时间').fill('2099-01-01T12:00')
  await expect(trendArea.getByRole('alert')).toContainText('结束时间必须晚于开始时间')
  await trendArea.getByRole('button',{name:'实时',exact:true}).click()
  await expect(live.locator('canvas').first()).toBeVisible()

  await sidebar.getByRole('button', { name: '未设置标签', exact: true }).click()
  await expect(panel).toHaveCount(0)
  await expect(trendArea).toContainText('选择下方测点')
  await expect(table).toContainText(c.code)
  await expect(table).not.toContainText(a.code)
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(trendArea).toBeVisible()
  await expect(table).toBeVisible()
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBe(390)
  expect(errors).toEqual([])
})

test('1366 数据监测行选择、动态样本冻结和恢复', async ({page})=>{
  const rt=loadRuntime()
  const api=async(path:string,body:object)=>{
    const r=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
    expect(r.ok).toBeTruthy()
    return (await r.json()).data
  }
  const code='PAUSE'+Date.now()
  const channel=await api('/connections',{name:code,protocol:'simulator',options:{}})
  await api('/points',{connectionId:channel.id,code,name:'实时压力',unit:'kPa',type:'float64',scanMs:250,historyMode:'off',source:{kind:'sine',offset:10,amplitude:3,periodMs:7000,epochMs:10000}})
  await api('/connections/'+channel.id+'/start',{})
  try{
    await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
    await page.setViewportSize({width:1366,height:768})
    await page.goto(rt.baseURL+'/#/realtime')
    await page.getByLabel('搜索测点代码、名称或别名').fill(code)
    await page.getByRole('button',{name:'搜索测点',exact:true}).click()
    const row=page.locator('.monitor-table tbody tr').filter({hasText:code})
    await expect(row.getByRole('button')).toBeInViewport()
    await row.locator('td').first().click()
    await expect(page.locator('.monitor-title')).toContainText('实时压力 · kPa')
    const reading=row.locator('td').nth(4)
    await expect(reading).toContainText('kPa')
    await page.getByRole('button',{name:'暂停显示'}).click()
    const before=await reading.innerText()
    await page.waitForTimeout(1500)
    await expect(reading).toHaveText(before)
    await page.getByRole('button',{name:/冻结 · 恢复实时/}).click()
    await expect(reading).not.toHaveText(before)
  }finally{await api('/connections/'+channel.id+'/stop',{})}
  const mobile=await page.context().newPage()
  await mobile.setViewportSize({width:390,height:844})
  await mobile.goto(rt.baseURL+'/#/realtime')
  const mobileSidebar=mobile.getByRole('complementary',{name:'设备分组'})
  const mobileSelect=mobile.getByLabel('选择设备',{exact:true})
  await expect(mobileSidebar).toBeHidden()
  await expect(mobileSelect).toBeVisible()
  const expand=mobile.getByRole('button',{name:'展开设备分组',exact:true})
  await expect(expand).toBeVisible()
  await expect(expand).toHaveText('展开设备分组')
  await expand.click()
  await expect(mobileSidebar).toBeVisible()
  await expect(mobileSelect).toHaveCount(0)
  const collapse=mobile.getByRole('button',{name:'收起设备分组',exact:true})
  await expect(collapse).toBeFocused()
  await collapse.press('Space')
  await expect(mobileSidebar).toBeHidden()
  await expect(mobileSelect).toBeVisible()
  await mobile.close()

})
