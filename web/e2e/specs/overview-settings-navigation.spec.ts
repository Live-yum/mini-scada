import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test.beforeEach(async ({page}) => {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
})

test('概览各目标只有一个跳转，保留连接详情和可聚焦的管理入口', async ({page}) => {
  const {baseURL} = loadRuntime()
  const id = 'a'.repeat(32)
  await page.route('**/api/v1/overview', route => route.fulfill({json:{data:{
    connections:3, points:10, collector:'running', historian:'configured', historyQueued:2,
    historyQueueKnown:true, historyQueuedBytes:100, historyMemoryQueued:1, historyMemoryCapacity:100, historyDropped:0,
    connectionSummary:{total:3, enabled:2, disabled:1, connected:1, connecting:0, abnormal:1, unknown:0, scanned:2},
    attention:{items:[{id, name:'隔离演示连接', protocol:'simulator', description:'验收用', state:'error'}], total:2, truncated:true},
  }}}))
  await page.goto(baseURL+'/#/overview',{waitUntil:'domcontentloaded'})
  const main = page.getByRole('main')
  await expect(main.getByRole('heading',{name:'运行概览'})).toBeVisible()
  await expect(main.getByText('待补传历史',{exact:true})).toBeVisible()
  await expect(main.getByText('待处理连接',{exact:true})).toBeVisible()
  for (const where of ['/connections','/points','/settings/historian','/settings/status']) {
    await expect(main.locator(`a[href="#${where}"]`)).toHaveCount(1)
  }
  await expect(main.getByRole('row').filter({hasText:'隔离演示连接'}).getByRole('link',{name:'查看详情'}))
    .toHaveAttribute('href','#/connections/'+id)
  const link = main.getByRole('link',{name:/采集连接/})
  await link.focus()
  await expect(link).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/#\/connections$/)
})

test('基础设置仅展示信息，所有配置保留在同一个导航中', async ({page}) => {
  const {baseURL} = loadRuntime()
  await page.goto(baseURL+'/#/settings/general',{waitUntil:'domcontentloaded'})
  const main = page.getByRole('main')
  await expect(main.getByRole('heading',{name:'系统概览'})).toBeVisible()
  await expect(main.getByText('北京时间',{exact:true})).toBeVisible()
  await expect(main.getByRole('button',{name:'刷新'})).toBeVisible()
  await expect(main.getByRole('link')).toHaveCount(0)
  const nav = page.locator('#context-nav')
  if (!await nav.isVisible()) await page.getByRole('button',{name:'展开二级导航'}).click()
  for (const destination of ['基础设置','历史数据库','采集与导入限制','运行状态','日志','备份恢复','管理员安全']) {
    await expect(nav.getByRole('link',{name:destination,exact:true})).toHaveCount(1)
  }
  const backup = nav.getByRole('link',{name:'备份恢复',exact:true})
  await backup.focus()
  await expect(backup).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/#\/settings\/backup$/)
  await expect(main.getByRole('heading',{name:'备份恢复'})).toBeVisible()
})
