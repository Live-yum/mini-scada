import {expect,test,type Locator,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

function session(){
 const rt=loadRuntime()
 async function api(path:string,method='GET',body?:unknown){
  const reply=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined?{}:{'Content-Type':'application/json'})},body:body===undefined?undefined:JSON.stringify(body)})
  const json=await reply.json();expect(reply.ok,method+' '+path+': '+JSON.stringify(json)).toBe(true);return json.data
 }
 const signIn=(page:Page)=>page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 return {rt,api,signIn}
}
const hash=(page:Page,path:string)=>page.goto(loadRuntime().baseURL+'/#'+path)

test('无法恢复已有会话时编辑器不开放写入口，并保留原深链重试',async({page})=>{
 const {rt,api,signIn}=session()
 const screen=await api('/screens','POST',{mode:'editable',name:'会话复原测试',slug:'csrf-retry-'+Date.now().toString(36)})
 const path='/screens/'+screen.id+'/edit'
 let attempts=0,writes=0
 await page.route('**/api/v1/auth/csrf',async route=>{
  if(++attempts===1)await route.fulfill({status:503,json:{error:{message:'会话保护暂不可用'}}})
  else await route.continue()
 })
 page.on('request',r=>{if(r.method()==='PUT'&&new URL(r.url()).pathname.endsWith('/draft'))writes++})
 await signIn(page)
 await hash(page,path)
 await expect(page.getByRole('alert')).toContainText('会话保护暂不可用')
 await expect(page.getByRole('button',{name:'保存草稿',exact:true})).toHaveCount(0)
 await expect(page).toHaveURL(rt.baseURL+'/#'+path)
 await page.getByRole('button',{name:'重试连接'}).click()
 await expect(page.getByRole('button',{name:'保存草稿',exact:true})).toBeEnabled()
 await expect(page).toHaveURL(rt.baseURL+'/#'+path)
 expect(writes).toBe(0)
 expect(attempts).toBe(2)
})

test('新增测点支持键盘、真实表单验证、窄屏和请求期间防误关',async({page})=>{
 const {api,signIn}=session()
 const key=Date.now().toString(36)
 const c=await api('/connections','POST',{name:'键盘仿真 '+key,protocol:'simulator',options:{}})
 await page.setViewportSize({width:360,height:660})
 await signIn(page);await hash(page,'/points')
 const opener=page.getByRole('button',{name:'新增测点',exact:true})
 await opener.focus();await page.keyboard.press('Enter')
 const dialog=page.getByRole('dialog',{name:'新增测点',exact:true})
 await expect(dialog).toBeVisible()
 const connection=dialog.locator('select').first()
 await expect(connection.locator('option[value="'+c.id+'"]')).toBeAttached()
 await expect(connection).toBeFocused()
 for(let i=0;i<17;i++){
  await page.keyboard.press('Tab')
  // Native modal cycling may traverse the browser's controls, but never the page behind it.
  expect(await page.evaluate(()=>document.activeElement===document.body||!!document.activeElement?.closest('dialog[open]'))).toBe(true)
 }
 await page.keyboard.press('Escape');await expect(dialog).toBeHidden();await expect(opener).toBeFocused()
 await opener.press('Enter');await connection.selectOption(c.id)
 const batch=dialog.getByRole('button',{name:'批量创建模拟点'})
 await batch.click()
 const child=page.getByRole('dialog',{name:'批量创建模拟点'})
 await expect(child).toBeVisible();await page.keyboard.press('Escape')
 await expect(child).toBeHidden();await expect(batch).toBeFocused()
 await dialog.getByLabel('仿真模式').selectOption('step')
 expect(await dialog.locator('.drawer-body').evaluate(el=>el.scrollWidth-el.clientWidth)).toBeLessThanOrEqual(1)
 const save=dialog.getByRole('button',{name:'创建测点',exact:true})
 let writeCount=0,release!:()=>void
 const hold=new Promise<void>(resolve=>{release=resolve})
 await page.route(url=>url.pathname==='/api/v1/points',async route=>{
  if(route.request().method()!=='POST')return route.continue()
  writeCount++;await hold;await route.continue()
 })
 try{
  await save.click()
  await expect(dialog.getByLabel('测点代码')).toBeFocused()
  expect(writeCount).toBe(0)
  await dialog.getByLabel('测点代码').fill('FLOW-'+key)
  await dialog.getByLabel('测点名称').fill('键盘创建 '+key)
  await dialog.getByLabel('测点名称').press('Enter')
  await expect.poll(()=>writeCount).toBe(1)
  await expect(dialog.getByRole('button',{name:'关闭',exact:true})).toBeDisabled()
  await page.keyboard.press('Escape')
  await expect(dialog).toBeVisible()
  release()
  await expect(dialog).toBeHidden()
  await expect(opener).toBeFocused()
  await expect(page.getByRole('row').filter({hasText:'FLOW-'+key})).toBeVisible()
  expect(writeCount).toBe(1)
 }finally{release()}
})

test('搜索加载或失败时不让操作者编辑上一范围测点，重试保持筛选条件',async({page})=>{
 const {api,signIn}=session();const key=Date.now().toString(36)
 const c=await api('/connections','POST',{name:'列表失败回归 '+key,protocol:'simulator',options:{}})
 const code='OLD-'+key
 await api('/points','POST',{connectionId:c.id,code,name:code,type:'float64',historyMode:'off',scanMs:1000,source:{kind:'constant',value:14}})
 let release!:()=>void,attempts=0
 const queries:string[][]=[]
 const held=new Promise<void>(resolve=>{release=resolve})
 await page.route(url=>url.pathname==='/api/v1/points'&&url.searchParams.get('q')==='NOMATCH-'+key,async route=>{
  const params=new URL(route.request().url()).searchParams
  queries.push(['q','connectionId','page','pageSize'].map(name=>params.get(name)||''))
  if(++attempts===1){await held;return route.fulfill({status:503,json:{error:{message:'测试：列表请求失败'}}})}
  await route.continue()
 })
 await signIn(page);await hash(page,'/points?channelId='+c.id+'&channelTab=points')
 const row=page.getByRole('row').filter({hasText:code})
 await expect(row).toBeVisible()
 const search=page.locator('.page form input').first()
 await search.fill('NOMATCH-'+key)
 await page.getByRole('button',{name:'搜索',exact:true}).click()
 try{
  await expect.poll(()=>attempts).toBe(1)
  await expect(page.getByRole('status').filter({hasText:'正在读取'})).toBeVisible()
  await expect(row).toHaveCount(0)
  release()
  await expect(page.getByRole('alert').filter({hasText:'列表请求失败'})).toBeVisible()
  await expect(row).toHaveCount(0)
  await page.getByRole('button',{name:'重试',exact:true}).click()
  const table=page.getByRole('table',{name:'测点列表'})
  await expect(table.getByRole('status')).toHaveText('没有匹配的测点，可调整筛选或搜索。')
  await expect(row).toHaveCount(0)
  await expect(table.getByRole('button',{name:'编辑',exact:true})).toHaveCount(0)
  await expect(table.getByRole('button',{name:'归档',exact:true})).toHaveCount(0)
  expect(attempts).toBe(2)
  expect(queries).toEqual(Array.from({length:2},()=>['NOMATCH-'+key,c.id,'1','20']))
 }finally{release()}
})

async function contrast(locator:Locator){
 return locator.evaluate(el=>{
  const read=(color:string)=>color.match(/[\d.]+/g)?.slice(0,3).map(v=>Number(v)/255).map(v=>v<=.04045?v/12.92:((v+.055)/1.055)**2.4)
  const luminance=(color:string)=>{const rgb=read(color);if(!rgb||rgb.length!==3)throw Error('Cannot read '+color);return .2126*rgb[0]+.7152*rgb[1]+.0722*rgb[2]}
  let background=el as HTMLElement
  while(background.parentElement&&getComputedStyle(background).backgroundColor==='rgba(0, 0, 0, 0)')background=background.parentElement
  const st=getComputedStyle(el),a=luminance(st.color),b=luminance(getComputedStyle(background).backgroundColor)
  return {ratio:(Math.max(a,b)+.05)/(Math.min(a,b)+.05),focus:st.outlineStyle==='solid'&&st.outlineColor===st.color}
 })
}

test('十种外观组合覆盖真实分页、停靠文档标签与键盘焦点',async({page,context})=>{
 test.setTimeout(100_000)
 const {api,signIn}=session();const key=Date.now().toString(36)
 const c=await api('/connections','POST',{name:'外观巡检 '+key,protocol:'simulator',options:{}})
 for(let i=0;i<12;i++)await api('/points','POST',{connectionId:c.id,code:'SKIN-'+key+i,name:'外观测点 '+i,type:'float64',historyMode:'off',scanMs:1000,source:{kind:'constant',value:i}})
 const a=await api('/screens','POST',{name:'样式图纸甲 '+key,slug:'theme-document-a-'+key,mode:'editable'}),b=await api('/screens','POST',{name:'样式图纸乙 '+key,slug:'theme-document-b-'+key,mode:'editable'})
 await signIn(page)
 const monitoring=await context.newPage();await hash(monitoring,'/realtime')
 const current=monitoring.getByRole('navigation',{name:'测点分页'}).locator('.el-pager li.is-active').first()
 await expect(current).toBeVisible()
 await hash(page,'/screens/'+a.id+'/edit')
 const resources=page.getByRole('complementary',{name:'资源面板'})
 await resources.getByRole('tab',{name:'图纸',exact:true}).click()
 await resources.getByPlaceholder('搜索画面名称').fill(b.name)
 await resources.getByRole('button',{name:'打开画面：'+b.name,exact:true}).click()
 const docs=page.getByRole('tablist',{name:'已打开画面'})
 await expect(docs.getByRole('tab',{name:b.name,exact:true})).toHaveAttribute('aria-selected','true')
 const closeA=docs.getByRole('button',{name:'关闭 '+a.name,exact:true}),closeB=docs.getByRole('button',{name:'关闭 '+b.name,exact:true})
 const appearance=monitoring.getByRole('button',{name:'外观设置',exact:true})
 const chooser=monitoring.getByRole('dialog',{name:'界面外观'})
 const pick=async(name:string)=>chooser.locator(`input[value="${name}"]`).check()
 const observations=[]
 const colorReportOnly=process.env.SCADA_AUDIT_COLOR_REPORT_ONLY==='1'
 for(const theme of ['blueprint','grove','aurora','folio','graphite'])for(const mode of ['light','dark']){
  await appearance.click();await pick(theme);await pick(mode);await monitoring.keyboard.press('Escape')
  await expect(page.locator('html')).toHaveAttribute('data-ui-theme',theme)
  await expect(page.locator('html')).toHaveAttribute('data-ui-mode',mode)
  await monitoring.keyboard.press('Tab');await current.focus()
  await expect(current).toBeFocused()
  const pagination=await contrast(current)
  if(!colorReportOnly){
   expect(pagination.ratio,theme+' '+mode+' 当前页对比度').toBeGreaterThanOrEqual(4.5)
   expect(pagination.focus,theme+' '+mode+' 当前页焦点').toBe(true)
  }
  const buttons=[]
  for(const [state,button] of [['选中',closeB],['未选中',closeA]] as const){
   await expect(button).toBeVisible()
   const report=await contrast(button)
   buttons.push(report.ratio)
   if(!colorReportOnly)expect(report.ratio,theme+' '+mode+' '+state+' 文档关闭按钮对比度').toBeGreaterThanOrEqual(4.5)
  }
  observations.push({theme,mode,pagination,closeActive:buttons[0],closeInactive:buttons[1]})
 }
 console.log('[interaction-colors]',JSON.stringify(observations))
 if(colorReportOnly)return
 await page.keyboard.press('Tab');await closeA.focus()
 await expect(closeA).toBeFocused();expect((await contrast(closeA)).focus).toBe(true)
 await closeA.press('Enter');await expect(closeA).toHaveCount(0)
 await expect(docs.getByRole('tab',{name:b.name,exact:true})).toHaveAttribute('aria-selected','true')
})

test.describe('项目统一时区',()=>{
 test.use({timezoneId:'America/Los_Angeles'})
 test('告警概览和事件历史不采用浏览器时区',async({page})=>{
  const {api,signIn}=session();const key='ZONE-'+Date.now().toString(36)
  const c=await api('/connections','POST',{name:key,protocol:'simulator',options:{}})
  const point=await api('/points','POST',{connectionId:c.id,code:key,name:'时区测点',type:'float64',historyMode:'off',scanMs:100,source:{kind:'constant',value:14}})
  const rule=await api('/alarms/rules','POST',{pointId:point.id,comparator:'high',threshold:10,severity:'warning'})
  const stamp='2026-07-01T18:03:04Z'
  await page.route(url=>url.pathname==='/api/v1/alarms/active', route=>route.fulfill({json:{data:{items:[{ruleId:rule.id,activationSequence:'1',activatedAt:stamp,pointId:point.id,pointCode:key,pointName:point.name,pointArchived:false,severity:'warning',acknowledged:false}],nextCursor:''}}}))
  await page.route(url=>url.pathname===`/api/v1/alarms/rules/${rule.id}/events`, route=>route.fulfill({json:{data:{items:[{sequence:'1',kind:'activated',occurredAt:stamp}],nextAfterSequence:''}}}))
  const expected=await page.evaluate(iso=>new Intl.DateTimeFormat('zh-CN',{timeZone:'Asia/Shanghai',dateStyle:'medium',timeStyle:'medium',hour12:false}).format(new Date(iso)),stamp)
  await signIn(page);await hash(page,'/alarms')
  await page.getByText('当前报警',{exact:true}).click()
  const active=page.getByRole('table',{name:'活动报警列表'}).getByRole('row').filter({hasText:key})
  await expect(active).toContainText(expected)
  await active.getByRole('button',{name:'查看事件'}).click()
  await expect(page.getByRole('table',{name:'事件历史'})).toContainText(expected)
 })
})

test('只读画面登录共用十套主题按钮，输入不全或在途时不能重复提交',async({page,context})=>{
 test.setTimeout(60000)
 const rt=loadRuntime()
 const route=new URL(rt.viewURL)
 route.hash=''
 await page.setViewportSize({width:360,height:660})
 await page.goto(route.href)
 const form=page.locator('main.runtime form.login')
 await expect(form.getByRole('heading',{name:'画面访问验证'})).toBeVisible()
 const user=form.getByLabel('用户名'), password=form.getByLabel('密码'), submit=form.locator('button[type="submit"]')
 await expect(submit).toBeDisabled()
 await user.fill('   ')
 await password.fill('synthetic-playwright-e2e')
 await expect(submit).toBeDisabled()
 await user.fill('admin')
 await expect(submit).toBeEnabled()
 await expect(submit).toHaveClass(/\bprimary\b/)
 const themeController=await context.newPage()
 await themeController.goto(rt.baseURL+'/#/overview')
 for(const theme of ['blueprint','grove','aurora','folio','graphite'])for(const mode of ['light','dark']){
  await themeController.evaluate(v=>localStorage.setItem('mini-scada.appearance.v1',v),theme+':'+mode)
  await expect(page.locator('html')).toHaveAttribute('data-ui-theme',theme)
  await expect(page.locator('html')).toHaveAttribute('data-ui-mode',mode)
  expect((await contrast(submit)).ratio).toBeGreaterThanOrEqual(4.5)
 }
 await themeController.close()
 expect(await form.evaluate(el=>el.scrollWidth-el.clientWidth)).toBeLessThanOrEqual(1)
 let release!:()=>void,attempts=0
 const held=new Promise<void>(resolve=>{release=resolve})
 await page.route('**/api/v1/auth/login',async intercepted=>{
  if(++attempts===1){await held;return intercepted.fulfill({status:503,json:{error:{message:'测试：登录服务暂不可用'}}})}
  await intercepted.continue()
 })
 try{
  await password.press('Enter')
  await expect.poll(()=>attempts).toBe(1)
  await expect(form).toHaveAttribute('aria-busy','true')
  await expect(submit).toBeDisabled()
  await password.press('Enter')
  expect(attempts).toBe(1)
  release()
  await expect(page.getByRole('alert')).toContainText('测试：登录服务暂不可用')
  await expect(submit).toBeEnabled()
  await password.press('Enter')
  await expect(page.locator('main.runtime')).toHaveAttribute('data-version',/^[a-f0-9]{32}$/)
  await expect(form).toHaveCount(0)
  expect(attempts).toBe(2)
 }finally{release()}
})

test('全部连接窄栏不拆协议与状态，保留键盘详情、真实仿真测试与编辑入口',async({page})=>{
 const {api,signIn}=session()
 const key=Date.now().toString(36)
 const simName='合成长连接名称 '+key,opcName='禁用 OPC UA '+key
 const simulator=await api('/connections','POST',{name:simName,protocol:'simulator',groupName:'净水站现场演示分组',description:'纯合成说明；用于验证长备注不会挤掉操作按钮。',options:{}})
 await api('/connections','POST',{name:opcName,protocol:'opcua',description:'本地隔离，不启动或浏览',options:{endpoint:'opc.tcp://127.0.0.1:1',timeoutMs:1000,allowInsecure:true}})
 await signIn(page)
 await page.addInitScript(()=>localStorage.setItem('mini-scada.appearance.v1','blueprint:dark'))
 await page.setViewportSize({width:1440,height:900})
 await hash(page,'/connections')
 await page.getByRole('button',{name:'全部连接',exact:true}).click()
 const table=page.getByRole('table',{name:'全部连接',exact:true})
 const good=table.getByRole('row').filter({has:page.getByRole('button',{name:simName,exact:true})}),disabled=table.getByRole('row').filter({has:page.getByRole('button',{name:opcName,exact:true})})
 await expect(disabled.getByRole('cell',{name:'OPC UA',exact:true})).toBeVisible()
 await expect(disabled.locator('.register-protocol-value')).toHaveCSS('white-space','nowrap')
 await expect(good.getByRole('group',{name:simName+'的操作'})).toBeVisible()
 for(const width of [1090,390]){
  await page.setViewportSize({width,height:844})
  await expect(good.getByRole('button',{name:'测试',exact:true})).toBeVisible()
  expect(await table.evaluate(el=>el.scrollWidth-el.clientWidth),String(width)).toBeLessThanOrEqual(1)
 }
 const testButton=good.getByRole('button',{name:'测试',exact:true})
 const checked=page.waitForResponse(r=>r.request().method()==='POST'&&new URL(r.url()).pathname==='/api/v1/connections/'+simulator.id+'/test')
 await testButton.press('Enter')
 expect((await checked).ok()).toBe(true)
 await expect(good.getByRole('button',{name:'通过',exact:true})).toBeVisible()
 await good.getByRole('button',{name:'编辑',exact:true}).press('Enter')
 const editor=page.locator('section.panel').filter({has:page.getByRole('heading',{name:'编辑连接',exact:true})})
 await expect(editor).toBeVisible()
 await editor.getByRole('button',{name:'关闭',exact:true}).click()
 await good.getByRole('button',{name:simName,exact:true}).press('Enter')
 await expect(page.getByRole('heading',{name:simName,exact:true})).toBeVisible()
})

test('运行状态的队列容量与累计计数在暗色窄屏可读，刷新仍读取原接口',async({page})=>{
 const {signIn}=session()
 await signIn(page)
 await page.addInitScript(()=>localStorage.setItem('mini-scada.appearance.v1','graphite:dark'))
 await page.setViewportSize({width:390,height:844})
 await hash(page,'/settings/status')
 const queue=page.getByRole('region',{name:'当前进程的事件队列'})
 await expect(queue).toBeVisible()
 const meter=queue.locator('meter')
 await expect(meter).toHaveAttribute('aria-label','内存队列占用')
 await expect(meter).toHaveAttribute('aria-valuetext',/ 条，容量 [\d,]+ 条/)
 await expect(queue.locator('.event-queue-counters dt')).toHaveText(['入队拒绝','过期事件','乱序事件','写入失败'])
 expect(await queue.evaluate(el=>el.scrollWidth-el.clientWidth)).toBeLessThanOrEqual(1)
 await expect(page.locator('html')).toHaveAttribute('data-ui-mode','dark')
 const button=page.getByRole('button',{name:'刷新状态'})
 await button.click()
 await expect(button).toBeEnabled()
 await expect(queue.locator('meter')).toBeVisible()
})
