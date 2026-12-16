import {expect,test,type Locator} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

const fits=(target:Locator)=>target.evaluate(el=>el.scrollWidth<=el.clientWidth+1)

test('趋势：长测点完整可见，键盘选择及窄屏日期、查询和翻页保持可用',async({page})=>{
 const rt=loadRuntime()
 const point={id:'1'.repeat(32),code:'DEMO.FILTER.PRESSURE.SOUTH.STATION.LONG',name:'南站过滤系统差压测点（历史归档）',type:'float64',archived:true}
 const second={id:'2'.repeat(32),code:'DEMO.FILTER.RETURN_FLOW',name:'回流流量测点',type:'float64',archived:false}
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.route(url=>url.pathname==='/api/v1/points'&&url.searchParams.get('includeArchived')==='1',async route=>{
  const url=new URL(route.request().url())
  const n=Number(url.searchParams.get('page'))
  await route.fulfill({json:{data:{items:n===1?[point]:[second],page:n,pageSize:20,total:21}}})
 })
 const calls:Array<{pointIds:string[];start:string;end:string;cursor?:string}>=[]
 await page.route('**/api/v1/values/history',async route=>{
  const body=route.request().postDataJSON()
  calls.push(body)
  await route.fulfill({json:{data:{nextCursor:body.cursor?'':'older',items:[{pointId:point.id,samples:[]}]}}})
 })
 await page.setViewportSize({width:1280,height:850})
 await page.goto(rt.baseURL+'/#/history')
 await page.getByRole('button',{name:'临时查询',exact:true}).click()
 const picker=page.getByRole('complementary',{name:'历史测点选择'})
 const table=picker.getByRole('table',{name:'可选历史测点'})
 const row=table.getByRole('row').filter({hasText:point.code})
 await expect(row).toContainText(point.name)
 await expect(row).toContainText('已归档')
 expect(await fits(table)).toBe(true)
 const choice=row.getByRole('button',{name:'选择',exact:true})
 await choice.focus()
 await page.keyboard.press('Space')
 await expect(row.getByRole('button',{name:'已选择',pressed:true})).toBeFocused()
 await expect(picker.getByRole('list',{name:'已选测点代码'})).toContainText(point.code)
 const pickerPages=picker.getByRole('navigation',{name:'历史测点分页'})
 await pickerPages.getByRole('button',{name:'下一页测点'}).click()
 await expect(table.getByRole('row').filter({hasText:second.code})).toBeVisible()
 await pickerPages.getByRole('button',{name:'上一页测点'}).click()
 await expect(row.getByRole('button',{name:'已选择',pressed:true})).toBeVisible()

 await page.setViewportSize({width:390,height:820})
 const start=page.getByLabel('开始时间',{exact:true}),end=page.getByLabel('结束时间',{exact:true})
 await expect(start).toBeVisible();await expect(end).toBeVisible()
 const startBox=await start.boundingBox(),endBox=await end.boundingBox()
 expect(endBox!.y).toBeGreaterThan(startBox!.y)
 expect(endBox!.x+endBox!.width).toBeLessThanOrEqual(390)
 expect(await fits(table)).toBe(true)
 expect(await fits(pickerPages)).toBe(true)
 await start.fill('2026-12-15T09:00')
 await end.fill('2026-12-15T10:00')
 const query=page.getByRole('group',{name:'查询与分页'})
 await query.getByRole('button',{name:'查询',exact:true}).click()
 const next=query.getByRole('button',{name:'下一页',exact:true})
 await expect(next).toBeEnabled()
 await next.click()
 await expect(page.locator('.history-meta')).toContainText('第 2 页')
 await expect(next).toBeDisabled()
 expect(calls).toHaveLength(2)
 expect(calls[0].pointIds).toEqual([point.id])
 expect(calls[1].cursor).toBe('older')
 expect(calls[1].start).toBe(calls[0].start)
 expect(calls[1].end).toBe(calls[0].end)
 expect(Date.parse(calls[0].end)-Date.parse(calls[0].start)).toBe(3_600_000)
 await expect(page.getByRole('button',{name:'导出原始 CSV'})).toBeVisible()
})

test('报警：桌面规则和事件同顶，窄屏表格可滚动且不会改变确认语义',async({page})=>{
 const rt=loadRuntime()
 const id='3'.repeat(32),ruleId='4'.repeat(32)
 const code='DEMO.TREATMENT.WEST.STATION.SUPPLY.PRESSURE.VERY.LONG'
 const point={id,code,name:'西站供水主管压力测点（合成）',type:'float64',archived:false}
 const rule={id:ruleId,pointId:id,pointArchived:false,enabled:true,configurationVersion:'1',severity:'critical',comparator:'high',threshold:40,durationMs:0,maxGapMs:0}
 const at='2026-12-15T09:00:00Z'
 const activated={sequence:'18446744073709551600',kind:'activated',occurredAt:at}
 const recovered={sequence:'18446744073709551601',kind:'recovered',occurredAt:'2026-12-15T09:01:00Z',activationSequence:activated.sequence}
 let ack=0
 let finishAck = () => {}
 const heldAck = new Promise<void>(resolve=>{finishAck=resolve})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.route(url=>url.pathname==='/api/v1/points'&&url.searchParams.get('pageSize')==='50',route=>route.fulfill({json:{data:{items:[point]}}}))
 await page.route(url=>url.pathname==='/api/v1/alarms/rules',route=>route.fulfill({json:{data:{rules:[rule]}}}))
 await page.route('**/alarms/rules/'+ruleId+'/events?**',route=>route.fulfill({json:{data:{items:[activated,recovered]}}}))
 await page.route('**/alarms/rules/'+ruleId+'/activations/'+activated.sequence+'/ack',async route=>{
  expect(route.request().method()).toBe('POST')
  expect(route.request().postData()).toBeNull()
  ack++
  await heldAck
  return route.fulfill({json:{data:{created:true,event:{sequence:'18446744073709551602',kind:'acknowledged',occurredAt:at,activationSequence:activated.sequence,actor:'合成测试'}}}})
 })
 await page.setViewportSize({width:1280,height:850})
 await page.goto(rt.baseURL+'/#/alarms')
 const rules=page.getByRole('region',{name:'报警规则'}),events=page.getByRole('region',{name:'报警事件',exact:true})
 const button=rules.getByRole('button',{name:new RegExp(code)})
 await expect(button).toBeVisible()
 await expect(events.getByText('请选择规则',{exact:true})).toBeVisible()
 const rb=await rules.boundingBox(),eb=await events.boundingBox()
 expect(Math.abs(rb!.y-eb!.y)).toBeLessThanOrEqual(2)
 await button.focus()
 await page.keyboard.press('Enter')
 await expect(button).toHaveAttribute('aria-pressed','true')
 const table=events.getByRole('table',{name:'事件历史'})
 await expect(table.getByText('触发',{exact:true})).toBeVisible()
 await expect(events.getByRole('link',{name:'查看测点趋势'})).toBeVisible()
 await page.setViewportSize({width:390,height:820})
 expect((await events.boundingBox())!.y).toBeGreaterThan((await rules.boundingBox())!.y)
 const scroll=events.getByRole('region',{name:'事件历史表格'})
 expect((await scroll.boundingBox())!.width).toBeLessThanOrEqual((await events.boundingBox())!.width)
 await scroll.focus()
 await expect(scroll).toBeFocused()
 const action=table.getByRole('button',{name:'确认 #'+activated.sequence,exact:true})
 await action.focus()
 await page.keyboard.press('Enter')
 const confirmation=page.getByRole('dialog',{name:'确认报警',exact:true})
 await expect(confirmation.getByRole('button',{name:'取消',exact:true})).toBeFocused()
 await expect(confirmation).toContainText(point.name)
 await expect(confirmation).toContainText(code)
 await expect(confirmation).toContainText('#'+activated.sequence)
 await expect(confirmation.locator('time')).toHaveCount(2)
 await expect(confirmation.locator('time').first()).toHaveAttribute('datetime',at)
 await expect(confirmation.locator('time').last()).toHaveAttribute('datetime',recovered.occurredAt)
 await expect(confirmation).toContainText('当前规则阈值（打开时，非触发时配置）')
 await expect(confirmation).toContainText('只确认，不恢复或清除报警。')
 expect(ack).toBe(0)
 await page.keyboard.press('Escape')
 await expect(confirmation).toBeHidden()
 await expect(action).toBeFocused()
 expect(ack).toBe(0)
 await page.keyboard.press('Enter')
 const submit=confirmation.getByRole('button',{name:'确认报警',exact:true})
 try {
  await submit.click()
  await expect.poll(()=>ack).toBe(1)
  await expect(submit).toBeDisabled()
  await expect(confirmation.getByRole('button',{name:'取消',exact:true})).toBeDisabled()
  await page.keyboard.press('Escape')
  await expect(confirmation).toBeVisible()
  expect(ack).toBe(1)
 } finally { finishAck() }
 await expect(confirmation).toBeHidden()
 await expect(page.getByText('报警已确认，不改变报警条件')).toBeVisible()
 await expect(table.getByText('已确认',{exact:true})).toHaveCount(2)
 await expect(table.getByText('恢复',{exact:true})).toHaveCount(1)
 await expect(events.getByRole('heading',{name:'事件 严重',exact:true})).toBeFocused()
 expect(ack).toBe(1)
})

test('报警确认不会从待返回的关联查询切换到另一条触发记录',async({page})=>{
 const rt=loadRuntime()
 const pointA={id:'5'.repeat(32),code:'DEMO.SCOPE.A',name:'合成 A',type:'float64'}
 const pointB={id:'6'.repeat(32),code:'DEMO.SCOPE.B',name:'合成 B',type:'float64'}
 const ruleA={id:'7'.repeat(32),pointId:pointA.id,enabled:true,severity:'warning',comparator:'high',threshold:10}
 const ruleB={...ruleA,id:'8'.repeat(32),pointId:pointB.id,threshold:20}
 const at='2026-12-15T09:00:00Z'
 const activation={sequence:'1',kind:'activated',occurredAt:at}
 let switching=false, writes=0
 let allowSwitch=()=>{}
 const switchWait=new Promise<void>(resolve=>{allowSwitch=resolve})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.route(url=>url.pathname==='/api/v1/points'&&url.searchParams.get('pageSize')==='50',route=>route.fulfill({json:{data:{items:[pointA,pointB]}}}))
 await page.route(url=>url.pathname==='/api/v1/alarms/rules',async route=>{
  const pointId=new URL(route.request().url()).searchParams.get('pointId')
  if(pointId===pointB.id){switching=true;await switchWait}
  await route.fulfill({json:{data:{rules:pointId===pointB.id?[ruleB]:[ruleA,ruleB]}}})
 })
 await page.route('**/api/v1/alarms/active?**',route=>route.fulfill({json:{data:{items:[{
  ruleId:ruleB.id,pointId:pointB.id,pointCode:pointB.code,pointName:pointB.name,pointArchived:false,
  comparator:'high',severity:'warning',activationSequence:activation.sequence,activatedAt:at,acknowledged:false,
 }]}}}))
 await page.route('**/alarms/rules/*/events?**',route=>route.fulfill({json:{data:{items:[activation]}}}))
 await page.route('**/alarms/rules/*/activations/*/ack',route=>{
  writes++
  return route.fulfill({status:409,json:{error:{message:'不应写入'}}})
 })
 await page.goto(rt.baseURL+'/#/alarms')
 const rules=page.getByRole('region',{name:'报警规则'})
 await rules.getByRole('button',{name:new RegExp('DEMO\\.SCOPE\\.A')}).click()
 const action=page.getByRole('table',{name:'事件历史'}).getByRole('button',{name:'确认 #1',exact:true})
 await expect(action).toBeVisible()
 await page.getByText('当前报警',{exact:true}).click()
 await page.getByRole('region',{name:'当前报警总览'}).getByRole('button',{name:'查看事件',exact:true}).click()
 const confirmation=page.getByRole('dialog',{name:'确认报警',exact:true})
 const submit=confirmation.getByRole('button',{name:'确认报警',exact:true})
 try {
  await expect.poll(()=>switching).toBe(true)
  await action.click()
  await expect(confirmation).toContainText(pointA.code)
  await expect(submit).toBeEnabled()
 } finally { allowSwitch() }
 await expect(confirmation.getByRole('status')).toContainText('此触发记录当前无法确认')
 await expect(submit).toBeDisabled()
 await expect(confirmation).toContainText(pointA.code)
 await expect(confirmation).not.toContainText(pointB.code)
 expect(writes).toBe(0)
 await page.keyboard.press('Escape')
 await expect(confirmation).toBeHidden()
 await expect(page.getByRole('region',{name:'报警事件',exact:true})).toContainText(pointB.code)
 expect(writes).toBe(0)
})
