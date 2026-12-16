import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('报警管理页面建立模拟规则并确认持久化事件', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (url: string, body?: unknown) => {
    const res = await fetch(rt.baseURL + '/api/v1' + url, {
      method: 'POST',
      headers: { Origin: rt.baseURL, Cookie: 'session=' + rt.session, 'X-CSRF-Token': rt.csrf,
        ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    expect(res.ok, url + ': ' + res.status).toBe(true)
    return (await res.json()).data
  }
  const code = 'alarm-ui-' + Date.now().toString(36)
  const connection = await api('/connections', { name: code, protocol: 'simulator' })
  const pv = await api('/points', { connectionId: connection.id, code, name: '报警UI模拟', type: 'float64', scanMs: 100, historyMode: 'off', source: { kind: 'constant', value: 12 } })
  await api('/connections/' + connection.id + '/start')
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/alarms')
  await expect(page.getByRole('heading', { name: '报警管理' })).toBeVisible()
  await page.getByRole('button', { name: '新建规则' }).click()
  await page.getByRole('textbox', { name: '搜索点位' }).fill(code)
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  await page.getByRole('combobox', { name: '点位', exact: true }).selectOption(pv.id)
  await page.getByRole('spinbutton', { name: '阈值', exact: true }).fill('10')
  await page.getByRole('combobox', {name: '报警等级', exact: true}).selectOption('critical')
  await page.getByRole('button', { name: '保存规则' }).click()
  await expect(page.getByText('规则已保存')).toBeVisible()
  await expect(page.getByRole('heading', {name: '事件 严重', exact: true})).toBeVisible()
  const eventHistory = page.getByRole('table', { name: '事件历史' })
  await expect.poll(async () => {
    await page.getByRole('button', { name: '刷新', exact: true }).click()
    return eventHistory.getByText('触发', { exact: true }).count()
  }).toBe(1)
  await eventHistory.getByRole('button', { name: '确认 #1', exact: true }).click()
  const confirmation = page.getByRole('dialog', {name: '确认报警', exact: true})
  await expect(confirmation).toContainText('未加载恢复记录')
  await confirmation.getByRole('button', {name: '确认报警', exact: true}).click()
  await expect(page.getByText('报警已确认，不改变报警条件')).toBeVisible()
  await expect(eventHistory.getByText('已确认', { exact: true })).toHaveCount(2)
  await expect(eventHistory.getByText('恢复', { exact: true })).toHaveCount(0)
  await page.reload()
  await page.getByRole('button', { name: new RegExp(code + '.*高限 10') }).click()
  await expect(eventHistory.getByText('已确认', { exact: true })).toHaveCount(2)
  await expect(eventHistory.getByRole('button', { name: '确认 #1', exact: true })).toHaveCount(0)
})

test('发布图元的测点详情能查看活动报警，确认不消除报警', async ({ page }) => {
 const rt=loadRuntime()
 const api=async (path:string, method='GET', body?:unknown)=>{
  const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(method!=='GET'?{'X-CSRF-Token':rt.csrf}:{}),...(body!==undefined?{'Content-Type':'application/json'}:{})},
   body:body!==undefined?JSON.stringify(body):undefined})
  const json=await res.json()
  expect(res.ok,method+' '+path+': '+JSON.stringify(json)).toBe(true)
  return json.data
 }
 const suffix=Date.now().toString(36)
 const conn=await api('/connections','POST',{name:'画面报警模拟 '+suffix,protocol:'simulator'})
 const p=await api('/points','POST',{connectionId:conn.id,code:'ALARM-VIEW-'+suffix,name:'画面报警测试值',
  type:'float64',scanMs:100,historyMode:'off',source:{kind:'constant',value:12}})
 const rule=await api('/alarms/rules','POST',{pointId:p.id,comparator:'high',threshold:10,severity:'critical'})
 await api('/connections/'+conn.id+'/start','POST')
 const slug='object-alarm-'+suffix
 const s=await api('/screens','POST',{name:'运行态图元报警',slug,mode:'editable'})
 const root='/screens/'+s.id
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{
  schemaVersion:1,mode:'editable',canvas:{width:140,height:100,fit:'none',background:'#ffffff'},layers:[{id:'main'}],assets:[],
  objects:[{id:'numeric',type:'text',layerId:'main',transform:[1,0,0,1,10,10],
   geometry:{width:100,height:67,text:'读数'},style:{fontSize:24,fill:'#24292e'},
   bindings:[{property:'text',op:'formatNumber',pointIds:[p.id],params:{decimals:1}}],actions:[]}],
 }})
 await api(root+'/publish','POST',{expectedVersion:s.version+1})
 await expect.poll(async()=>(await api('/alarms/rules/'+rule.id+'/events')).items[0]?.kind).toBe('activated')
 // A view-only browser gets precisely this publication; it has no admin cookie.
 const token=await api(root+'/tokens','POST',{expiresInHours:1})
 await page.goto(rt.baseURL+'/view/'+slug+'#token='+token.token)
 const canv=page.getByRole('img',{name:'组态画面'}).locator('canvas').first()
 await expect(canv).toBeVisible()
 const box=(await canv.boundingBox())!
 await page.mouse.click(box.x+box.width*25/140,box.y+box.height*27/100)
 const dialog=page.getByRole('dialog',{name:'测点详情'})
 await dialog.getByRole('button',{name:'查看当前报警',exact:true}).click()
 const active=dialog.getByRole('list',{name:'活动报警'})
 await expect(active).toContainText('高限报警')
 await expect(active.locator('[data-severity="critical"]')).toHaveText('严重')
 await expect(active).toContainText('待确认')
 expect((await page.context().cookies()).some(c=>c.name==='session')).toBe(false)
 await api('/alarms/rules/'+rule.id+'/activations/1/ack','POST')
 await dialog.getByRole('button',{name:'刷新报警',exact:true}).click()
 await expect(active).toContainText('已确认，仍在报警')
 const query='**/api/v1/runtime/'+slug+'/alarms?**'
 await page.route(query,async route=>{
  const response=await route.fetch()
  const body=await response.json()
  delete body.data.items[0].severity
  await route.fulfill({response,json:body})
 })
 await dialog.getByRole('button',{name:'刷新报警',exact:true}).click()
 await expect(active.locator('[data-severity="unknown"]')).toHaveText('等级未知')
 await expect(active).toContainText('高限报警')
 await expect(active).toContainText('已确认，仍在报警')
})

test('工作台可建立独立的点位过期规则，不要求数值阈值',async({page})=>{
 const rt=loadRuntime()
 const post=async(path:string,body:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
  expect(r.ok,path).toBe(true)
  return (await r.json()).data
 }
 const code='expiry-'+Date.now().toString(36)
 const connection=await post('/connections',{name:code,protocol:'simulator'})
 const point=await post('/points',{connectionId:connection.id,code,name:'过期规则布尔点',type:'bool',scanMs:100,
  historyMode:'off',source:{kind:'bool',value:true}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/alarms')
 await page.getByRole('button',{name:'新建规则'}).click()
 await page.getByRole('textbox',{name:'搜索点位'}).fill(code)
 await page.getByRole('button',{name:'搜索',exact:true}).click()
 await page.getByRole('combobox',{name:'规则类型',exact:true}).selectOption('stale')
 await page.getByRole('combobox',{name:'点位',exact:true}).selectOption(point.id)
 await expect(page.getByRole('spinbutton',{name:'阈值',exact:true})).toHaveCount(0)
 await page.getByRole('button',{name:'保存规则'}).click()
 await expect(page.getByText('规则已保存')).toBeVisible()
 await expect(page.getByRole('button',{name:new RegExp(code+'.*点位过期')})).toBeVisible()
})

test('工作台可为 MQTT 点位建立通信中断规则',async({page})=>{
 const rt=loadRuntime()
 const post=async(path:string,body:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
  expect(r.ok,path).toBe(true)
  return (await r.json()).data
 }
 const code='mqtt-link-'+Date.now().toString(36)
 // Leave this test connection disabled; actual disconnect/reconnect is tested
 // separately with an isolated MQTT broker in Go.
 const connection=await post('/connections',{name:code,protocol:'mqtt',options:{broker:'tcp://127.0.0.1:1',allowInsecure:true,timeoutMs:500}})
 const point=await post('/points',{connectionId:connection.id,code,name:'链路测试点位',type:'bool',scanMs:100,
  historyMode:'off',source:{topic:'isolated/link',jsonPath:'running'}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/alarms')
 await page.getByRole('button',{name:'新建规则'}).click()
 await page.getByRole('textbox',{name:'搜索点位'}).fill(code)
 await page.getByRole('button',{name:'搜索',exact:true}).click()
 await page.getByRole('combobox',{name:'规则类型',exact:true}).selectOption('mqtt_link')
 await page.getByRole('combobox',{name:'点位',exact:true}).selectOption(point.id)
 await expect(page.getByRole('spinbutton',{name:'阈值',exact:true})).toHaveCount(0)
 await page.getByRole('button',{name:'保存规则'}).click()
 await expect(page.getByText('规则已保存')).toBeVisible()
 await expect(page.getByRole('button',{name:new RegExp(code+'.*MQTT 通信中断')})).toBeVisible()
})

test('工作台可新建 Modbus TCP 端点通信中断规则，不暴露写入或数值阈值',async({page})=>{
 const rt=loadRuntime()
 const post=async(path:string,body:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
  expect(r.ok,path).toBe(true);return (await r.json()).data
 }
 const code='modbus-link-'+Date.now().toString(36)
 const connection=await post('/connections',{name:code,protocol:'modbus_tcp',options:{host:'127.0.0.1',port:15020,timeoutMs:250}})
 const point=await post('/points',{connectionId:connection.id,code,name:'Modbus TCP 端点',type:'int32',scanMs:100,
  historyMode:'off',source:{unit:1,area:'holding',address:100,type:'uint16',order:'AB'}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/alarms')
 await page.getByRole('button',{name:'新建规则'}).click()
 await page.getByRole('textbox',{name:'搜索点位'}).fill(code)
 await page.getByRole('button',{name:'搜索',exact:true}).click()
 await page.getByRole('combobox',{name:'规则类型',exact:true}).selectOption('modbus_tcp_link')
 await page.getByRole('combobox',{name:'点位',exact:true}).selectOption(point.id)
 await expect(page.getByText('仅 Modbus TCP 点位。报警监测配置的 TCP 端点，不代表网关下游每台设备。')).toBeVisible()
 await expect(page.getByRole('spinbutton',{name:'阈值',exact:true})).toHaveCount(0)
 await page.getByRole('button',{name:'保存规则'}).click()
 await expect(page.getByText('规则已保存')).toBeVisible()
 await expect(page.getByRole('button',{name:new RegExp(code+'.*Modbus TCP 通信中断')})).toBeVisible()
})

test('工作台分开创建 OPC UA 会话中断规则与点位质量报警',async({page})=>{
 const rt=loadRuntime()
 const post=async(path:string,body:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
  expect(r.ok,path).toBe(true);return (await r.json()).data
 }
 const code='opcua-link-'+Date.now().toString(36)
 const c=await post('/connections',{name:code,protocol:'opcua',options:{endpoint:'opc.tcp://127.0.0.1:14840',allowInsecure:true,timeoutMs:1000,sampleMode:'subscription'}})
 const p=await post('/points',{connectionId:c.id,code,name:'测试会话点位',type:'float64',scanMs:100,historyMode:'off',
  source:{namespaceUri:'urn:example',identifier:'s=Test'}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/alarms')
 await page.getByRole('button',{name:'新建规则'}).click()
 await page.getByRole('textbox',{name:'搜索点位'}).fill(code)
 await page.getByRole('button',{name:'搜索',exact:true}).click()
 await page.getByRole('combobox',{name:'规则类型',exact:true}).selectOption('opcua_link')
 await page.getByRole('combobox',{name:'点位',exact:true}).selectOption(p.id)
 await expect(page.getByText('仅 OPC UA 点位；监测 UA 会话，不把单点坏质量或无权限当作断线。')).toBeVisible()
 await expect(page.getByRole('spinbutton',{name:'阈值',exact:true})).toHaveCount(0)
 await page.getByRole('button',{name:'保存规则'}).click()
 await expect(page.getByText('规则已保存')).toBeVisible()
 await expect(page.getByRole('button',{name:new RegExp(code+'.*OPC UA 会话中断')})).toBeVisible()
})
