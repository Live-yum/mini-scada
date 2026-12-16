import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

function quickQuery(url: string) {
 const u = new URL(url)
 return u.pathname === '/api/v1/points' && u.searchParams.get('pageSize') === '12'
}

test('全局测点搜索仅明确提交时走本机现有只读 API，经键盘在新页预选历史测点', async ({ page }) => {
 const rt = loadRuntime()
 const api = async (path: string, body: unknown) => {
  const r = await fetch(rt.baseURL + '/api/v1' + path, { method: 'POST',
   headers: { Cookie:'session='+rt.session, Origin:rt.baseURL, 'X-CSRF-Token':rt.csrf, 'Content-Type':'application/json' },
   body: JSON.stringify(body) })
  expect(r.ok).toBe(true)
  return (await r.json()).data
 }
 const channel = await api('/connections', { name:'工作台测点搜索合成通道', protocol:'simulator', options:{} })
 const point = await api('/points', { connectionId:channel.id, code:'SHELL-QUICK-DEMO', name:'全局搜索合成测点',
  type:'float64', scanMs:1000, source:{kind:'constant', value:42}, historyMode:'off' })
 const queries: URL[] = []
 let historyWrites = 0
 page.context().on('request', req => {
  const u = new URL(req.url())
  if (quickQuery(req.url())) queries.push(u)
  if (u.pathname === '/api/v1/values/history' && req.method() === 'POST') historyWrites++
 })
 await page.context().addCookies([{ name:'session', value:rt.session, domain:'127.0.0.1', path:'/' }])
 await page.goto(rt.baseURL + '/#/overview',{waitUntil:'domcontentloaded'})
 const button = page.getByRole('button', { name:'全局搜索测点' })
 await expect(button).toBeVisible()
 expect(queries).toHaveLength(0)
 await button.focus()
 await page.keyboard.press('Control+k')
 const dialog = page.getByRole('dialog', { name:'全局搜索测点' })
 const field = dialog.getByRole('searchbox')
 await expect(field).toBeFocused()
 await field.fill('测'.repeat(41))
 await field.press('Enter')
 await expect(dialog.getByRole('alert')).toContainText('120 字节')
 expect(queries).toHaveLength(0)
 await field.fill('shell-quick-demo')
 expect(queries).toHaveLength(0)
 await field.press('Enter')
 const result = dialog.getByRole('link', { name:/全局搜索合成测点/ })
 await expect(result).toBeVisible()
 expect(queries.map(q=>q.searchParams.get('q'))).toEqual(['shell-quick-demo'])
 await expect(result).toHaveAttribute('target','_blank')
 await expect(result).toHaveAttribute('href',new RegExp('alarmPoint='+point.id))
 await field.press('ArrowDown')
 await expect(result).toBeFocused()
 const popupWait = page.waitForEvent('popup')
 await result.press('Enter')
 const popup = await popupWait
 await expect(popup).toHaveURL(/#\/history\?alarmPoint=/)
 await expect(popup.getByRole('list',{name:'已选测点代码'}).getByText('SHELL-QUICK-DEMO',{exact:true})).toBeVisible()
 await expect(page).toHaveURL(/#\/overview$/)
 await expect(button).toBeFocused()
 expect(historyWrites).toBe(0)
})

test('搜索不接受过期响应，窄屏 Escape 恢复触发器，失败不展示旧数据', async ({ page }) => {
 const rt = loadRuntime()
 let planned = false
 let release: () => void = () => {}
 const gate = new Promise<void>(resolve => { release = resolve })
 let firstCompleted = false
 await page.route(u => quickQuery(u.href), async route => {
  const q = new URL(route.request().url()).searchParams.get('q')
  if (q === '旧请求') {
   planned = true
   await gate
   try { await route.fulfill({ json:{data:{total:1, items:[{id:'a'.repeat(32),name:'不得露出的旧响应',code:'OLD'}]}} }) }
   catch { /* the browser has already cancelled it */ }
   firstCompleted = true
  } else if (q === '权限失效') await route.fulfill({ status:403, json:{error:{message:'synthetic'}} })
  else await route.fulfill({ json:{data:{total:0,items:[]}} })
 })
 await page.setViewportSize({width:390,height:760})
 await page.goto(rt.baseURL+'/#/overview',{waitUntil:'domcontentloaded'})
 const button = page.getByRole('button',{name:'全局搜索测点'})
 await expect(page.getByRole('button',{name:'登录',exact:true})).toBeVisible()
 await expect(button).toHaveCount(0)
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.reload({waitUntil:'domcontentloaded'})
 await expect(button).toBeInViewport({ratio:1})
 await button.click()
 const dialog = page.getByRole('dialog',{name:'全局搜索测点'})
 const field = dialog.getByRole('searchbox')
 try {
  await field.fill('旧请求')
  await field.press('Enter')
  await expect.poll(()=>planned).toBe(true)
  await field.fill('新请求')
  await field.press('Enter')
  await expect(dialog.getByRole('status')).toHaveText(/没有找到匹配的测点/)
  release()
  await expect.poll(()=>firstCompleted).toBe(true)
  await expect(dialog.getByText('不得露出的旧响应')).toHaveCount(0)
  await field.fill('权限失效')
  await field.press('Enter')
  await expect(dialog.getByRole('alert')).toContainText('无法搜索测点')
  await expect(dialog.getByRole('link')).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(button).toBeFocused()
 } finally { release() }
})
