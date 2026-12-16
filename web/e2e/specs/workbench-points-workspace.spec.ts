import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

function sessionAPI(){
  const {baseURL:base,session,csrf}=loadRuntime()
  const api=async(path:string,method='GET',body?:unknown)=>{
    const response=await fetch(base+'/api/v1'+path,{method,headers:{Origin:base,Cookie:'session='+session,
      'Content-Type':'application/json','X-CSRF-Token':csrf},body:body===undefined?undefined:JSON.stringify(body)})
    const result=await response.json()
    expect(response.ok,method+' '+path+' '+JSON.stringify(result)).toBe(true)
    return result.data
  }
  return {base,session,api}
}

test('CSV 预检定位错误列，关闭或更换不提交，确认成功后返回原通道',async({page})=>{
  const {base,session,api}=sessionAPI()
  const key=Date.now().toString(36),name='导入验收 '+key,code='PRECHECK.'+key
  const channel=await api('/connections','POST',{name,protocol:'simulator',options:{}})
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/points?channelId='+channel.id+'&channelTab=points&pointsQ='+code)
  await page.locator('.page-head').getByRole('link',{name:'点表导入',exact:true}).click()
  const file=page.getByLabel('选择文件')
  const header='connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'
  const csv=(scan:string)=>Buffer.from(header+'\n'+[name,'',code,'压力','', 'float64','kPa','',scan,'off','10000','0','1','0','false','true','"{""kind"":""constant"",""value"":42}"'].join(',')+'\n')
  const list=()=>api('/points?connectionId='+channel.id)
  const choose=(scan:string)=>file.setInputFiles({name:'points.csv',mimeType:'text/csv',buffer:csv(scan)})
  const preview=()=>page.getByRole('button',{name:'预览',exact:true}).click()
  const table=page.getByRole('table',{name:'导入预检明细'})
  const writeRequests:string[]=[]
  page.on('request',r=>{if(r.method()==='POST'&&r.url().endsWith('/commit'))writeRequests.push(r.url())})

  await expect(page.getByRole('link',{name:'XLSX 模板'})).toBeVisible()
  await expect(page.getByLabel('Modbus 寄存器基准')).toHaveCount(0)
  await choose('wrong');await preview()
  await expect(table.getByRole('cell',{name:'scan_ms',exact:true})).toBeVisible()
  await expect(page.getByRole('button',{name:'确认导入'})).toBeDisabled()
  await page.getByRole('button',{name:'关闭预览'}).click()
  await expect(table).toHaveCount(0)
  expect((await list()).total).toBe(0)
  await choose('wrong');await preview()
  await expect(table.getByRole('cell',{name:'scan_ms',exact:true})).toBeVisible()
  await choose('1000')
  await expect(table).toHaveCount(0)
  await preview()
  await expect(table.getByRole('cell',{name:'待提交',exact:true})).toBeVisible()
  expect((await list()).total).toBe(0)
  expect(writeRequests).toHaveLength(0)

  page.once('dialog',dialog=>dialog.dismiss())
  await page.getByRole('button',{name:'确认导入'}).click()
  expect((await list()).total).toBe(0)
  expect(writeRequests).toHaveLength(0)

  page.once('dialog',dialog=>dialog.accept())
  await page.getByRole('button',{name:'确认导入'}).click()
  await expect(page.getByText('已创建 1 条，跳过 0 条')).toBeVisible()
  expect(writeRequests).toHaveLength(1)
  expect((await list()).total).toBe(1)
  await page.getByRole('link',{name:'返回通道点位'}).click()
  await expect(page.getByRole('tab',{name:'点位',exact:true})).toHaveAttribute('aria-selected','true')
  await expect(page.getByLabel('搜索本连接点位代码或名称')).toHaveValue(code)
})

test('两台设备各三点，切换范围清空选择，标签改名不跳到其他设备',async({page})=>{
  const {base,session,api}=sessionAPI()
  const key=Date.now().toString(36),a='一号泵 '+key,b='二号泵 '+key
  const channel=await api('/connections','POST',{name:'设备验收 '+key,protocol:'simulator',options:{}})
  for(const [label,segment] of [[a,'A'],[b,'B']]){
    for(let i=1;i<=3;i++){
      await api('/points','POST',{connectionId:channel.id,deviceLabel:label,code:'SCOPE.'+key+'.'+segment+i,
        name:segment+' 测点 '+i,type:'float64',scanMs:1000,historyMode:'off',source:{kind:'constant',value:i}})
    }
  }
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/points?channelId='+channel.id+'&channelTab=points')
  const filter=page.getByLabel('按设备筛选')
  const codeRows=page.getByRole('row').filter({hasText:'SCOPE.'+key})
  await expect(filter.getByRole('option',{name:new RegExp(a)})).toBeAttached()
  await filter.selectOption(a)
  await expect(codeRows).toHaveCount(3)
  await expect(codeRows.first()).toContainText('A 测点')
  await page.getByLabel('本页全选').check()
  await expect(page.getByText(/已选 3 个/)).toBeVisible()
  await filter.selectOption(b)
  await expect(page.getByText('范围已变更，原选择已清空')).toBeVisible()
  await expect(page.getByRole('button',{name:'批量启用'})).toBeDisabled()
  await expect(codeRows).toHaveCount(3)
  await expect(codeRows.first()).toContainText('B 测点')

  await page.goto(base+'/#/devices')
  const search=page.getByLabel('搜索设备标签')
  await search.fill(a)
  await page.getByRole('button',{name:new RegExp(a)}).click()
  await expect(page.getByRole('heading',{name:a,exact:true})).toBeVisible()
  await expect(codeRows).toHaveCount(3)
  await search.fill(b)
  await expect(page.getByRole('button',{name:new RegExp(b)})).toBeVisible()
  await expect(page.getByRole('heading',{name:a,exact:true})).toBeVisible()
  await expect(codeRows).toHaveCount(3)

  const selectedRows=await api('/points?connectionId='+channel.id+'&deviceLabel='+encodeURIComponent(a))
  const first=(selectedRows.items as {id:string;version:number}[]).map(({id,version})=>({id,version}))
  expect(first).toHaveLength(3)
  await api('/points/batch','POST',{points:first,deviceLabel:'改名 '+key})
  await page.getByRole('button',{name:'刷新测点',exact:true}).click()
  await expect(page.getByText('原标签「'+a+'」已无关联测点，请重新选择设备。')).toBeVisible()
  await expect(page.getByRole('heading',{name:b,exact:true})).toHaveCount(0)
  await expect(codeRows).toHaveCount(0)
})

test('251 个标签可完整翻页，全局按测点数排序且保留选中设备',async({page})=>{
  const {base,session,api}=sessionAPI()
  const prefix='Page-'+Date.now().toString(36)+'-'
  const channel=await api('/connections','POST',{name:prefix,protocol:'simulator',options:{}})
  const label=(i:number)=>prefix+String(i).padStart(3,'0')
  const add=(i:number,extra=false)=>api('/points','POST',{connectionId:channel.id,deviceLabel:label(i),
    code:label(i)+(extra?'-extra':''),name:label(i),type:'float64',enabled:false,scanMs:1000,
    historyMode:'off',source:{kind:'constant',value:i}})
  for(let i=1;i<=251;i++) await add(i)
  await add(251,true)

  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/devices')
  const list=page.getByRole('complementary',{name:'设备列表'})
  const rows=list.locator('.tree-row')
  await page.getByLabel('搜索设备标签').fill(prefix)
  await expect(list).toContainText('共 251 个')
  const next=list.getByRole('button',{name:'下一页'})
  const seen:string[]=[]
  for(let p=0;p<6;p++){
    await expect(rows.first()).toContainText(label(p*50+1))
    await expect(rows).toHaveCount(p<5?50:1)
    seen.push(...await rows.locator('span:first-child').allTextContents())
    if(p<5)await next.click()
  }
  expect(seen).toEqual(Array.from({length:251},(_,i)=>label(i+1)))
  await expect(next).toBeDisabled()
  await rows.first().click()
  const heading=page.getByRole('heading',{name:label(251),exact:true})
  await expect(heading).toBeVisible()
  await list.getByLabel('设备排序').selectOption('points')
  await expect(rows.first()).toContainText(label(251))
  await expect(rows.nth(1)).toContainText(label(1))
  await expect(heading).toBeVisible()
  await next.click()
  await expect(rows.first()).toContainText(label(50))
  await expect(heading).toBeVisible()
})

test('导入六页设备后按末页真实点位发布并读取模拟数值',async({page})=>{
  const {base,session,api}=sessionAPI()
  const key=Date.now().toString(36)
  const prefix='Plant-'+key+'-'
  const channel=await api('/connections','POST',{name:prefix,protocol:'simulator',options:{}})
  const label=(i:number)=>prefix+String(i).padStart(3,'0')
  const code=(i:number)=>'FLOW.'+key+'.'+i
  const header='connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'
  const rows=Array.from({length:251},(_,index)=>{
    const i=index+1
    return [prefix,label(i),code(i),'压力'+i,'','float64','kPa','','500','off','10000','0','1','0','false','true',
      '"{""kind"":""constant"",""value"":'+(10000+i)+'}"'].join(',')
  })
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/points?channelId='+channel.id+'&channelTab=points')
  await page.locator('.page-head').getByRole('link',{name:'点表导入',exact:true}).click()
  await page.getByLabel('选择文件').setInputFiles({name:'plant.csv',mimeType:'text/csv',buffer:Buffer.from([header,...rows,''].join('\n'))})
  const t0=Date.now()
  await page.getByRole('button',{name:'预览',exact:true}).click()
  await expect(page.getByRole('button',{name:'确认导入'})).toBeEnabled()
  const t1=Date.now()
  expect((await api('/points?connectionId='+channel.id)).total).toBe(0)
  page.once('dialog',dialog=>dialog.accept())
  await page.getByRole('button',{name:'确认导入'}).click()
  await expect(page.getByText('已创建 251 条，跳过 0 条')).toBeVisible()
  const t2=Date.now()
  expect((await api('/points?connectionId='+channel.id)).total).toBe(251)
  await page.goto(base+'/#/devices')
  const devices=page.getByRole('complementary',{name:'设备列表'})
  await page.getByLabel('搜索设备标签').fill(prefix)
  await expect(devices).toContainText('共 251 个')
  for(let i=0;i<5;i++){
    await expect(devices.locator('.tree-row').first()).toContainText(label(1+i*50))
    await devices.getByRole('button',{name:'下一页'}).click()
  }
  await expect(devices.locator('.tree-row')).toHaveCount(1)
  await devices.getByRole('button',{name:new RegExp(label(251))}).click()
  await expect(page.getByRole('row').filter({hasText:code(251)})).toHaveCount(1)
  const t3=Date.now()
  const selected=await api('/points?connectionId='+channel.id+'&deviceLabel='+encodeURIComponent(label(251)))
  expect(selected.total).toBe(1)
  const point=selected.items[0]
  expect(point.code).toBe(code(251))
  expect(point.id).toBeTruthy()
  const slug='plant-'+key
  const screen=await api('/screens','POST',{name:slug,slug,mode:'editable'})
  const path='/screens/'+screen.id
  const draft=await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{
    schemaVersion:1,mode:'editable',canvas:{width:640,height:480},layers:[{id:'main'}],assets:[],
    objects:[{id:'pv',type:'text',layerId:'main',transform:[1,0,0,1,80,90],
      geometry:{width:200,height:50,text:'—'},style:{fontSize:24,fill:'#123456'},
      bindings:[{property:'text',op:'identity',pointIds:[point.id]}],actions:[]}],
  }})
  expect((await api(path+'/draft')).scene.objects[0].bindings[0].pointIds).toEqual([point.id])
  await api(path+'/publish','POST',{expectedVersion:screen.version+1,confirmWarnings:true})
  await api('/connections/'+channel.id+'/start','POST',{})
  try{
    await page.addInitScript(()=>{
      const original=CanvasRenderingContext2D.prototype.fillText
      CanvasRenderingContext2D.prototype.fillText=function(...args:Parameters<typeof original>){
        if(String(args[0])==='10251')(window as any).__lastDevicePainted=true
        return original.apply(this,args)
      }
    })
    await page.goto(base+'/view/'+slug)
    await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
    await expect.poll(async()=>{
      const live=await api('/runtime/'+slug+'/values?version='+draft.versionId)
      return live.items.map((s:any)=>[s.pointId,s.quality,s.value])
    }).toEqual([[point.id,'good',10251]])
    await expect.poll(()=>page.evaluate(()=>(window as any).__lastDevicePainted)).toBe(true)
    console.log('last-device '+JSON.stringify({previewMs:t1-t0,commitMs:t2-t1,throughLastPageMs:t3-t2}))
  }finally{await api('/connections/'+channel.id+'/stop','POST',{})}
})

for(const outcome of ['unknown','pending-apply'] as const){
  test(`点表只写一次：${outcome==='unknown'?'未知结果只核对原批':'已提交尚未应用'}`,async({page})=>{
    const {base,session,api}=sessionAPI()
    await page.setViewportSize({width:390,height:844})
    const key=Date.now().toString(36), name='导入状态 '+key, code='PRECHECK.STATE.'+key
    const channel=await api('/connections','POST',{name,protocol:'simulator',options:{}})
    await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
    await page.goto(base+'/#/points/import?channelId='+channel.id+'&channelTab=points', {waitUntil:'domcontentloaded'})
    const header='connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'
    const row=[name,'',code,'状态验收','','float64','','','1000','off','10000','0','1','0','false','true','"{""kind"":""constant"",""value"":42}"'].join(',')
    await page.getByLabel('选择文件').setInputFiles({name:'points.csv',mimeType:'text/csv',buffer:Buffer.from(header+'\n'+row+'\n')})
    await page.getByRole('button',{name:'预览',exact:true}).click()
    await expect(page.getByRole('heading',{name:'预检结果'})).toBeFocused()
    let release!:()=>void
    const held=new Promise<void>(resolve=>{release=resolve})
    let writes=0, reads=0, original='', committed=false
    await page.route('**/api/v1/point-imports/*/commit',async route=>{
      expect(route.request().method()).toBe('POST')
      expect(route.request().postDataJSON()).toEqual({expectedVersion:1})
      original=new URL(route.request().url()).pathname.slice(0,-'/commit'.length)
      writes++
      await held
      await route.fulfill({status:outcome==='unknown'?503:500,json:{error:{code:outcome==='unknown'?'INTERNAL_ERROR':'COLLECTOR_ERROR',message:'synthetic outcome'}}})
    })
    await page.route('**/api/v1/point-imports/*',async route=>{
      if(route.request().method()!=='GET')return route.fallback()
      expect(new URL(route.request().url()).pathname).toBe(original)
      reads++
      await route.fulfill({json:{data:{id:original.split('/').at(-1),version:committed?2:1,status:committed?'committed':'preview'}}})
    })
    page.once('dialog',dialog=>dialog.accept())
    try{
      await page.getByRole('button',{name:'确认导入'}).click()
      await expect(page.getByText('正在提交，请等待结果，勿离开本页。')).toBeVisible()
      await expect(page.getByRole('link',{name:'返回通道点位',exact:true})).toHaveCount(0)
      await expect(page.getByLabel('选择文件')).toBeDisabled()
      await expect(page.getByRole('button',{name:'正在提交…'})).toBeDisabled()
      await expect.poll(()=>writes).toBe(1)
    }finally{release()}

    await expect(page.getByRole('button',{name:'确认导入'})).toHaveCount(0)
    if(outcome==='unknown'){
      await expect(page.getByText('未能确认原批次是否已提交', {exact:false})).toBeVisible()
      const verify=page.getByRole('button',{name:'核对原批次'})
      await verify.click()
      await expect(page.getByText('当前读到原批次仍为预检', {exact:false})).toBeVisible()
      await expect(page.getByLabel('选择文件')).toBeDisabled()
      committed=true
      await verify.click()
      await expect(page.getByText('未取得创建条数或采集器应用状态', {exact:false})).toBeVisible()
      expect(reads).toBe(2)
    }else{
      await expect(page.getByText('此批次的配置已提交，但采集器尚未应用', {exact:false})).toBeVisible()
      await expect(page.getByRole('button',{name:'核对原批次'})).toHaveCount(0)
    }
    expect(writes).toBe(1)
    // This is a delayed/malformed-receipt fixture, not a claim of an actual mutation.
    expect((await api('/points?connectionId='+channel.id)).total).toBe(0)
  })
}

test('测点编辑原生模态在保存前支持键盘，并保留版本冲突输入，不重复写',async({page})=>{
  const {base,session,api}=sessionAPI()
  await page.setViewportSize({width:1280,height:720})
  const key=Date.now().toString(36),code='EDIT.CAS.'+key
  const channel=await api('/connections','POST',{name:'版本验收 '+key,protocol:'simulator',options:{}})
  const point=await api('/points','POST',{connectionId:channel.id,code,name:'冲突测点',type:'float64',scanMs:1000,historyMode:'off',source:{kind:'constant',value:1}})
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/points?channelId='+channel.id+'&channelTab=points',{waitUntil:'domcontentloaded'})
  await expect(page.locator('.page-head').getByRole('link',{name:'XLSX 模板'})).toHaveCount(0)
  const edit=page.getByRole('row').filter({hasText:code}).getByRole('button',{name:'编辑',exact:true})
  await edit.focus()
  await page.keyboard.press('Enter')
  const dialog=page.getByRole('dialog',{name:'编辑测点',exact:true})
  await expect(dialog.getByLabel('代码',{exact:true})).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(edit).toBeFocused()
  await page.setViewportSize({width:390,height:844})
  await edit.focus()
  await page.keyboard.press('Enter')
  await expect(dialog.getByLabel('代码',{exact:true})).toBeFocused()
  const card=await dialog.locator('.point-edit-popup').boundingBox()
  expect(card?.width).toBeLessThanOrEqual(390)
  const name=dialog.getByLabel('名称',{exact:true})
  await name.fill('应保留的输入')
  let release!:()=>void
  const held=new Promise<void>(resolve=>{release=resolve})
  let patches=0
  await page.route('**/api/v1/points/'+point.id,async route=>{
    if(route.request().method()!=='PATCH')return route.fallback()
    patches++
    expect(route.request().postDataJSON()).toMatchObject({expectedVersion:1,code,name:'应保留的输入'})
    await held
    await route.fulfill({status:409,json:{error:{code:'VERSION_CONFLICT',message:'版本已过期'}}})
  })
  try{
    await dialog.getByRole('button',{name:'保存修改'}).click()
    await expect(dialog.getByText('正在保存测点…')).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(dialog).toBeVisible()
    await expect(dialog.getByRole('button',{name:'关闭'})).toBeDisabled()
    await expect.poll(()=>patches).toBe(1)
  }finally{release()}
  await expect(dialog.getByRole('alert')).toContainText('版本已过期')
  await expect(name).toHaveValue('应保留的输入')
  await expect(dialog.getByRole('button',{name:'保存修改'})).toBeDisabled()
  expect(patches).toBe(1)
})
