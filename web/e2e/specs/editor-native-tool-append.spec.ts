import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'
import {insertComponent} from '../../src/shared/scene/model/sceneComponents'

test('5000 图元下直线、曲线和箭头以追加方式创建并保持旧节点',async({page})=>{
 test.setTimeout(105_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const payload=await r.json();expect(r.ok,JSON.stringify(payload)).toBe(true);return payload.data
 }
 const s=await api('/screens','POST',{name:'绘图工具增量验收',slug:'native-append-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+s.id
 const objects=Array.from({length:5000},(_,i)=>({id:'existing-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,i%100*8,180+Math.floor(i/100)*6],geometry:{width:6,height:4},style:{fill:'#245976'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:840,height:560},
  layers:[{id:'held',locked:true,visible:true},{id:'main',visible:true}],objects,assets:[]}})
 const read=async()=>(await api(path+'/draft')).scene.objects
 const prior=await read()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const surface=page.locator('.editor-center canvas').first()
 await expect(surface).toBeVisible()
 const original=await surface.elementHandle()
 const toolbar=page.getByRole('toolbar',{name:'组态编辑工具条'})
 const button=(name:string)=>toolbar.getByRole('button',{name,exact:true})
 const save=async(length:number)=>{
  const entry=page.getByRole('button',{name:'保存草稿',exact:true})
  if(await entry.isEnabled())await entry.click()
  await expect.poll(async()=>(await read()).length).toBe(length)
 }
 await page.evaluate(()=>{
  const orig=JSON.stringify,metrics={compact:0,pretty:0}
  JSON.stringify=function(data,...args){
   if(Array.isArray(data?.objects)&&data.objects.length>=5000)metrics[args[1]?'pretty':'compact']++
   return Reflect.apply(orig,JSON,[data,...args])
  } as typeof JSON.stringify
  ;(window as any).endNativeAppendProbe=()=>{JSON.stringify=orig;return metrics}
 })
 try{
  for(const tool of ['直线','曲线','箭头']){
   await button(tool).click()
   await page.locator('.placement-overlay').click()
 }
  await expect(button('撤销')).toBeEnabled()
 }finally{
  const metrics=await page.evaluate(()=>(window as any).endNativeAppendProbe())
  expect(metrics.compact).toBe(0)
  expect(metrics.pretty).toBeLessThanOrEqual(process.env.SCADA_VERIFY_LAZY_DRAFT==='1'?0:5)
 }
 await save(5004)
 const saved=await read()
 expect(saved.slice(0,5000)).toEqual(prior)
 const suffix=saved.slice(5000)
 expect(suffix.every((x:any)=>x.layerId==='main')).toBe(true)
 expect(suffix.map((x:any)=>x.type)).toEqual(['polyline','polyline','polyline','polyline'])
 expect(suffix[1].geometry.bezier).toBeTruthy()
 expect(await surface.evaluate((el,start)=>el===start,original)).toBe(true)
 await button('撤销').click()
 await save(5002)
 await button('重做').click()
 await save(5004)
 expect(await read()).toEqual(saved)
 for(const tool of ['圆角矩形','六边形','三角形','五角星','扇形']){
   await button(tool).click()
   await page.locator('.placement-overlay').click()
 }
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=>(await read()).length).toBe(5009)
 const shapes=(await read()).slice(-5)
 expect(shapes.map((shape:any)=>shape.geometry.points.length)).toEqual([24,6,3,10,32])
 expect(shapes.every((shape:any)=>shape.geometry.closed&&shape.layerId==='main')).toBe(true)
 await button('撤销').click()
 await save(5008)
 expect(await surface.evaluate((el,start)=>el===start,original)).toBe(true)
})

test('绘图工具栏不显示工艺组件，组件库仍能插入泵阀并保留旧图元', async ({page}) => {
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  expect(r.ok,method+' '+path+' '+r.status).toBe(true)
  return (await r.json()).data
 }
 const drawing=await api('/screens','POST',{name:'绘图和工艺组件入口验收',slug:'editor-drawing-tools-'+Date.now().toString(36),mode:'editable'})
 const draftPath='/screens/'+drawing.id+'/draft'
 const existing={id:'existing-equipment',type:'text',layerId:'main',z:0,transform:[1,0,0,1,30,40],
  geometry:{width:110,height:22,text:'既有泵阀注记'},style:{fill:'#234567',fontSize:14},bindings:[],actions:[]}
 const oldScene={schemaVersion:1,mode:'editable',canvas:{width:660,height:500},
  layers:[{id:'main',visible:true}],objects:[existing],assets:[]}
 const withOldPump=insertComponent(oldScene,'pump','pump-abcdef01')
 expect(withOldPump).not.toBeNull()
 const withOldValve=insertComponent(withOldPump!.scene,'valve','valve-abcdef02')
 expect(withOldValve).not.toBeNull()
 await api(draftPath,'PUT',{expectedVersion:drawing.version,scene:withOldValve!.scene})
 const initial=(await api(draftPath)).scene.objects
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.setViewportSize({width:390,height:844})
 const url=rt.baseURL+'/#/screens/'+drawing.id+'/edit'
 await page.goto(url)
 const toolbar=page.getByRole('toolbar',{name:'组态编辑工具条'})
 const shapes=toolbar.getByRole('group',{name:'基础图元'})
 const paths=toolbar.getByRole('group',{name:'线条与轨迹'})
 for(const width of [390,1440]){
  await page.setViewportSize({width,height:844})
  await expect(toolbar).toBeVisible()
  await expect(toolbar.getByRole('button',{name:/^(泵|阀门|泵站|阀门组|立式储罐|换热器)$/})).toHaveCount(0)
  await expect(toolbar.locator('[title="泵"],[title="阀门"],[aria-label="泵阀组件"]')).toHaveCount(0)
  for(const name of ['椭圆','圆角矩形','矩形','六边形','三角形','五角星','扇形','文本'])
   await expect(shapes.getByRole('button',{name,exact:true})).toBeVisible()
  for(const name of ['直线','曲线','箭头','节点','节点连线','节点管道','自由管道','直角管线'])
   await expect(paths.getByRole('button',{name,exact:true})).toBeVisible()
  for(const name of ['选择','撤销','重做','放大','缩小'])
   await expect(toolbar.getByRole('button',{name,exact:true})).toBeVisible()
  await expect(page.getByRole('button',{name:'保存草稿',exact:true})).toBeVisible()
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width+1)
 }
 const library=page.getByRole('complementary',{name:'资源面板'})
 await library.getByRole('tab',{name:'组件',exact:true}).click()
 for(const [key,label] of [['pump','泵'],['valve','阀门']]){
  const tile=library.locator(`button[data-catalog-key="${key}"]`)
  await expect(tile).toHaveAccessibleName(label)
  await tile.click()
  await expect(tile).toHaveAttribute('aria-pressed','true')
  await page.locator('.placement-overlay').click()
 }
 const save=page.getByRole('button',{name:'保存草稿',exact:true})
 if(await save.isEnabled()) await save.click()
 const equipment=async()=>(await api(draftPath)).scene.objects
 await expect.poll(async()=>(await equipment()).flatMap((object:any)=>object.type==='text'?[object.geometry.text]:[]))
  .toEqual(expect.arrayContaining(['既有泵阀注记','P-101','XV-101']))
 const saved=await equipment()
 expect(saved.slice(0,initial.length)).toEqual(initial)
 await page.reload()
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 expect(await equipment()).toEqual(saved)
})
