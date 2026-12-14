import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

function setup(){
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 return {rt,api}
}

test('缩放只改变工作区，拖放扩展画面且一次可撤销',async({page})=>{
 test.setTimeout(25000)
 const {rt,api}=setup()
 const s=await api('/screens','POST',{name:'工作区扩展验收',slug:'workspace-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const objects=Array.from({length:2},(_,i)=>({id:'leaf-'+i,type:'rect',layerId:'main',z:i,
   transform:[1,0,0,1,20+i*120,20],
   geometry:{width:90,height:80},style:{fill:'#246586'},bindings:[],actions:[]}))
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:320,height:260},
  layers:[{id:'main',visible:true}],objects,assets:[]}})


 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const canvas=page.locator('.editor-center canvas').first()
 await expect(canvas).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.locator('.zoom-readout').selectOption('50')
 const size=page.locator('.canvas-strip-size')
 await expect(size).toHaveText('320 × 260')
 const start=(await page.locator('.canvas-sizer').boundingBox())!
 expect(start.width).toBe(160)
 const tool=(name:string)=>page.locator('.editor-tools').getByRole('button',{name,exact:true})
 await tool('矩形').click()
 // The click anchors the top-left at (-120, -90) at 50% zoom.
 await page.mouse.click(start.x-60,start.y-45)
 await expect(page.locator('.placement-overlay')).toHaveCount(0)
 await expect(size).toHaveText('440 × 350')
 await tool('撤销').click()
 await expect(size).toHaveText('440 × 350')
 await expect(page.locator('.object-row')).toHaveCount(2)
 await page.getByRole('tab',{name:'组件',exact:true}).click()
 await page.getByRole('button',{name:'设备与容器',exact:true}).click()
 const workspace=page.locator('.canvas-scroll')
 const viewport=(await workspace.boundingBox())!
 await page.locator('[data-catalog-key="tank"]').dragTo(workspace,{targetPosition:{
  x:viewport.width-140,y:viewport.height-150}})
 await expect(page.locator('.object-row')).toHaveCount(9)
 const expanded=(await page.locator('.canvas-sizer').boundingBox())!
 expect(expanded.width).toBeGreaterThan(start.width)
 expect(expanded.height).toBeGreaterThan(start.height)
 await page.getByRole('button',{name:'保存草稿',exact:true}).first().click()
 await expect(page.locator('.editor-state')).toContainText('有草稿')
 await expect(page.locator('.editor-feedback-slot,.draft-feedback')).toHaveCount(0)
 const saved=(await api(root+'/draft')).scene
 expect(saved.objects).toHaveLength(9)
 expect(saved.objects[0].transform).toEqual(objects[0].transform)
 expect(saved.canvas).toMatchObject({width:320,height:260})
 await page.reload()
 await expect(page.locator('.object-row')).toHaveCount(9)
})

test('50000px workspace renders and selects distant objects with a bounded raster',async({page})=>{
 test.setTimeout(25000)
 const {rt,api}=setup()
 const s=await api('/screens','POST',{name:'Large canvas',slug:'large-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const objects=[0,49800].map((offset,i)=>({id:i?'far':'near',type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,offset,offset],geometry:{width:160,height:140},style:{fill:'#246586'},bindings:[],actions:[]}))
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:50000,height:50000,fit:'none',align:'top-left',overflow:'auto'},
  layers:[{id:'main',visible:true}],objects,assets:[]}})
 await api(root+'/publish','POST',{expectedVersion:s.version+1,confirmWarnings:true})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 async function checkFar(scroll:string,host:string){
  const surface=page.locator(host)
  await expect(surface.locator('canvas').first()).toBeVisible()
  await expect.poll(()=>surface.evaluate(el=>el.getBoundingClientRect().width)).toBeGreaterThan(49000)
  const viewport=page.locator(scroll)
  const budget=await viewport.evaluate(el=>(el.clientWidth+384)*(el.clientHeight+384)*devicePixelRatio**2)
  await expect.poll(()=>surface.evaluate(el=>{
   const canvas=el.querySelector('canvas')!
   return canvas.width*canvas.height
  })).toBeLessThanOrEqual(budget)
  await viewport.evaluate(el=>el.scrollTo(el.scrollWidth,el.scrollHeight))
  await expect.poll(()=>surface.evaluate(el=>{
   const box=el.getBoundingClientRect(),canvas=el.querySelector('canvas')!,r=canvas.getBoundingClientRect()
   if(canvas.width>4096||canvas.height>4096)return 'oversized'
   return [...canvas.getContext('2d')!.getImageData((box.x+49870-r.x)*canvas.width/r.width,
    (box.y+49860-r.y)*canvas.height/r.height,1,1).data]
  })).toEqual([36,101,134,255])
  const box=(await surface.boundingBox())!
  await page.mouse.click(box.x+49870,box.y+49860)
 }
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.locator('.zoom-readout').selectOption('100')
 await checkFar('.canvas-scroll','.canvas-sizer')
 await expect(page.locator('.ruler-h')).toContainText('49800')
 await expect(page.locator('[data-editor-key="far:x"]')).toHaveValue('49800')
 await page.goto(rt.baseURL+'/view/'+s.slug)
 await checkFar('.scene-viewport','.scene-viewport .canvas')
 await expect(page.locator('.scene-viewport .canvas')).toHaveCSS('width','49960px')
})

test('Ctrl wheel expands the editor independently of published content',async({page})=>{
 const {rt,api}=setup()
 const s=await api('/screens','POST',{name:'Wheel workspace',slug:'wheel-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const scene={schemaVersion:1,mode:'editable',canvas:{width:1920,height:1080,fit:'none',align:'top-left',overflow:'auto'},
  layers:[{id:'main',visible:true}],assets:[],objects:[{id:'plate',type:'rect',layerId:'main',z:0,
   transform:[1,0,0,1,0,0],geometry:{width:1920,height:1080},style:{fill:'#246586'},bindings:[],actions:[]}]}
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 let writes=0
 page.on('request',r=>{if(r.method()==='PUT'&&r.url().endsWith(root+'/draft'))writes++})
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const area=page.locator('.canvas-scroll'),size=page.locator('.canvas-strip-size'),zoom=page.locator('.zoom-readout')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await expect(size).toHaveText('1920 × 1080')
 const box=(await area.boundingBox())!
 const cx=box.x+box.width/2,cy=box.y+box.height/2
 await page.mouse.move(cx,cy)
 const initial=await zoom.inputValue()
 await page.mouse.wheel(0,120)
 await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
 expect(await zoom.inputValue()).toBe(initial)
 const anchor=async()=>{
  const r=(await page.locator('.canvas-sizer').boundingBox())!
  const scale=Number(await zoom.inputValue())/100
  const [w,h]=(await size.innerText()).split(' × ').map(Number)
  return [(cx-r.x)/scale-(w-1920)/2,(cy-r.y)/scale-(h-1080)/2]
 }
 const before=await anchor()
 await page.keyboard.down('Control')
 try{
  for(let i=0;i<36&&!(await size.innerText()).includes('4000');i++){
   const last=await zoom.inputValue()
   await page.mouse.wheel(0,120)
   await expect(zoom).not.toHaveValue(last)
   await expect.poll(async()=>Math.abs(Number(await zoom.inputValue())-Number(last)/1.25**0.2)).toBeLessThan(0.02)
  }
 }finally{await page.keyboard.up('Control')}
 await expect(size).toHaveText('4000 × 4000')
 const after=await anchor()
 for(let i=0;i<2;i++)expect(Math.abs(after[i]-before[i])).toBeLessThan(10)
 const priorScroll=await area.evaluate(el=>el.scrollTop)
 const expandedZoom=await zoom.inputValue()
 await page.mouse.wheel(0,120)
 await expect.poll(()=>area.evaluate(el=>el.scrollTop)).toBeGreaterThan(priorScroll)
 expect(await zoom.inputValue()).toBe(expandedZoom)
 await area.evaluate(el=>el.scrollTo(el.scrollWidth,el.scrollHeight))
 await expect(page.locator('.ruler-h')).toContainText('2500')
 await expect(page.locator('.ruler-v')).toContainText('2000')
 expect(writes).toBe(0)
 expect((await api(root+'/draft')).scene.canvas.width).toBe(1920)
 await api(root+'/publish','POST',{expectedVersion:s.version+1,confirmWarnings:true})
 await page.locator('.editor-tools').getByRole('button',{name:'矩形',exact:true}).click()
 await page.mouse.click(box.x+box.width-95,box.y+box.height-95)
 await expect(page.locator('.object-row')).toHaveCount(2)
 await expect(size).toHaveText('4000 × 4000')
 await page.locator('.editor-tools').getByRole('button',{name:'撤销',exact:true}).click()
 await expect(page.locator('.object-row')).toHaveCount(1)
 await area.focus()
 await page.keyboard.press('f')
 await expect(size).toHaveText('1920 × 1080')
 await page.goto(rt.baseURL+'/view/'+s.slug)
 const published=page.locator('.scene-viewport .canvas')
 await expect(published).toHaveCSS('width','1920px')
 await expect(published).toHaveCSS('height','1080px')
})


test('drag across the origin, reopen, and fit both quadrants on the published page',async({page})=>{
 const {rt,api}=setup()
 const s=await api('/screens','POST',{name:'Signed workspace',slug:'signed-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const objects=['moving','fixed'].map((id,i)=>({id,type:'rect',z:i,layerId:'main',
  transform:[1,0,0,1,30+i*180,30+i*120],geometry:{width:80,height:60},
  style:{fill:i?'#123456':'#246586'},bindings:[],actions:[]}))
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:320,height:240},layers:[{id:'main',visible:true}],assets:[],objects}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const area=page.locator('.canvas-scroll')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const box=(await area.boundingBox())!
 const cx=box.x+box.width/2,cy=box.y+box.height/2
 await page.mouse.move(cx,cy)
 await page.keyboard.down('Control')
 await page.mouse.wheel(0,120)
 await page.keyboard.up('Control')
 await expect(page.locator('.ruler-h')).toContainText('-100')
 await expect(page.locator('.ruler-v')).toContainText('-100')
 const scale=Number(await page.locator('.zoom-readout').inputValue())/100
 await page.mouse.move(cx-90*scale,cy-60*scale)
 await page.mouse.down()
 await page.mouse.move(cx-300*scale,cy-235*scale,{steps:15})
 await page.mouse.up()
 const input=page.locator('[data-editor-key="moving:x"]')
 await expect(input).toBeVisible()
 await expect.poll(async()=>Number(await input.inputValue())).toBeLessThan(-100)
 await page.getByRole('button',{name:'保存草稿',exact:true}).first().click()
 await expect(page.locator('.editor-state')).toContainText('有草稿')
 const saved=(await api(root+'/draft')).scene
 expect(saved.objects[1].transform).toEqual(objects[1].transform)
 const [,,,,x,y]=saved.objects[0].transform
 expect(y).toBeLessThan(-90)
 await page.reload()
 await expect(page.locator('.ruler-h')).toContainText('-100')
 await api(root+'/publish','POST',{expectedVersion:s.version+2,confirmWarnings:true})
 await page.goto(rt.baseURL+'/view/'+s.slug)
 const host=page.locator('.scene-viewport .canvas')
 await expect(host.locator('canvas').first()).toBeVisible()
 for(const [width,height] of [[1440,900],[390,844]]){
  await page.setViewportSize({width,height})
  const fit=Math.min(width/(290-x),height/(210-y))
  await expect.poll(async()=>Math.abs((await host.boundingBox())!.width-(290-x)*fit)).toBeLessThan(1.1)
  const r=(await host.boundingBox())!
  expect(Math.abs(r.x+r.width/2-width/2)).toBeLessThan(1)
  expect(Math.abs(r.y+r.height/2-height/2)).toBeLessThan(1)
  await expect.poll(()=>host.locator('canvas').first().evaluate((c:HTMLCanvasElement)=>{
   const ctx=c.getContext('2d')!
   return [[10,10],[c.width-10,c.height-10]].map(([x,y])=>[...ctx.getImageData(x,y,1,1).data])
  })).toEqual([[36,101,134,255],[18,52,86,255]])
 }
})

test('a distant negative backplate and a small positive diagram share one fitted view',async({page})=>{
 const {rt,api}=setup()
 const s=await api('/screens','POST',{name:'Distant plate',slug:'distant-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const objects=[[-29000,-17500,27500,17500],[0,0,1920,1080]].map(([x,y,width,height],i)=>({
  id:'shape-'+i,type:'rect',layerId:'main',z:i,transform:[1,0,0,1,x,y],geometry:{width,height},
  style:{fill:i?'#246586':'#333333'},bindings:[],actions:[]}))
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:1920,height:1080},layers:[{id:'main',visible:true}],objects,assets:[]}})
 await api(root+'/publish','POST',{expectedVersion:s.version+1,confirmWarnings:true})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await expect(page.locator('.ruler-h')).toContainText('-25000')
 await expect(page.locator('.ruler-v')).toContainText('-15000')
 const area=(await page.locator('.canvas-sizer').boundingBox())!
 await page.mouse.click(area.x+area.width/3,area.y+area.height/3)
 await expect(page.locator('[data-editor-key="shape-0:x"]')).toHaveValue('-29000')
 await page.goto(rt.baseURL+'/view/'+s.slug)
 const canvas=page.locator('.scene-viewport canvas').first()
 await expect(canvas).toBeVisible()
 await expect.poll(()=>canvas.evaluate((c:HTMLCanvasElement)=>{
  const ctx=c.getContext('2d')!
  return [[10,10],[c.width-10,c.height-10]].map(([x,y])=>[...ctx.getImageData(x,y,1,1).data])
 })).toEqual([[51,51,51,255],[36,101,134,255]])
 const r=(await canvas.boundingBox())!
 expect(r.width).toBe(1440)
 expect(Math.abs(r.height-1440*18580/30920)).toBeLessThan(1)
})

test('moving beyond the original page keeps the whole shape painted before and after drop',async({page})=>{
 const {rt,api}=setup()
 const s=await api('/screens','POST',{name:'跨边界拖动',slug:'margin-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const object={id:'move',type:'rect',layerId:'main',z:0,transform:[1,0,0,1,60,60],
  geometry:{width:120,height:80},style:{fill:'#246586'},bindings:[],actions:[]}
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:240,height:200},layers:[{id:'main',visible:true}],objects:[object],assets:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const canvas=page.locator('.editor-center canvas').first()
 await expect(canvas).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.locator('.zoom-readout').selectOption('100')
 const r=(await page.locator('.canvas-sizer').boundingBox())!
 const painted=(x:number,y:number)=>canvas.evaluate((c:HTMLCanvasElement,{x,y})=>{
  const b=c.getBoundingClientRect()
  return [[8,8],[112,8],[8,72],[112,72]].map(([dx,dy])=>
   Array.from(c.getContext('2d')!.getImageData((x+dx-b.x)*c.width/b.width,(y+dy-b.y)*c.height/b.height,1,1).data))
 },{x,y})
 let x=r.x+60,y=r.y+60
 const colors=Array(4).fill([36,101,134,255])
 await expect.poll(()=>painted(x,y)).toEqual(colors)
 for(const [a,b] of [[-50,-50],[170,160]]){
  await page.mouse.move(x+32,y+25)
  await page.mouse.down()
  x=r.x+a;y=r.y+b
  await page.mouse.move(x+32,y+25,{steps:12})
  await expect.poll(()=>painted(x,y)).toEqual(colors)
  await page.mouse.up()
  await expect(page.locator('[data-editor-key="move:x"]')).toHaveValue(String(a))
  await expect.poll(()=>painted(x,y)).toEqual(colors)
 }
})
