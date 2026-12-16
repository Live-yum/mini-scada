import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('5000 图元组合及解组只提交相关记录，撤销重做与保存保留其它图元',async({page})=>{
 test.setTimeout(110_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const s=await api('/screens','POST',{name:'大图组合验收',slug:'group-tx-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const objects=Array.from({length:5000},(_,i)=>({id:'leaf-'+i,type:'rect',layerId:'main',z:i,
   transform:[1,0,0,1,(i%100+1)*8,120+Math.floor(i/100)*6],
   geometry:{width:5,height:4},style:{fill:'#246586'},bindings:[],actions:[]}))
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:840,height:560},
  layers:[{id:'main',visible:true}],objects,assets:[]}})
 const read=async()=>(await api(root+'/draft')).scene.objects
 const before=await read()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const canvas=page.locator('.editor-center canvas').first()
 await expect(canvas).toBeVisible()
 const starting=await canvas.elementHandle()
 await page.getByRole('searchbox',{name:'查找图元'}).fill('leaf-')
 await page.locator('.object-row[data-object-id="leaf-0"]').click()
 await page.locator('.object-row[data-object-id="leaf-1"]').click({modifiers:['Control']})
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const menu=async(name:string)=>{
  await page.locator('.editor-tools summary').filter({hasText:/^编辑$/}).click()
  await button(name).click()
 }
 const save=async(n:number)=>{
  if(await button('保存草稿').isEnabled())await button('保存草稿').click()
  await expect.poll(async()=>(await read()).length).toBe(n)
 }
 const probe=async(action:()=>Promise<void>)=>{
  await page.evaluate(()=>{
   const orig=JSON.stringify,big={compact:0,pretty:0}
   JSON.stringify=function(data,...args){
    if(Array.isArray(data?.objects)&&data.objects.length>=5000)big[args[1]?'pretty':'compact']++
    return Reflect.apply(orig,JSON,[data,...args])
   }as typeof JSON.stringify
   ;(window as any).finishGroupingProbe=()=>{JSON.stringify=orig;return big}
  })
  try{await action()}finally{
   const count=await page.evaluate(()=>(window as any).finishGroupingProbe())
   expect(count.compact).toBe(0)
   expect(count.pretty).toBeLessThanOrEqual(process.env.SCADA_VERIFY_LAZY_DRAFT==='1'?0:1)
  }
 }
 await probe(async()=>{await menu('组合');await expect(button('撤销')).toBeEnabled()})
 await save(5001)
 const grouped=await read(),group=grouped.at(-1)
 expect(group.type).toBe('group')
 expect(grouped.slice(0,2).map((o:any)=>o.parentId)).toEqual([group.id,group.id])
 expect(grouped.slice(2,-1)).toEqual(before.slice(2))
 await probe(async()=>{await menu('解组');await expect(button('撤销')).toBeEnabled()})
 await save(5000)
 const released=await read()
 expect(released.slice(0,2).map((o:any)=>o.parentId??null)).toEqual([null,null])
 expect(released.slice(2)).toEqual(before.slice(2))
 await button('撤销').click()
 await save(5001)
 expect(await read()).toEqual(grouped)
 await button('重做').click()
 await save(5000)
 expect(await read()).toEqual(released)
 expect(await canvas.evaluate((c,original)=>c===original,starting)).toBe(true)
})
