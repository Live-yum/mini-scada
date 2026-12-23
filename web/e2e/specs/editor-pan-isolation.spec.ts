import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('独立平移工具拖过可编辑图元时不拖动该图元',async({page})=>{
 const rt=loadRuntime()
 async function api(tail:string,method:string,body:unknown){
  const r=await fetch(rt.baseURL+'/api/v1'+tail,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   'Content-Type':'application/json','X-CSRF-Token':rt.csrf},body:JSON.stringify(body)})
  expect(r.ok).toBe(true)
  return (await r.json()).data
 }
 const row=await api('/screens','POST',{name:'平移与拖动隔离',slug:'pan-no-node-drag',mode:'editable'})
 const path='/screens/'+row.id
 await api(path+'/draft','PUT',{expectedVersion:row.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:1600,height:1000},layers:[{id:'l'}],assets:[],objects:[{
   id:'pan-over-me',type:'rect',layerId:'l',transform:[1,0,0,1,710,440],geometry:{width:180,height:120},style:{fill:'#1691af'},
  }]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const pt=async()=>{
  const b=await page.locator('.canvas-sizer').boundingBox()
  if(!b)throw Error('画布未就绪')
  return {x:b.x+b.width/2,y:b.y+b.height/2,z:b.width}
 }
 let q=await pt()
 await page.mouse.move(q.x,q.y)
 await page.keyboard.down('Control')
 await page.mouse.wheel(0,-180)
 await page.keyboard.up('Control')
 await expect.poll(async()=> (await pt()).z).toBeGreaterThan(q.z)
 await page.getByRole('button',{name:'平移',exact:true}).click()
 q=await pt()
 const scroll=page.locator('.canvas-scroll')
 const before=await scroll.evaluate(el=>el.scrollLeft)
 await page.mouse.move(q.x,q.y)
 await page.mouse.down()
 // A second touch must not move or release the mouse-owned pan.
 for(const type of ['pointermove','pointerup','pointercancel']){
  await scroll.dispatchEvent(type,{pointerId:77,pointerType:'touch',clientX:q.x-90,clientY:q.y-40,buttons:1})
  expect(await scroll.evaluate(el=>el.scrollLeft)).toBe(before)
 }
 await page.mouse.move(q.x-54,q.y-25,{steps:8})
 await page.mouse.up()
 await expect.poll(()=>scroll.evaluate(el=>el.scrollLeft)).toBeGreaterThan(before+10)
 for(const reason of ['lostpointercapture','pointercancel','blur']){
  q=await pt()
  await page.mouse.move(q.x,q.y)
  await scroll.evaluate(el=>el.addEventListener('pointerdown',event=>{
   el.setAttribute('data-pan-id',String((event as PointerEvent).pointerId))
  },{capture:true,once:true}))
  await page.mouse.down()
  const pointerId=Number(await scroll.getAttribute('data-pan-id'))
  expect(pointerId).toBeGreaterThan(0)
  await page.mouse.move(q.x-3,q.y)
  const atInterruption=await scroll.evaluate(el=>el.scrollLeft)
  if(reason==='blur')await page.evaluate(()=>window.dispatchEvent(new Event('blur')))
  else if(reason==='pointercancel')await scroll.dispatchEvent(reason,{pointerId})
  else await scroll.evaluate((el,id)=>el.releasePointerCapture(id),pointerId)
  await page.mouse.move(q.x-40,q.y)
  await page.mouse.up()
  expect(await scroll.evaluate(el=>el.scrollLeft)).toBe(atInterruption)
 }
 await page.getByRole('button',{name:'选择',exact:true}).click()
 q=await pt()
 await page.mouse.click(q.x-5,q.y-4)
 await expect(page.locator('[data-editor-key="pan-over-me:x"]')).toHaveValue('710')
 await expect(page.locator('[data-editor-key="pan-over-me:y"]')).toHaveValue('440')
 await expect(page.getByRole('button',{name:'撤销',exact:true})).toBeDisabled()
})

test('大画面使用共享 Leafer 事件；拖动、保存及鹰眼末尾像素完整',async({page},info)=>{
 test.setTimeout(70_000)
 const rt=loadRuntime(),label='large-editor-'+info.project.name
 async function api(tail:string,method='GET',body?:unknown){
  const r=await fetch(rt.baseURL+'/api/v1'+tail,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  expect(r.ok,method+' '+tail+' HTTP '+r.status).toBe(true)
  return (await r.json()).data
 }
 const row=await api('/screens','POST',{name:label,slug:label,mode:'editable'})
 const path='/screens/'+row.id
 function rect(id:string,x:number,y:number,width:number,height:number,fill:string){
  return {id,type:'rect',layerId:'l',transform:[1,0,0,1,x,y],geometry:{width,height},style:{fill}}
 }
 const objects=Array.from({length:10000},(_,i)=>rect('grid-'+i,10+5*(i%200),10+6*Math.floor(i/200),3,4,'#228749'))
 objects.push(rect('active-probe',720,440,180,100,'#d7443a'),rect('tail-probe',1410,835,100,100,'#a43c88'))
 await api(path+'/draft','PUT',{expectedVersion:row.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:1600,height:1000},layers:[{id:'l'}],assets:[],objects}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 const errors:string[]=[]
 page.on('pageerror',error=>errors.push(error.message))
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible({timeout:25_000})
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.getByRole('tab',{name:'鹰眼',exact:true}).click()
 const overview=page.getByRole('img',{name:'画面鹰眼预览'}).locator('canvas')
 async function overviewHasTail(){
  return overview.evaluate((canvas:HTMLCanvasElement)=>{
   const pixel=canvas.getContext('2d')!.getImageData(Math.floor(canvas.width*1460/1600),Math.floor(canvas.height*885/1000),1,1).data
   return pixel[0]===164&&pixel[1]===60&&pixel[2]===136&&pixel[3]===255
  })
 }
 await expect.poll(overviewHasTail,{timeout:15_000}).toBe(true)
 const canvas=page.locator('.canvas-sizer')
 const point=async(x:number,y:number)=>canvas.evaluate((e,[x,y])=>{
  const r=e.getBoundingClientRect()
  return {x:r.x+r.width*x/1600,y:r.y+r.height*y/1000}
 },[x,y])
 const a=await point(766,488)
 await page.mouse.click(a.x,a.y)
 const xField=page.locator('[data-editor-key="active-probe:x"]')
 await expect(xField).toHaveValue('720')
 const b=await point(841,488)
 await page.mouse.move(a.x,a.y)
 await page.mouse.down();await page.mouse.move(b.x,b.y,{steps:6});await page.mouse.up()
 await expect.poll(async()=>Number(await xField.inputValue())).toBeGreaterThan(740)
 const moved=Number(await xField.inputValue())
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=>Number((await api(path+'/draft')).scene.objects.find((o:{id:string})=>o.id==='active-probe')?.transform[4]),{timeout:20_000}).toBeCloseTo(moved,3)
 expect((await api(path+'/draft')).scene.objects).toHaveLength(10002)
 await page.reload()
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 const c=await point(moved+45,491)
 await page.mouse.click(c.x,c.y)
 await expect(xField).toHaveValue(String(moved))
 expect(errors).toEqual([])
})
