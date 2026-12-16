import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('工作台保留报警规则启停配置，活动报警不被停用伪造恢复',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined?{}:{'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const j=await r.json();expect(r.ok,JSON.stringify(j)).toBe(true);return j.data
 }
 const code='alarm-life-'+Date.now().toString(36)
 const c=await api('/connections','POST',{name:code,protocol:'simulator'})
 const p=await api('/points','POST',{connectionId:c.id,code,name:'规则启停仿真',type:'float64',scanMs:100,historyMode:'off',source:{kind:'constant',value:14}})
 const rule=await api('/alarms/rules','POST',{pointId:p.id,comparator:'high',threshold:10})
 const root='/alarms/rules/'+rule.id
 const readRule=async()=>(await api('/alarms/rules?pointId='+p.id)).rules[0]
 const readEvents=async()=>(await api(root+'/events')).items
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/alarms')
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const choose=()=>page.getByRole('button',{name:new RegExp(code+'.*高限 10')}).click()
 await choose()
 await button('停用规则').click()
 await expect(page.getByRole('status').filter({hasText:'历史事件保留'})).toBeVisible()
 await expect.poll(async()=>(await readRule()).configurationVersion).toBe('2')
 await page.reload()
 await choose()
 await expect(button('启用规则')).toBeVisible()
 await api('/connections/'+c.id+'/start','POST')
 await page.waitForTimeout(700)
 expect(await readEvents()).toEqual([])
 await button('启用规则').click()
 await expect.poll(async()=>(await readEvents())[0]?.kind).toBe('activated')
 await button('停用规则').click()
 await expect(page.getByRole('alert')).toContainText('报警仍激活')
 expect((await readRule()).enabled).toBe(true)
 expect((await readEvents()).map((item:any)=>item.kind)).toEqual(['activated'])
})

test('两份管理会话确认同一次激活，刷新后按服务端时间查质量和趋势',async({page,browser})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:body===undefined?undefined:JSON.stringify(body)})
  const j=await r.json();expect(r.ok,path+' '+r.status).toBe(true);return j.data
 }
 const code='alarm-pair-'+Date.now().toString(36)
 const c=await api('/connections','POST',{name:code,protocol:'simulator'})
 const p=await api('/points','POST',{connectionId:c.id,code,name:'并发确认仿真',type:'float64',scanMs:100,historyMode:'interval',historyMs:10000,source:{kind:'constant',value:14}})
 const rule=await api('/alarms/rules','POST',{pointId:p.id,comparator:'high',threshold:10})
 const events=()=>api('/alarms/rules/'+rule.id+'/events').then(r=>r.items)
 const other=await browser.newContext()
 try{
  const second=await other.newPage()
  // A fresh login to the same isolated synthetic admin used by global setup.
  const login=await other.request.post(rt.baseURL+'/api/v1/auth/login',{headers:{Origin:rt.baseURL},data:{username:'admin',password:'synthetic-playwright-e2e'}})
  expect(login.ok()).toBe(true)
  const cookie=(await other.cookies(rt.baseURL)).find(c=>c.name==='session')
  expect(Boolean(cookie?.value&&cookie.value!==rt.session)).toBe(true)
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  await api('/connections/'+c.id+'/start','POST')
  await expect.poll(async()=>(await events())[0]?.kind).toBe('activated')
  const pair=[page,second]
  const choose=async(view:typeof page)=>view.getByRole('button',{name:new RegExp(code+'.*高限 10')}).click()
  const history=(view:typeof page)=>view.getByRole('table',{name:'事件历史'})
  const ack=(view:typeof page)=>history(view).getByRole('button',{name:'确认 #1',exact:true})
  await Promise.all(pair.map(async view=>{
    await view.goto(rt.baseURL+'/#/alarms')
    await choose(view)
    await expect(ack(view)).toBeVisible()
  }))
  await Promise.all(pair.map(view=>ack(view).click()))
  expect((await events()).map((e:any)=>e.kind)).toEqual(['activated'])
  await Promise.all(pair.map(view=>view.getByRole('dialog',{name:'确认报警',exact:true})
    .getByRole('button',{name:'确认报警',exact:true}).click()))
  for(const view of pair)await expect(history(view).getByText('已确认',{exact:true})).toHaveCount(2)
  const ledger=await events()
  expect(ledger.map((e:any)=>e.kind).sort()).toEqual(['acknowledged','activated'])
  const confirmed=ledger.find((e:any)=>e.kind==='acknowledged')
  expect(confirmed.activationSequence).toBe('1')
  expect(Number.isFinite(Date.parse(confirmed.occurredAt))).toBe(true)
  for(const view of pair){
    await view.reload()
    await choose(view)
    const table=history(view)
    await expect(ack(view)).toHaveCount(0)
    await expect(table.locator('tbody tr')).toHaveCount(2)
    for(const entry of ledger){
      const eventRow=table.locator('tbody tr').filter({has:view.locator('td:nth-child(2)').filter({hasText:entry.kind==='activated'?'触发':'已确认'})})
      await expect(eventRow.locator('time')).toHaveAttribute('datetime',entry.occurredAt)
    }
  }
  const context=page.getByRole('group',{name:'报警测点'})
  const inspect=context.getByRole('button',{name:'查看测点质量'})
  await inspect.click()
  await expect(context).toContainText('质量快照：良好')
  await expect(context.locator('time')).toHaveCount(1)
  await page.route('**/api/v1/values/latest',r=>r.fulfill({status:503,json:{error:{message:'synthetic unavailable'}}}),{times:1})
  await inspect.click()
  await expect(context.getByRole('alert')).toContainText('读取失败')
  await expect(context.locator('time')).toHaveCount(0)
  await page.route('**/api/v1/values/latest',r=>r.fulfill({json:{data:{items:[{pointId:p.id,quality:'good',value:14,receivedTime:'invalid'}]}}}),{times:1})
  await inspect.click()
  await expect(context).toContainText('质量快照：未知')
  await expect(context.locator('time')).toHaveCount(0)
  await inspect.click()
  await expect(context).toContainText('质量快照：良好')
  await context.getByRole('link',{name:'查看测点趋势'}).click()
  await expect(page).toHaveURL(new RegExp('/history[?]alarmPoint='+p.id+'$'))
  await expect(page.getByRole('list',{name:'已选测点代码'}).getByText(code,{exact:true})).toBeVisible()
  await second.goto(rt.baseURL+'/#/history?alarmPoint=invalid')
  await expect(second.getByText('未能定位测点，请手动选择。')).toBeVisible()
  await expect(second.locator('.history-point-picker').getByText('未选择',{exact:true})).toBeVisible()
  await expect(second.getByRole('list',{name:'已选测点代码'})).toHaveCount(0)
  expect(await events()).toEqual(ledger)
  const diagnostics=await api('/settings')
  const historyStages=diagnostics.history.eventQueue.timing
  expect(historyStages.wait.window).toBe(256)
  expect(historyStages.wait.samples).toBeGreaterThan(0)
  expect(historyStages.sampler.samples).toBeGreaterThan(0)
  expect(historyStages.sampler.maxUs).toBeGreaterThanOrEqual(historyStages.sampler.p95Us)
  expect(diagnostics.history.outboxTiming.ack.window).toBe(256)
  const alarmStats=diagnostics.alarms
  expect(alarmStats.capacity).toBe(1024)
  expect(alarmStats.timing.window).toBe(256)
  expect(alarmStats.timing.samples).toBeGreaterThan(0)
  expect(alarmStats.timing.totalP95Us).toBeGreaterThanOrEqual(alarmStats.timing.queueP95Us)
  expect(alarmStats.timing.totalP95Us).toBeGreaterThanOrEqual(alarmStats.timing.serviceP95Us)
  expect(alarmStats.timing.totalMaxUs).toBeGreaterThanOrEqual(alarmStats.timing.totalP95Us)
  await page.goto(rt.baseURL+'/#/settings/status')
  const panel=page.getByRole('region',{name:'报警处理耗时'})
  await expect(panel).toContainText('入队至完成 P95')
  await expect(panel.getByText(/^\d+\.\d{3} ms$/)).toHaveCount(4)
  await expect(panel).not.toContainText('暂无已完成')
  const historyPanel=page.getByRole('region',{name:'历史处理耗时'})
  await expect(historyPanel).toContainText('采样处理')
  await expect(historyPanel).toContainText('本地确认')
  await expect(historyPanel.locator('dd').nth(1)).toContainText(/P95 \d+\.\d{3} ms/)
  await expect(historyPanel.locator('dd').nth(2)).toContainText(/P95 \d+\.\d{3} ms/)
 }finally{
  await other.close()
  await api('/connections/'+c.id+'/stop','POST')
 }
})
