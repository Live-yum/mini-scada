import { expect, test, type Page } from '@playwright/test'
import { fileURLToPath } from 'node:url'
import { loadRuntime } from '../helpers/runtime'

const mgp = fileURLToPath(new URL('../../../internal/mgp/testdata/fixtures/fixture_rect.mgp', import.meta.url))
const drawing = (objects:unknown[] = []) => ({schemaVersion:1,mode:'editable',canvas:{width:640,height:480},layers:[{id:'main',name:'工艺层'}],assets:[],objects})
function session(){
  const rt=loadRuntime()
  const api=async(path:string,method='GET',body?:unknown)=>{
    const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
      ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
    const json=await res.json()
    expect(res.ok,JSON.stringify(json)).toBe(true)
    return json.data
  }
  const auth=(page:Page)=>page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  return {base:rt.baseURL,api,auth}
}
test('画面列表和编辑器共用文件向导；取消无任务，确认新建独立图纸',async({page})=>{
  test.setTimeout(100_000)
  const {base,api,auth}=session()
  const folder=await api('/screens/folders','POST',{name:'导入验收目录',parentId:''})
  const screen=await api('/screens','POST',{name:'原图保留验收',slug:'import-wizard-safe',mode:'editable'})
  const path='/screens/'+screen.id
  await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:drawing()})
  await api(path+'/publish','POST',{expectedVersion:screen.version+1,confirmWarnings:true})
  const before=await api(path)
  await auth(page)
  await page.goto(base+'/#'+path+'/edit')
  const requests:string[]=[]
  page.on('request',r=>{if(r.method()==='POST'&&/\/screens\/(?:[^/]+\/import|import-batch)$/.test(new URL(r.url()).pathname))requests.push(r.url())})
  const modal=page.getByRole('dialog',{name:'导入图纸'})
  const choose=async(name:string)=>{
    const [file]=await Promise.all([page.waitForEvent('filechooser'),page.getByRole('button',{name,exact:true}).click()])
    await file.setFiles(mgp)
    await expect(modal).toBeVisible()
    await expect(modal.getByLabel('导入模式')).toHaveValue('editable')
    await expect(modal.getByText('MGP',{exact:true})).toBeVisible()
  }
  await choose('导入')
  await expect(modal.getByText(/不会覆盖已有图纸/)).toBeVisible()
  await expect(modal.getByLabel('目标目录')).toHaveValue('')
  await expect(modal.getByText(/替换当前草稿/)).toHaveCount(0)
  await modal.getByRole('button',{name:'取消',exact:true}).click()
  await expect(modal).toHaveCount(0)
  expect(requests).toHaveLength(0)
  expect((await api(path)).draftVersionId).toBe(before.draftVersionId)

  await choose('导入')
  await modal.getByRole('button',{name:'新建图纸',exact:true}).click()
  await expect(page.getByText(/已导入「fixture_rect.mgp」/)).toBeVisible({timeout:40_000})
  const after=await api(path)
  expect(after.draftVersionId).toBe(before.draftVersionId)
  expect(after.version).toBe(before.version)
  const importedPath=new URL(page.url()).hash.slice(1,-5)
  expect(importedPath).not.toBe(path)
  const imported=await api(importedPath)
  expect(imported.draftVersionId).toBeTruthy()
  expect(imported.publishedVersionId).toBeFalsy()
  await expect(page.getByRole('tab',{name:'原图保留验收'})).toBeVisible()
  expect(requests[0]).toMatch(/\/screens\/import-batch$/)
  expect(after.publishedVersionId).toBe(before.publishedVersionId)
  expect(requests).toHaveLength(1)

  await page.goto(base+'/#/screens')
  await page.getByRole('button',{name:'打开编辑器',exact:true}).click()
  await choose('从文件新建')
  await modal.getByLabel('目标目录').selectOption(folder.id)
  await modal.getByRole('button',{name:'创建草稿',exact:true}).click()
  await expect(page.getByText('已创建 1 个画面',{exact:true}).filter({visible:true})).toBeVisible({timeout:40_000})
  const found=await api('/screens?folderId='+encodeURIComponent(folder.id))
  expect(found.items).toHaveLength(1)
  expect(found.items[0].publishedVersionId).toBeFalsy()
  expect(found.items[0].folderId).toBe(folder.id)
  expect(requests).toHaveLength(2)
})
test('全图绑定区分无效、未绑定、无数据和质量异常，定位后复用单图元检查器',async({page})=>{
  const {base,api,auth}=session()
  const conn=await api('/connections','POST',{name:'绑定诊断仿真',protocol:'simulator',options:{}})
  const point=(code:string,name:string)=>api('/points','POST',{connectionId:conn.id,code,name,type:'float64',scanMs:1000,historyMode:'off',historyMs:1000,source:{kind:'constant',value:1}})
  const x=await point('audit.bad','待恢复液位'), y=await point('audit.empty','待采集压力'), z=await point('audit.removed','归档样例')
  const screen=await api('/screens','POST',{name:'全图绑定核对',slug:'binding-audit-followup',mode:'editable'})
  const path='/screens/'+screen.id
  const row=(id:string, name:string, p?:string)=>({id,name,type:'text',layerId:'main',z:1,transform:[1,0,0,1,20,20],
    geometry:{text:name,width:120,height:24},style:{fill:'#345678',fontSize:15},
    bindings:p?[{property:'text',op:'identity',pointIds:[p]}]:[],actions:[]})
  await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:drawing([
    row('unbound','纯标签'),row('missing','旧仪表',z.id),
    row('bad','液位显示',x.id),row('empty','压力显示',y.id)
  ])})
  await auth(page)
  // Persist only valid references (SQLite rejects arbitrary missing IDs).
  // Exercise the real metadata endpoint, then simulate a point disappearing
  // from its active catalog snapshot; sample flags stay deterministic.
  await page.route('**/api/v1/points/inspect',async route=>{
    const response=await route.fetch()
    expect(response.ok()).toBe(true)
    const json=await response.json()
    expect(json.data.items.some((item:{id:string})=>item.id===z.id)).toBe(true)
    json.data.items=json.data.items.filter((item:{id:string})=>item.id!==z.id)
    await route.fulfill({response,json})
  })
  await page.route('**/api/v1/values/latest', route=>route.fulfill({json:{data:{items:[
    {pointId:x.id,quality:'bad',value:null},{pointId:y.id,quality:'unknown',value:null},
  ]}}}))
  let metadataQueries=0
  page.on('request',r=>{if(r.url().endsWith('/points/inspect'))metadataQueries++})
  await page.goto(base+'/#'+path+'/edit')
  const open=page.getByRole('button',{name:'全图点位绑定',exact:true})
  await open.click()
  const modal=page.getByRole('dialog',{name:'全图点位绑定'})
  const item=(id:string)=>modal.locator('[data-audit-object="'+id+'"]')
  await expect(item('unbound')).toContainText('未绑定')
  await expect(item('missing')).toContainText('无效引用')
  await expect(item('bad')).toContainText('质量异常')
  await expect(item('bad')).toContainText('待恢复液位')
  await expect(item('empty')).toContainText('无数据')
  expect(metadataQueries).toBe(1)

  const select=modal.getByLabel('绑定状态')
  await select.selectOption('quality')
  await expect(modal.locator('tbody tr')).toHaveCount(1)
  await item('bad').getByRole('button',{name:'定位图元',exact:true}).click()
  await expect(modal).toHaveCount(0)
  await expect(page.getByRole('tab',{name:'样式',exact:true})).toHaveAttribute('aria-selected','true')
  await open.click()
  await expect(select).toHaveValue('quality')
  await expect(item('bad')).toBeVisible()
  expect(metadataQueries).toBe(1)
  await modal.getByRole('button',{name:'关闭',exact:true}).click()
  expect((await api(path)).publishedVersionId).toBeFalsy()
})

test('管道预览独立，速度和反向配置作为一步撤销并随发布保存',async({page})=>{
  test.setTimeout(75_000)
  const {base,api,auth}=session()
  const screen=await api('/screens','POST',{name:'管道外观验收',slug:'pipe-appearance-editor',mode:'editable'})
  const path='/screens/'+screen.id
  const pipe={id:'demo-pipe',name:'示例管道',type:'polyline',layerId:'main',z:0,transform:[1,0,0,1,40,40],
    geometry:{width:150,height:80,points:[{x:0,y:0},{x:75,y:0},{x:150,y:80}]}, style:{stroke:'#56aaf7',strokeWidth:8,pipeBand:true},
    bindings:[],actions:[]}
  await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:drawing([pipe])})
  await auth(page)
  await page.goto(base+'/#'+path+'/edit')
  await page.getByLabel('自动保存草稿').uncheck()
  await page.locator('.object-row[data-object-id="demo-pipe"]').click()
  await page.getByRole('tab',{name:'动画',exact:true}).click()
  await page.getByRole('button',{name:/流动.*未绑定/}).click()
  const area=page.getByRole('region',{name:'流动外观'})
  const preview=area.getByLabel('流动动画示例')
  const undo=page.getByRole('button',{name:'撤销',exact:true})
  await area.getByRole('button',{name:'临时预览',exact:true}).click()
  await area.getByRole('spinbutton',{name:'流动速度'}).fill('2')
  await area.getByRole('checkbox',{name:'反转图形方向'}).check()
  await expect(preview).toHaveAttribute('data-rate','2')
  await expect(preview).toHaveAttribute('data-reversed','true')
  const picture = preview.getByRole('img',{name:'使用模拟正向信号的管道'})
  const strip = picture.locator('.flow-strip')
  const raster = picture.locator('canvas')
  await expect(raster).toHaveCount(1)
  const surface = await raster.elementHandle()
  const phases = await raster.evaluate((canvas:HTMLCanvasElement)=>{
    const ctx=canvas.getContext('2d')!, h=canvas.height/13
    const frame=(n:number)=>ctx.getImageData(0,n*h,canvas.width,h).data
    const first=frame(0),middle=frame(6),last=frame(12)
    return {dpr:canvas.width/224,ratio:canvas.height/canvas.width,
      matches:first.every((v,i)=>v===last[i]),different:first.some((v,i)=>v!==middle[i]),
      ink:first.some((v,i)=>i%4===0&&v===86&&first[i+1]===170&&first[i+2]===247&&first[i+3]===255)}
  })
  expect([1,2]).toContain(phases.dpr)
  expect(phases.ratio).toBeCloseTo(13*44/224)
  expect(phases).toMatchObject({matches:true,different:true,ink:true})
  await expect(strip).toHaveCSS('animation-play-state','running')
  await expect(strip).toHaveCSS('animation-direction','reverse')
  await expect(strip).toHaveCSS('animation-duration','0.18s')
  await area.getByRole('spinbutton',{name:'流动速度'}).fill('0')
  await expect(strip).toHaveCSS('animation-play-state','paused')
  await area.getByRole('spinbutton',{name:'流动速度'}).fill('2')
  await page.emulateMedia({reducedMotion:'reduce'})
  await expect(strip).toHaveCSS('animation-name','none')
  await page.emulateMedia({reducedMotion:'no-preference'})
  expect(await raster.evaluate((el,previous)=>el===previous,surface!)).toBe(true)
  await expect(undo).toBeDisabled()
  await area.getByRole('button',{name:'关闭临时预览',exact:true}).click()
  await expect(preview).toHaveCount(0)
  expect(await surface!.evaluate(el=>el.isConnected)).toBe(false)
  expect((await api(path+'/draft')).scene.objects[0].style).toEqual(pipe.style)
  await area.getByRole('button',{name:'应用到草稿',exact:true}).click()
  await expect(undo).toBeEnabled()
  await undo.click()
  await expect(undo).toBeDisabled()
  await page.getByRole('button',{name:'重做',exact:true}).click()
  await page.getByRole('button',{name:'保存草稿',exact:true}).click()
  await expect.poll(async()=>(await api(path+'/draft')).scene.objects[0].style).toMatchObject({flowRate:2,flowReverse:true})
  const saved=await api(path+'/draft')
  await api(path+'/publish','POST',{expectedVersion:saved.screenVersion,confirmWarnings:true})
  expect((await api('/runtime/'+screen.slug+'/scene')).objects[0].style).toMatchObject({flowRate:2,flowReverse:true})
})
