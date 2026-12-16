import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('5000 图元画面复制、粘贴、撤销，保留原画布和所有旧图元',async({page})=>{
 test.setTimeout(90_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const screen=await api('/screens','POST',{name:'粘贴增量验收',slug:'clipboard-append-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+screen.id
 const objects=Array.from({length:5000},(_,i)=>({id:'source-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,i%100*8,200+Math.floor(i/100)*6],geometry:{width:5,height:4},style:{fill:'#244557'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:840,height:560},layers:[{id:'main',visible:true}],objects,assets:[]}})
 const before=(await api(path+'/draft')).scene.objects
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const surface=page.locator('.editor-center canvas').first()
 await expect(surface).toBeVisible()
 const original=await surface.elementHandle()
 await page.locator('.object-row[data-object-id="source-0"]').click()
 await page.locator('.object-row[data-object-id="source-1"]').click({modifiers:['Control']})
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const menu=async(name:string)=>{
  await page.locator('.editor-tools summary').filter({hasText:/^编辑$/}).click()
  await button(name).click()
 }
 const status=page.locator('.editor-status')
 await menu('复制')
 const withProbe=async(action:()=>Promise<void>)=>{
  await page.evaluate(()=>{
   const stringify=JSON.stringify
   const stats={compact:0,pretty:0}
   JSON.stringify=function(value,...args){
    if(Array.isArray(value?.objects)&&value.objects.length>=5000)stats[args[1]?'pretty':'compact']++
    return Reflect.apply(stringify,JSON,[value,...args])
   } as typeof JSON.stringify
   ;(window as any).getClipboardStats=()=>{JSON.stringify=stringify;return stats}
  })
  try{await action()}finally{
   const stats=await page.evaluate(()=>(window as any).getClipboardStats())
   expect(stats.compact).toBe(0)
   expect(stats.pretty).toBeLessThanOrEqual(process.env.SCADA_VERIFY_LAZY_DRAFT==='1'?0:1)
  }
 }
 await withProbe(async()=>{await menu('粘贴');await expect(status).toContainText('图元 5002')})
 await withProbe(async()=>{await button('撤销').click();await expect(status).toContainText('图元 5000')})
 await withProbe(async()=>{await button('重做').click();await expect(status).toContainText('图元 5002')})
 expect(await surface.evaluate((current,start)=>current===start,original)).toBe(true)
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects.length).toBe(5002)
 const after=(await api(path+'/draft')).scene.objects
 expect(after.slice(0,5000)).toEqual(before)
 expect(after.slice(5000).map((o:any)=>[o.z,...o.transform.slice(4)])).toEqual([[5000,12,212],[5001,20,212]])
})
