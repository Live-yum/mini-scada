import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('大图插入工业组件不重建整图检查点，保留画布且可回滚',async({page})=>{
 test.setTimeout(90_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const s=await api('/screens','POST',{name:'组件增量验收',slug:'catalog-append-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+s.id
 const shape=(i:number)=>({id:'existing-'+i,type:'rect',layerId:'main',z:i,transform:[1,0,0,1,i%100*8,200+Math.floor(i/100)*6],
  geometry:{width:5,height:4},style:{fill:'#244557'},bindings:[],actions:[]})
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:840,height:560},layers:[{id:'main',visible:true}],assets:[],objects:Array.from({length:5000},(_,i)=>shape(i))}})
 const initial=(await api(path+'/draft')).scene.objects
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const surface=page.locator('.editor-center canvas').first()
 await expect(surface).toBeVisible()
 const original=await surface.elementHandle()
 await page.getByRole('tab',{name:'组件',exact:true}).click()
 await page.getByRole('button',{name:'设备与容器',exact:true}).click()
 const startProbe=()=>page.evaluate(()=>{
  const original=JSON.stringify
  const counts={compact:0,pretty:0}
  JSON.stringify=function(value,...args){
   if(Array.isArray(value?.objects)&&value.objects.length>=5000)counts[args[1]?'pretty':'compact']++
   return Reflect.apply(original,JSON,[value,...args])
  } as typeof JSON.stringify
  ;(window as any).finishPresetProbe=()=>{JSON.stringify=original;return counts}
 })
 const checkProbe=async()=>{
  const counts=await page.evaluate(()=> (window as any).finishPresetProbe())
  expect(counts.compact).toBe(0)
  expect(counts.pretty).toBeLessThanOrEqual(process.env.SCADA_VERIFY_LAZY_DRAFT==='1'?0:1)
 }
 await startProbe()
 try{
  await page.locator('[data-catalog-key="tank"]').click()
  await page.locator('.placement-overlay').click()
  await expect(page.locator('.editor-status')).toContainText('图元 5007')
 }finally{await checkProbe()}
 expect(await surface.evaluate((element,initial)=>element===initial,original)).toBe(true)
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 await startProbe()
 try{
  await button('撤销').click()
  await expect(page.locator('.editor-status')).toContainText('图元 5000')
 }finally{await checkProbe()}
 await startProbe()
 try{
  await button('重做').click()
  await expect(page.locator('.editor-status')).toContainText('图元 5007')
 }finally{await checkProbe()}
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects.length).toBe(5007)
 const saved=(await api(path+'/draft')).scene.objects
 expect(saved.slice(0,5000)).toEqual(initial)
 expect(saved.slice(5000).every((o:any)=>o.id.startsWith('gallery-'))).toBe(true)
 await startProbe()
 try{
  await button('矩形').click()
  await page.locator('.placement-overlay').click()
  await expect(page.locator('.editor-status')).toContainText('图元 5008')
 }finally{await checkProbe()}
 await startProbe()
 try{
  await button('删除图元').click()
  await expect(page.locator('.editor-status')).toContainText('图元 5007')
 }finally{await checkProbe()}
 await startProbe()
 try{
  await button('撤销').click()
  await expect(page.locator('.editor-status')).toContainText('图元 5008')
 }finally{await checkProbe()}
 await startProbe()
 try{
  await button('重做').click()
  await expect(page.locator('.editor-status')).toContainText('图元 5007')
 }finally{await checkProbe()}
 expect(await surface.evaluate((element,start)=>element===start,original)).toBe(true)
})
