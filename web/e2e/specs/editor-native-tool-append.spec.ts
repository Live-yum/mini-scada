import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('5000 图元下直线、泵阀、曲线和箭头以追加方式创建并保持旧节点',async({page})=>{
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
  for(const tool of ['直线','阀门','泵','曲线','箭头']){
   await button(tool).click()
   await page.locator('.placement-overlay').click()
 }
  await expect(button('撤销')).toBeEnabled()
 }finally{
  const metrics=await page.evaluate(()=>(window as any).endNativeAppendProbe())
  expect(metrics.compact).toBe(0)
  expect(metrics.pretty).toBeLessThanOrEqual(process.env.SCADA_VERIFY_LAZY_DRAFT==='1'?0:5)
 }
 await save(5010)
 const saved=await read()
 expect(saved.slice(0,5000)).toEqual(prior)
 const suffix=saved.slice(5000)
 expect(suffix.every((x:any)=>x.layerId==='main')).toBe(true)
 expect(suffix.map((x:any)=>x.type)).toEqual(['polyline','polyline','polyline','text','ellipse','polyline','text','polyline','polyline','polyline'])
 expect(suffix[7].geometry.bezier).toBeTruthy()
 expect(await surface.evaluate((el,start)=>el===start,original)).toBe(true)
 await button('撤销').click()
 await save(5008)
 await button('重做').click()
 await save(5010)
 expect(await read()).toEqual(saved)
 for(const tool of ['圆角矩形','六边形','三角形','五角星','扇形']){
   await button(tool).click()
   await page.locator('.placement-overlay').click()
 }
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=>(await read()).length).toBe(5015)
 const shapes=(await read()).slice(-5)
 expect(shapes.map((shape:any)=>shape.geometry.points.length)).toEqual([24,6,3,10,32])
 expect(shapes.every((shape:any)=>shape.geometry.closed&&shape.layerId==='main')).toBe(true)
 await button('撤销').click()
 await save(5014)
 expect(await surface.evaluate((el,start)=>el===start,original)).toBe(true)
})
