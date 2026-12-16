import {expect,test,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

async function openChannels(page:Page, label:string) {
  const {baseURL:base,session,csrf}=loadRuntime()
  const api=async(path:string,method='GET',body?:unknown)=>{
    const r=await fetch(base+'/api/v1'+path,{method,headers:{
      Origin:base,Cookie:'session='+session,'Content-Type':'application/json','X-CSRF-Token':csrf,
    },body:body?JSON.stringify(body):undefined})
    const j=await r.json()
    expect(r.ok,JSON.stringify(j)).toBe(true)
    return j.data
  }
  const name='新建通道上下文样本 '+label
  const channel=await api('/connections','POST',{name,groupName:'当前工段',protocol:'simulator',options:{}})
  expect(await api('/connections/'+channel.id)).toMatchObject({id:channel.id,groupName:'当前工段'})
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/connections/'+channel.id+'?treeQ='+encodeURIComponent('新建通道上下文样本'))
  await expect(page.getByRole('tablist',{name:'通道详情'})).toBeVisible({timeout:25_000})
  const trigger=page.getByRole('button',{name:'新建连接',exact:true})
  const dialog=page.getByRole('dialog',{name:'新建连接'})
  const writes: Array<{path:string;body:unknown}>=[] // Synthetic endpoints only.
  page.on('request',request=>{
    const path=new URL(request.url()).pathname
    if(request.method()==='POST'&&path.startsWith('/api/v1/connections'))writes.push({path,body:request.postDataJSON()})
  })
  return {api,dialog,trigger,writes}
}

test('protocol-first creation clears hidden fields and cancel leaves the selected group unchanged',async({page})=>{
  const {dialog,trigger,writes,api}=await openChannels(page,'协议切换')
  await trigger.click()
  const protocol=dialog.getByRole('combobox',{name:'协议',exact:true})
  await expect(protocol).toBeFocused()
  await expect(dialog.getByPlaceholder('默认分组')).toHaveValue('当前工段')
  await expect(dialog.getByRole('button',{name:'创建连接'})).toBeDisabled()
  await protocol.selectOption('modbus_tcp')
  await dialog.getByLabel('主机',{exact:true}).fill('192.0.2.42')
  await dialog.getByLabel('超时（毫秒）').fill('1234')
  await protocol.selectOption('opcua')
  await expect(dialog.getByLabel('超时（毫秒）')).toHaveValue('3000')
  await protocol.selectOption('modbus_tcp')
  await expect(dialog.getByLabel('主机',{exact:true})).toHaveValue('127.0.0.1')
  await dialog.getByPlaceholder('默认分组').fill('未保存的新分组')
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(trigger).toBeFocused()
  expect(writes).toHaveLength(0)
  await trigger.click()
  await expect(dialog.getByPlaceholder('默认分组')).toHaveValue('当前工段')
  await protocol.selectOption('simulator')
  await expect(dialog.getByLabel('主机',{exact:true})).toHaveCount(0)
  await expect(dialog.getByLabel('端口',{exact:true})).toHaveCount(0)
  await dialog.getByLabel('连接名称').fill('新建工段仿真样本')
  await dialog.getByRole('button',{name:'创建连接'}).click()
  await expect(dialog).toHaveCount(0)
  expect(writes).toEqual([{path:'/api/v1/connections',body:{name:'新建工段仿真样本',groupName:'当前工段',description:'',protocol:'simulator',options:{}}}])
  const rows=(await api('/connections?pageSize=50')).items
  expect(rows.find((row:{name:string})=>row.name==='新建工段仿真样本')).toMatchObject({groupName:'当前工段',enabled:false})
})

test('OPC UA subscription selection is persisted without starting a connection',async({page})=>{
  const {dialog,trigger,writes,api}=await openChannels(page,'OPC UA')
  await trigger.click()
  await dialog.getByRole('combobox',{name:'协议',exact:true}).selectOption('opcua')
  await dialog.getByLabel('连接名称').fill('新建 OPC UA 订阅样本')
  await dialog.getByRole('combobox',{name:'采样方式',exact:true}).selectOption('subscription')
  await dialog.getByLabel('我明确允许匿名无安全策略（仅隔离测试）').check()
  const created=page.waitForResponse(r=>r.request().method()==='POST'&&new URL(r.url()).pathname==='/api/v1/connections')
  await dialog.getByRole('button',{name:'创建连接'}).click()
  const response=await created
  expect(response.ok()).toBe(true)
  const {data:{id}}=await response.json()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByRole('dialog',{name:/OPC UA 点位导入/})).toBeVisible()
  expect(writes).toHaveLength(1)
  expect(writes[0].body).toMatchObject({options:{endpoint:'opc.tcp://127.0.0.1:4840',timeoutMs:3000,sampleMode:'subscription',allowInsecure:true}})
  const saved=await api('/connections/'+id)
  expect(saved).toMatchObject({enabled:false,options:{sampleMode:'subscription'}})
})

test('仿真点批量创建、采集和画面绑定',async({page})=>{
 const {dialog,trigger,api}=await openChannels(page,'批量仿真')
 await trigger.click()
 await dialog.getByRole('combobox',{name:'协议',exact:true}).selectOption('simulator')
 await dialog.getByLabel('连接名称').fill('仿真点测试')
 await dialog.getByRole('button',{name:'创建连接'}).click()
 const batch=page.getByRole('dialog',{name:'批量创建模拟点'})
 await expect(batch).toBeVisible()
 await expect(page.getByText('连接已创建')).toHaveCount(0)
 const id=new URL(page.url()).hash.split('/')[2].split('?')[0]
 for(const kind of ['increment','decrement','random']){
  if(kind!=='increment')await page.getByRole('button',{name:'批量创建模拟点'}).click()
  await batch.getByLabel('名称前缀').fill('模拟压力')
  await batch.getByLabel('创建数量').fill('3')
  await batch.getByLabel('变化方式').selectOption(kind)
  await batch.getByLabel('最小值').fill('-2')
  await batch.getByLabel('最大值').fill('2')
  await batch.getByLabel('变化周期').fill('200')
  if(kind!=='random')await batch.getByLabel('步长').fill('0.5')
  await batch.getByRole('button',{name:'确认创建'}).click()
  await expect(batch).not.toBeVisible()
 }
 const list=await api('/points?connectionId='+id+'&pageSize=50')
 expect(list.total).toBe(9)
 const ids=list.items.map((p:{id:string})=>p.id)
 await api('/connections/'+id+'/start','POST',{})
 await expect.poll(async()=>{const data=await api('/values/latest','POST',{pointIds:ids})
  return data.items.filter((v:any)=>v.source==='simulator'&&v.value>=-2&&v.value<=2).length}).toBe(9)
 const screen=await api('/screens','POST',{name:'仿真验证',slug:'simulation-test',mode:'editable'})
 await api('/screens/'+screen.id+'/draft','PUT',{expectedVersion:screen.version,scene:{
  schemaVersion:1,mode:'editable',canvas:{width:600,height:400},layers:[{id:'main'}],assets:[],
  objects:[{id:'gauge',type:'text',layerId:'main',transform:[1,0,0,1,45,55],geometry:{width:120,height:32,text:'压力'},
  style:{fontSize:20,fill:'#283748'},bindings:[{property:'text',op:'formatNumber',pointIds:[ids[0]],params:{decimals:2}}],actions:[]}],
 }})
 await page.goto(loadRuntime().baseURL+'/#/screens/'+screen.id+'/edit')
 await page.locator('.object-row[data-object-id="gauge"]').click()
 await page.getByRole('tab',{name:'绑定概览',exact:true}).click()
 await expect(page.getByRole('region',{name:'已保存绑定'}).getByRole('button',{name:/formatNumber/})).toBeVisible()
})

test('OPC UA 用户名登录必须明确选择无加密，凭据不回显',async({page})=>{
 test.skip(process.env.SCADA_TEST_LOGIN!=='1','需要隔离测试密钥')
 const {dialog,trigger,api}=await openChannels(page,'登录')
 await trigger.click()
 await dialog.getByRole('combobox',{name:'协议',exact:true}).selectOption('opcua')
 await dialog.getByLabel('连接名称').fill('用户认证测试')
 await dialog.getByLabel('登录方式').selectOption('username')
 await expect(dialog.getByLabel('通道安全')).toHaveValue('signAndEncrypt')
 await dialog.getByLabel('通道安全').selectOption('none')
 await dialog.getByLabel('用户名',{exact:true}).fill('demo-test-user')
 await dialog.getByLabel('密码',{exact:true}).fill('demo-test-password')
 await dialog.getByLabel(/允许非加密登录/).check()
 await dialog.getByRole('button',{name:'创建连接'}).click()
 await expect(page.getByRole('dialog',{name:/OPC UA 点位导入/})).toBeVisible()
 const id=new URL(page.url()).hash.split('/')[2].split('?')[0]
 const saved=await api('/connections/'+id)
 expect(saved).toMatchObject({hasSecret:true,options:{authMode:'username',allowInsecure:true,allowUnencryptedPassword:true}})
 expect(JSON.stringify(saved)).not.toContain('demo-test-')
})
