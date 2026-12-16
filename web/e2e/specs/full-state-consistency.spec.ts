import {expect,test,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

async function harness(p:Page){
 const rt=loadRuntime()
 if(new URL(rt.baseURL).hostname!=='127.0.0.1')throw Error('isolated fixture only')
 await p.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 return {
  visit:(path:string)=>p.goto(rt.baseURL+'/#'+path),
  api:async(path:string,body:unknown)=>{
   const r=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
   const x=await r.json();expect(r.ok,JSON.stringify(x)).toBe(true);return x.data
  }
 }
}
const fault=(message:string)=>({status:503,json:{error:{code:'AUDIT_SIMULATED_FAILURE',message}}})
function mark(name:string,since:number){
 console.log('[wide-ui-audit]',JSON.stringify({name,elapsedMs:Math.round(performance.now()-since)}))
}

test('全部连接：切换范围不露出上一范围动作，错误就地可重试、空态区分搜索',async({page})=>{
 const h=await harness(page), name='合成范围检查 '+Date.now().toString(36)
 await h.api('/connections',{name,protocol:'simulator',options:{}})
 await h.visit('/connections')
 await page.getByRole('button',{name:'全部连接',exact:true}).click()
 const panel=page.getByRole('region',{name:'全部连接',exact:true})
 await expect(panel.getByRole('button',{name,exact:true})).toBeVisible()
 const q='WIDE-AUDIT-NO-MATCH'
 let delayed!:()=>void, seen=0
 const hold=new Promise<void>(resolve=>{delayed=resolve})
 await page.route(url=>url.pathname==='/api/v1/connections'&&url.searchParams.get('q')===q,async route=>{
  if(++seen===1){await hold;return route.fulfill(fault('测试：连接列表暂不可用'))}
  return route.continue()
 })
 try{
  await page.getByRole('searchbox',{name:'搜索连接名称、分组或备注'}).fill(q)
  await expect.poll(()=>seen).toBe(1)
  const staleVisible=await panel.getByRole('button',{name,exact:true}).isVisible()
  const loadingVisible=await panel.getByText(/正在读取/).first().isVisible()
  delayed()
  await expect(page.getByText(/连接列表暂不可用/).first()).toBeVisible()
  const staleOnError=await panel.getByRole('button',{name,exact:true}).isVisible()
  const inlineRetry=panel.getByRole('button',{name:'重试',exact:true})
  const retryVisible=await inlineRetry.isVisible()
  expect({staleVisible,loadingVisible,staleOnError,retryVisible}).toEqual({staleVisible:false,loadingVisible:true,staleOnError:false,retryVisible:true})
  const start=performance.now()
  await inlineRetry.press('Enter')
  await expect(panel.getByText('没有匹配的连接',{exact:true})).toBeVisible()
  mark('全部连接：故障解除到正确空态',start)
 }finally{delayed()}
})

test('报警：规则和事件的失败不冒充空态，恢复后仍能正常点选',async({page})=>{
 const h=await harness(page), key=Date.now().toString(36),name='合成报警检查 '+key
 const c=await h.api('/connections',{name,protocol:'simulator',options:{}})
 const p=await h.api('/points',{connectionId:c.id,code:'AUDIT-'+key,name,type:'float64',historyMode:'off',scanMs:1000,source:{kind:'constant',value:12}})
 const r=await h.api('/alarms/rules',{pointId:p.id,comparator:'high',threshold:40,severity:'critical'})
 let delayed!:()=>void,seen=0
 const hold=new Promise<void>(resolve=>{delayed=resolve})
 await page.route(url=>url.pathname==='/api/v1/alarms/rules'&&url.searchParams.get('limit')==='50',async route=>{
  if(++seen===1){await hold;return route.fulfill(fault('测试：报警规则暂不可用'))}
  return route.continue()
 })
 try{
  await h.visit('/alarms')
  await expect(page.getByText('正在读取规则…',{exact:true})).toBeVisible()
  delayed()
  await expect(page.getByText(/报警规则暂不可用/).first()).toBeVisible()
  const misleading=await page.getByText('暂无规则',{exact:true}).isVisible()
  const retry=page.getByRole('button',{name:'重试规则',exact:true})
  expect({misleading,retry:await retry.isVisible()}).toEqual({misleading:false,retry:true})
  const start=performance.now()
  await retry.press('Enter')
  const rule=page.getByRole('button',{name:new RegExp(name)})
  await expect(rule).toBeVisible()
  mark('报警：故障解除到恢复规则列表',start)
  let eventRequests=0
  await page.route(url=>url.pathname==='/api/v1/alarms/rules/'+r.id+'/events',async route=>{
   if(++eventRequests===1)return route.fulfill(fault('测试：报警事件暂不可用'))
   return route.continue()
  })
  await rule.click()
  await expect(page.getByText(/报警事件暂不可用/).first()).toBeVisible()
  await expect(page.getByText('暂无事件（当前已加载范围）',{exact:true})).toHaveCount(0)
  await page.getByRole('button',{name:'重试事件',exact:true}).press('Enter')
  await expect(page.getByText('暂无事件（当前已加载范围）',{exact:true})).toBeVisible()
 }finally{delayed()}
})

test('系统状态：首次加载、正常、刷新失败保留旧值、键盘重试',async({page})=>{
 const h=await harness(page)
 let delayed!:()=>void,phase:'initial'|'normal'|'fail-once'='initial'
 const hold=new Promise<void>(resolve=>{delayed=resolve})
 await page.route(url=>url.pathname==='/api/v1/settings'&&!url.search,async route=>{
  if(route.request().method()!=='GET')return route.continue()
  const mode=phase
  if(mode==='initial')await hold
  if(mode==='fail-once'){phase='normal';return route.fulfill(fault('测试：系统状态暂不可用'))}
  return route.continue()
 })
 try{
  await h.visit('/settings/status')
  const panel=page.locator('section.panel').filter({has:page.getByRole('heading',{name:'系统运行状态',exact:true})})
  await expect(panel.getByText('正在读取状态…',{exact:true})).toBeVisible()
  phase='normal';delayed()
  await expect(panel.getByText('历史数据库',{exact:true})).toBeVisible()
  phase='fail-once'
  await panel.getByRole('button',{name:'刷新状态',exact:true}).press('Enter')
  await expect(panel.getByRole('alert')).toContainText('下方为上次成功读取的状态')
  await expect(panel.getByText('历史数据库',{exact:true})).toBeVisible()
  const start=performance.now()
  await panel.getByRole('button',{name:'刷新状态',exact:true}).press('Enter')
  await expect(panel.getByRole('alert')).toHaveCount(0)
  mark('系统状态：键盘重试到取消旧数据提示',start)
 }finally{delayed()}
})

test('画面清单：加载、失败、键盘重试与真实空搜索分开呈现',async({page})=>{
 const h=await harness(page)
 let delayed!:()=>void,seen=0
 const hold=new Promise<void>(resolve=>{delayed=resolve})
 const q='UI-AUDIT-NOT-HERE'
 await page.route(url=>url.pathname==='/api/v1/screens'&&[...url.searchParams.values()].includes(q),async route=>{
  if(++seen===1){await hold;return route.fulfill(fault('测试：画面列表暂不可用'))}
  return route.continue()
 })
 try{
  await h.visit('/screens')
  const input=page.getByRole('searchbox',{name:'搜索画面名称或标识',exact:true})
  await expect(input).toHaveCount(1)
  await input.fill(q);await input.press('Enter')
  await expect.poll(()=>seen).toBe(1)
  await expect(page.getByText('正在读取画面…',{exact:true}).first()).toBeVisible()
  delayed()
  await expect(page.getByRole('alert').filter({hasText:'画面列表暂不可用'}).first()).toBeVisible()
  const start=performance.now()
  await page.getByRole('alert').filter({hasText:'画面列表暂不可用'}).first().getByRole('button',{name:'重试',exact:true}).press('Enter')
  await expect(page.getByText('没有匹配画面',{exact:true})).toBeVisible()
  mark('画面管理：故障解除到正确空态',start)
 }finally{delayed()}
})
