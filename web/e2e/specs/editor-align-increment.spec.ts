import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('多选对齐只更新图元位移，撤销和保存保持同一画布',async({page})=>{
 test.setTimeout(90_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const data=await response.json();expect(response.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const s=await api('/screens','POST',{name:'多选对齐增量验收',slug:'align-delta-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+s.id
 const objects=Array.from({length:5000},(_,i)=>({id:'existing-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,(i%100+1)*8,120+Math.floor(i/100)*6],
  geometry:{width:5,height:4},style:{fill:'#244557'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:840,height:560},
  layers:[{id:'main',visible:true}],objects,assets:[]}})
 const before=(await api(path+'/draft')).scene.objects
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const surface=page.locator('.editor-center canvas').first()
 await expect(surface).toBeVisible()
 const original=await surface.elementHandle()
 await page.locator('.object-row[title="existing-0"]').click()
 await page.locator('.object-row[title="existing-1"]').click({modifiers:['Control']})
 const undo=page.locator('.editor-tools').getByRole('button',{name:'撤销',exact:true})
 for(const label of ['左对齐','水平居中','右对齐','顶对齐','垂直居中','底对齐']){
  await page.getByRole('button',{name:'相对画布'+label,exact:true}).click()
  await expect(undo).toBeEnabled()
  await undo.click()
  await expect(undo).toBeDisabled()
  expect(await surface.evaluate((current,start)=>current===start,original)).toBe(true)
 }
 await page.evaluate(()=>{
  const stringify=JSON.stringify
  const stats={compact:0,pretty:0}
  JSON.stringify=function(value,...args){
   if(Array.isArray(value?.objects)&&value.objects.length>=5000)stats[args[1]?'pretty':'compact']++
   return Reflect.apply(stringify,JSON,[value,...args])
  } as typeof JSON.stringify
  ;(window as any).getAlignStats=()=>{JSON.stringify=stringify;return stats}
 })
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 try{
  await page.locator('.editor-tools summary').filter({hasText:/^对齐$/}).click()
  await button('左对齐').click()
  await expect(button('撤销')).toBeEnabled()
 }finally{
  const stats=await page.evaluate(()=>(window as any).getAlignStats())
  expect(stats.compact).toBe(0)
  expect(stats.pretty).toBeLessThanOrEqual(process.env.SCADA_VERIFY_LAZY_DRAFT==='1'?0:1)
 }
 expect(await surface.evaluate((current,start)=>current===start,original)).toBe(true)
 await button('撤销').click()
 await expect(button('重做')).toBeEnabled()
 await button('重做').click()
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects[0].transform[4]).toBe(0)
 const saved=(await api(path+'/draft')).scene.objects
 expect(saved.slice(0,2).map((o:any)=>o.transform.slice(4))).toEqual([[0,120],[0,120]])
 expect(saved.slice(2)).toEqual(before.slice(2))
})
