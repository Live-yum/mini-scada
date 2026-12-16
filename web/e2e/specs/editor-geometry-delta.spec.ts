import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('5000 图元尺寸与旋转中心手柄只提交目标，保留画布和历史',async({page})=>{
 test.setTimeout(100_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const s=await api('/screens','POST',{name:'几何手柄增量验收',slug:'geometry-delta-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+s.id
 const objects=Array.from({length:4998},(_,i)=>({id:'old-'+i,type:'rect',layerId:'base',z:i,transform:[1,0,0,1,i%100*8,160+Math.floor(i/100)*6],
  geometry:{width:5,height:4},style:{fill:'#244557'},bindings:[],actions:[]}))
 objects.push(...(['base','top'].map((layerId,i)=>({id:'target-'+layerId,type:'rect',layerId:'base',z:4999+i,transform:[1,0,0,1,i?220:20,20],
  geometry:{width:80,height:70},style:{fill:i?'#c32226':'#164dba'},bindings:[],actions:[]}))))
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:840,height:560},
  layers:[{id:'base',visible:true},{id:'top',visible:true}],objects,assets:[]}})
 const before=(await api(path+'/draft')).scene.objects
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const surface=page.locator('.editor-center canvas').first()
 await expect(surface).toBeVisible()
 const original=await surface.elementHandle()
 await page.getByRole('searchbox',{name:'查找图元'}).fill('target-')
 await page.locator('.object-row[data-object-id="target-base"]').click()
 const drag=async(x:number,y:number,endX:number,endY:number)=>{
  const b=await page.locator('.canvas-sizer').boundingBox();expect(b).not.toBeNull()
  const px=(n:number)=>b!.x+n*b!.width/840,py=(n:number)=>b!.y+n*b!.height/560
  await page.mouse.move(px(x),py(y));await page.mouse.down()
  await page.mouse.move(px(endX),py(endY),{steps:8});await page.mouse.up()
 }
 const probe=async(action:()=>Promise<void>)=>{
  await page.evaluate(()=>{
   const stringify=JSON.stringify
   const stats={compact:0,pretty:0}
   JSON.stringify=function(value,...args){
    if(Array.isArray(value?.objects)&&value.objects.length>=5000)stats[args[1]?'pretty':'compact']++
    return Reflect.apply(stringify,JSON,[value,...args])
   } as typeof JSON.stringify
   ;(window as any).getLayerStats=()=>{JSON.stringify=stringify;return stats}
  })
  try{await action()}finally{
   const stats=await page.evaluate(()=>(window as any).getLayerStats())
   expect(stats.compact).toBe(0)
   expect(stats.pretty).toBeLessThanOrEqual(process.env.SCADA_VERIFY_LAZY_DRAFT==='1'?0:1)
  }
 }
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 await probe(async()=>{
  await drag(100,90,126,109)
  await expect(button('撤销')).toBeEnabled()
 })
 await probe(async()=>{await drag(73,64.5,46.5,42.25)})
 expect(await surface.evaluate((c,a)=>c===a,original)).toBe(true)
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects[4998].geometry.width).toBeGreaterThan(100)
 const after=(await api(path+'/draft')).scene.objects
 expect(after[4998].geometry.width).toBeCloseTo(106,0)
 expect(after[4998].geometry.height).toBeCloseTo(89,0)
 expect(after[4998].pivot[0]).toBeCloseTo(.25,1)
 expect(after[4998].pivot[1]).toBeCloseTo(.25,1)
 expect(after.filter((_:any,index:number)=>index!==4998)).toEqual(before.filter((_:any,index:number)=>index!==4998))
 await button('撤销').click()
 await button('撤销').click()
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects[4998]).toEqual(before[4998])
})
