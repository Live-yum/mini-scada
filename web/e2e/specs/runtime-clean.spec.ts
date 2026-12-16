import {expect,test,type Page,type WebSocketRoute} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

type Published={id:string;slug:string;version:string;token:string;tokenId:string}
const drawings:Record<string,Published>={}
let pointId='',connectionId=''

async function api(path:string,body?:unknown,method?:string){
 const rt=loadRuntime()
 const response=await fetch(rt.baseURL+'/api/v1'+path,{method:method??(body===undefined?'GET':'POST'),headers:{Origin:rt.baseURL,Cookie:`session=${rt.session}`,'Content-Type':'application/json','X-CSRF-Token':rt.csrf},body:body===undefined?undefined:JSON.stringify(body)})
 const payload=await response.json()
 expect(response.ok,`${path}: ${response.status} ${JSON.stringify(payload)}`).toBe(true)
 return payload.data
}
async function publish(name:string,canvas:Record<string,unknown>,objects:unknown[]):Promise<Published>{
 const slug='clean-runtime-'+name+'-'+Date.now().toString(36)
 const created=await api('/screens',{name:'纯净运行验收 '+slug,slug,mode:'editable'})
 const draft=await api(`/screens/${created.id}/draft`,{expectedVersion:created.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:800,height:600,background:'#ffffff',...canvas},layers:[{id:'main'}],assets:[],objects}},'PUT')
 await api(`/screens/${created.id}/publish`,{expectedVersion:created.version+1,confirmWarnings:true})
 const token=await api(`/screens/${created.id}/tokens`,{expiresInHours:1})
 return {id:created.id,slug,version:draft.versionId,token:token.token,tokenId:token.id}
}
function shape(id:string,type:string,x:number,y:number,width:number,height:number,extra:Record<string,unknown>={}){
 return {id,type,layerId:'main',transform:[1,0,0,1,x,y],geometry:{width,height},style:{fill:'#1264b5'},bindings:[],actions:[],...extra}
}
async function open(page:Page,drawing:Published){
 await page.goto(`${loadRuntime().baseURL}/view/${drawing.slug}#token=${drawing.token}`)
 await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
 await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas').first()).toBeVisible()
 await expect(page.locator('.runtime-notices')).toHaveCount(0)
 await expect(page.locator('.runtime-shortcuts')).toHaveCount(0)
 const touchVisible=await page.evaluate(()=>matchMedia('(pointer:coarse),(hover:none)').matches)
 const controls=page.locator('.view-controls')
 const toggle=controls.getByRole('button',{name:'视图工具',exact:true})
 await expect(controls).toHaveCSS('opacity',touchVisible?'1':'0')
 await expect(controls).toHaveCSS('pointer-events','none')
 await expect(toggle).toHaveCSS('pointer-events',touchVisible?'auto':'none')
 await expect(toggle).toHaveAttribute('aria-expanded','false')
 await expect(controls.getByRole('button')).toHaveCount(1)
}
async function rejectToken(page:Page,drawing:Published){
 const exchange=page.waitForResponse(response=>response.url().endsWith(`/api/v1/runtime/${drawing.slug}/exchange`)&&response.request().method()==='POST')
 await page.goto(`${loadRuntime().baseURL}/view/${drawing.slug}#token=${'0'.repeat(64)}`)
 expect((await exchange).status()).toBe(401)
 await expect(page.locator('.error')).toBeVisible()
 await expect(page.locator('.canvas')).toHaveCount(0)
}
async function pure(page:Page){
 // Count DOM nodes; display:none would fail these assertions.
 await expect(page.locator('.runtime header,.runtime footer,.viewer-tools,.scene-note,.runtime>.status,.app-shell')).toHaveCount(0)
 const body=await page.locator('body').innerText()
 expect(body).not.toMatch(/Mini SCADA|只读运行画面|管理控制台|发布版本|触屏：|技术说明/)
 const bounds=await page.locator('.scene-viewport').boundingBox()
 const viewport=page.viewportSize()!
 expect(bounds).toEqual({x:0,y:0,width:viewport.width,height:viewport.height})
}
async function touchDrag(page:Page){
 // Synthetic touch events exercise the production touch handler in the real
 // browser; geometry, scroll state and the later pointer hit remain real DOM.
 await page.locator('.viewer').evaluate(target=>{
  const touch=(x:number,y:number)=>new Touch({identifier:1,target,clientX:x,clientY:y})
  const start=touch(300,700),end=touch(100,650)
  for(const [type,touches,changedTouches] of [
   ['touchstart',[start],[start]],['touchmove',[end],[end]],['touchend',[],[end]],
  ] as const)target.dispatchEvent(new TouchEvent(type,{bubbles:true,cancelable:true,touches:[...touches],targetTouches:[...touches],changedTouches:[...changedTouches]}))
 })
}
test.beforeAll(async()=>{
 const target=await publish('target',{fit:'contain',align:'center'},[shape('target-title','text',20,20,600,60,{geometry:{width:600,height:60,text:'目标图纸'},style:{fill:'#123456',fontSize:32}})])
 drawings.target=target
 const items=[shape('designer-title','text',20,20,700,60,{geometry:{width:700,height:60,text:'设计者配置的标题'},style:{fill:'#123456',fontSize:32}}),shape('navigation','rect',100,200,160,100,{actions:[{type:'navigate',trigger:'click',targetScreenId:target.id}]}),shape('edge','rect',700,500,80,80,{style:{fill:'#ff0000'}})]
 drawings.defaults=await publish('defaults',{width:50000,height:50000},items)
 // These fixtures use a full-size backplate to test deliberate scroll and clip layouts.
 items.unshift(shape('backplate','rect',0,0,800,600,{style:{fill:'#ffffff'}}))
 drawings.native=await publish('native',{fit:'none',align:'top-left',overflow:'auto'},items)
 drawings.contain=await publish('contain',{fit:'contain',align:'center',overflow:'auto'},items)
 drawings.cover=await publish('cover',{fit:'cover',align:'center',overflow:'hidden'},[...items,shape('cover-navigation','rect',350,230,100,100,{actions:[{type:'navigate',trigger:'click',targetScreenId:target.id}]})])
 drawings.width=await publish('width',{fit:'width',align:'center',overflow:'auto'},items)
 const fixtureId=Date.now().toString(36)
 const connection=await api('/connections',{name:'clean-runtime-simulator-'+fixtureId,protocol:'simulator',options:{}})
 connectionId=connection.id
 const point=await api('/points',{connectionId,code:'CLEAN.RUNTIME.VALUE.'+fixtureId,name:'隔离常量',type:'float64',unit:'kPa',scanMs:250,historyMode:'off',historyMs:1000,source:{kind:'constant',value:42}})
 pointId=point.id
 await api(`/connections/${connectionId}/start`,{})
 drawings.live=await publish('live',{fit:'contain',align:'center'},[shape('value','text',100,200,200,100,{geometry:{width:200,height:100,text:'—'},style:{fill:'#123456',fontSize:40},bindings:[{property:'text',op:'identity',pointIds:[pointId]}],actions:[{type:'popup',trigger:'click',pointId}]})])
})
test.afterAll(async()=>{if(connectionId)await api(`/connections/${connectionId}/stop`,{})})

for(const viewport of [{width:1920,height:1080},{width:1366,height:768},{width:768,height:1024},{width:390,height:844}]){
 test(`pure default fitted canvas at ${viewport.width}x${viewport.height}`,async({page},info)=>{
  await page.setViewportSize(viewport)
  await open(page,drawings.defaults);await pure(page)
  await expect(page.locator('.runtime-scene')).toHaveAttribute('data-fit','contain')
  expect(await page.locator('.scene-viewport').evaluate(s=>[s.scrollWidth,s.scrollHeight])).toEqual([viewport.width,viewport.height])
  const scale=Math.min(viewport.width/760,viewport.height/560)
  const bounds=await page.getByRole('img',{name:'组态画面'}).boundingBox()
  expect(bounds!.width).toBeCloseTo(Math.ceil(760*scale-1e-7),0)
  expect(bounds!.height).toBeCloseTo(Math.ceil(560*scale-1e-7),0)
  expect(bounds!.x).toBeCloseTo((viewport.width-760*scale)/2,0)
  expect(bounds!.y).toBeCloseTo((viewport.height-560*scale)/2,0)
  const pixel=()=>page.locator('.canvas canvas').first().evaluate((canvas:HTMLCanvasElement,{scale})=>Array.from(canvas.getContext('2d')!.getImageData(Math.round(160*scale),Math.round(230*scale),1,1).data),{scale})
  await expect.poll(pixel).toEqual([18,100,181,255])
  await page.screenshot({path:info.outputPath(`pure-${viewport.width}x${viewport.height}.png`)})
  await page.reload();await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live');await pure(page)
  expect(page.url()).not.toContain('#token=')
 })
}

test('native scrolling, cover clipping and width fitting honor separate drawing settings',async({page})=>{
 await page.setViewportSize({width:390,height:844});await open(page,drawings.native);await pure(page)
 const native=await page.getByRole('img',{name:'组态画面'}).boundingBox()
 expect(native).toEqual({x:0,y:0,width:800,height:600})
 const scroll=page.locator('.scene-viewport')
 await touchDrag(page)
 expect(await scroll.evaluate(node=>node.scrollLeft)).toBeGreaterThan(0)
 await open(page,drawings.target)
 await open(page,drawings.cover)
 const clip=await page.getByRole('img',{name:'组态画面'}).boundingBox()
 expect(clip!.height).toBe(844);expect(clip!.x).toBeLessThan(0)
 expect(await page.locator('.scene-viewport').evaluate(node=>getComputedStyle(node).overflow)).toBe('hidden')
 const clippedScroll=()=>page.locator('.scene-viewport').evaluate(node=>({left:node.scrollLeft,top:node.scrollTop}))
 expect(await clippedScroll()).toEqual({left:0,top:0})
 await touchDrag(page)
 expect(await clippedScroll()).toEqual({left:0,top:0})
 expect(await page.getByRole('img',{name:'组态画面'}).boundingBox()).toEqual(clip)
 // The centered button remains hit at its original scene coordinate after drag.
 const scale=844/600
 await page.mouse.click(clip!.x+400*scale,clip!.y+280*scale)
 await expect(page).toHaveURL(new RegExp(`/view/${drawings.target.slug}\\?version=`))
 await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
 await page.setViewportSize({width:1366,height:768});await open(page,drawings.width)
 const width=await page.getByRole('img',{name:'组态画面'}).boundingBox()
 expect(width!.width).toBeLessThanOrEqual(1366);expect(width!.height).toBeGreaterThan(768)
 await page.locator('.scene-viewport').evaluate(node=>{node.scrollTop=250})
 expect(await page.locator('.scene-viewport').evaluate(node=>node.scrollTop)).toBeGreaterThan(0)
})

test('pointer hits survive centering, window changes, wheel zoom and native scrolling',async({page})=>{
 // Authorize each destination independently; source tokens never gain target access.
 await open(page,drawings.target)
 for(const [drawing,size,scroll] of [
  [drawings.contain,{width:1366,height:768},0],
  [drawings.contain,{width:768,height:1024},0],
  [drawings.native,{width:390,height:500},70],
 ] as const){
  await open(page,drawing)
  await page.setViewportSize(size)
  if(scroll)await page.locator('.scene-viewport').evaluate((node,value)=>{node.scrollLeft=value;node.scrollTop=100},scroll)
  const host=page.getByRole('img',{name:'组态画面'})
  const expectedWidth=drawing===drawings.native?800:Math.ceil(800*Math.min(size.width/800,size.height/600)-1e-7)
  await expect.poll(async()=>Math.round((await host.boundingBox())!.width)).toBe(expectedWidth)
  const rect=await host.boundingBox(),scale=rect!.width/800
  await page.mouse.click(rect!.x+180*scale,rect!.y+250*scale)
  await expect(page).toHaveURL(new RegExp(`/view/${drawings.target.slug}\\?version=`))
  await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
 }
 await open(page,drawings.contain)
 await page.mouse.move(200,250);await page.keyboard.down('Control');await page.mouse.wheel(0,-100);await page.keyboard.up('Control')
 await expect(page.locator('.runtime-scene')).toHaveAttribute('data-zoom','1.045639553')
 await expect.poll(async()=>Math.round((await page.getByRole('img',{name:'组态画面'}).boundingBox())!.width)).toBe(Math.ceil(390*1.25**0.2))
 const rect=await page.getByRole('img',{name:'组态画面'}).boundingBox(),scale=rect!.width/800
 await page.mouse.click(rect!.x+180*scale,rect!.y+250*scale)
 await expect(page).toHaveURL(new RegExp(`/view/${drawings.target.slug}\\?version=`))
})

test('live canvas exposes offline quality, closes stale popups and recovers cleanly',async({page,context})=>{
 await open(page,drawings.live);await pure(page)
 const rect=await page.getByRole('img',{name:'组态画面'}).boundingBox(),scale=rect!.width/800
 // Leafer text uses the painted line bounds, not its entire geometry box.
 await page.mouse.click(rect!.x+40*scale,rect!.y+80*scale)
 const popup=page.getByRole('region',{name:'图元测点弹窗'})
 await expect(popup).toContainText('42');await expect(popup).toContainText('正常')
 const qualityBadge=popup.locator('.quality-badge')
 await expect(qualityBadge).toHaveAttribute('data-tone','normal')
 const normalInk=await qualityBadge.evaluate(el=>getComputedStyle(el).color)
 // A stopped isolated simulator must invalidate its last good value on the
 // actual stream and in the open popup, then recover on a fresh sample.
 await api(`/connections/${connectionId}/stop`,{})
 await expect(popup.locator('dd').nth(4)).toHaveText('—')
 await expect(popup.locator('dd').nth(5)).not.toHaveText('正常')
 await expect(qualityBadge).not.toHaveAttribute('data-tone','normal')
 expect(await qualityBadge.evaluate(el=>getComputedStyle(el).color)).not.toBe(normalInk)
 await expect(page.locator('.runtime-notices')).toContainText(/测点|品质/)
 await api(`/connections/${connectionId}/start`,{})
 await expect(popup.locator('dd').nth(4)).toHaveText('42')
 await expect(popup.locator('dd').nth(5)).toHaveText('正常')
 await expect(page.locator('.runtime-notices')).toHaveCount(0)
 await context.setOffline(true)
 await expect(page.locator('.runtime-notices')).toContainText(/网络已断开|连接中断/)
 await expect(page.locator('.runtime-notices .runtime-notice[data-tone="unavailable"]').first()).toBeVisible()
 expect(await page.locator('.runtime-notices .runtime-notice[data-tone="unavailable"]').first().evaluate(el=>getComputedStyle(el).color)).not.toBe(normalInk)
 await expect(popup).toHaveCount(0)
 await context.setOffline(false)
 await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
 await expect(page.locator('.runtime-notices')).toHaveCount(0)
 await pure(page)
})

test('a duplicate runtime snapshot cannot replace a good value and a fresh socket recovers',async({page})=>{
 const drawing=drawings.live
 const socketPattern='**/api/v1/runtime/'+drawing.slug
 const sockets:WebSocketRoute[]=[]
 const frame=(value:number,id:string)=>JSON.stringify({op:'snapshot',streamId:id,version:drawing.version,seq:1,watermark:Date.now(),
  samples:[{pointId,value,type:'float64',quality:'good',receivedTime:new Date().toISOString()}]})
 await page.routeWebSocket(socketPattern+'/stream?*',ws=>{
  sockets.push(ws)
  if(sockets.length===1)ws.send(frame(42,'first-frame-test-stream'))
 })
 await open(page,drawing)
 const runtime=page.locator('.runtime')
 const popup=page.getByRole('region',{name:'图元测点弹窗'})
 const clickReadout=async()=>{
  const rect=await page.getByRole('img',{name:'组态画面'}).boundingBox()
  const scale=rect!.width/800
  await page.mouse.click(rect!.x+40*scale,rect!.y+80*scale)
 }
 await clickReadout()
 await expect(popup.locator('dd').nth(4)).toHaveText('42')
 // Keep HTTP fallback from obscuring the rejection or fresh-stream recovery.
 await page.route(socketPattern+'/values?*',route=>route.fulfill({status:503,body:'temporarily unavailable'}))
 sockets[0].send(frame(987654,'first-frame-test-stream'))
 await expect(runtime).not.toHaveAttribute('data-connection','live',{timeout:5000})
 await expect(popup).toHaveCount(0)
 await expect.poll(()=>sockets.length,{timeout:8000}).toBeGreaterThanOrEqual(2)
 sockets[1].send(frame(57,'fresh-frame-test-stream'))
 await expect(runtime).toHaveAttribute('data-connection','live')
 await clickReadout()
 await expect(popup.locator('dd').nth(4)).toHaveText('57')
 await expect(popup.locator('dd').nth(5)).toHaveText('正常')
})

test('direct access, invalid tokens and revocation never leave the scene visible',async({page,browser})=>{
 const rt=loadRuntime(),drawing=drawings.native
 await page.goto(`${rt.baseURL}/view/${drawing.slug}`)
 await expect(page.locator('.login')).toBeVisible();await expect(page.locator('.canvas')).toHaveCount(0)
 await rejectToken(page,drawing)
 const fresh=await api(`/screens/${drawing.id}/tokens`,{expiresInHours:1})
 await open(page,{...drawing,token:fresh.token})
 // A new token pasted into the same running URL must be processed even when
 // the browser treats it as same-document fragment navigation.
 await rejectToken(page,drawing)
 await open(page,{...drawing,token:fresh.token})
 await api(`/screens/${drawing.id}/tokens/${fresh.id}`,undefined,'DELETE')
 await expect(page.locator('.login')).toBeVisible();await expect(page.locator('.canvas')).toHaveCount(0)
 await page.reload();await expect(page.locator('.canvas')).toHaveCount(0);await expect(page.locator('.login')).toBeVisible()
 const separate=await browser.newContext(),target=await separate.newPage()
 try{
  await open(target,drawings.contain)
  const canvas=await target.getByRole('img',{name:'组态画面'}).boundingBox(),scale=canvas!.width/800
  await target.mouse.click(canvas!.x+180*scale,canvas!.y+250*scale)
  await expect(target).toHaveURL(new RegExp(`/view/${drawings.target.slug}\\?version=`))
  await expect(target.locator('.login')).toBeVisible();await expect(target.locator('.canvas')).toHaveCount(0)
 }finally{await separate.close()}
})

test('鼠标长按平移、触控板滚动、双指缩放、复位和全屏保留画布',async({page})=>{
 await open(page,drawings.contain)
 const surface=page.locator('.scene-viewport'),canvas=surface.locator('canvas').first()
 const original=await canvas.elementHandle()
 const view=page.locator('.runtime-scene')
 const toggle=page.getByRole('button',{name:'视图工具',exact:true})
 const controls=page.getByRole('group',{name:'运行视图控制'})
 await expect(toggle).toHaveAttribute('aria-expanded','false')
 await expect(controls).toBeHidden()
 const toggleBox=(await toggle.boundingBox())!
 await page.mouse.move(toggleBox.x+5,toggleBox.y+5)
 await expect(page.locator('.view-controls')).toHaveCSS('opacity','1')
 await toggle.click()
 await expect(controls).toBeVisible()
 const before=await canvas.boundingBox()
 await page.mouse.move(700,420)
 await page.mouse.down()
 await page.waitForTimeout(350)
 await page.mouse.move(790,460,{steps:6})
 await page.mouse.up()
 await expect.poll(async()=>Math.round((await canvas.boundingBox())!.x-before!.x)).toBe(90)
 // Keep the panned drawing anchored through the transition to overflow.
 const moved=(await canvas.boundingBox())!
 await page.mouse.move(1140,480)
 await page.keyboard.down('Control')
 for(let i=0;i<5;i++)await page.mouse.wheel(0,-100)
 await page.keyboard.up('Control')
 await expect(view).toHaveAttribute('data-zoom','1.25')
 await expect.poll(async()=>{
  const enlarged=(await canvas.boundingBox())!
  if(enlarged.width<=moved.width)return Infinity
  return Math.max(Math.abs(enlarged.x+(1140-moved.x)*enlarged.width/moved.width-1140),
   Math.abs(enlarged.y+(480-moved.y)*enlarged.height/moved.height-480))
 }).toBeLessThan(1.5)
 await page.keyboard.down('Control')
 for(let i=0;i<5;i++)await page.mouse.wheel(0,100)
 await page.keyboard.up('Control')
 // Chromium may expose transformed corners as float32 coordinates (e.g.
 // x=210.000015 instead of 210). Require the original zoom and all four
 // edges within 1/4096 CSS px, far below even one raster pixel.
 await expect.poll(async()=>Number(await view.getAttribute('data-zoom'))).toBeCloseTo(1,9)
 await expect.poll(async()=>{
  const home=(await canvas.boundingBox())!
  return Math.max(Math.abs(home.x-moved.x),Math.abs(home.y-moved.y),
   Math.abs(home.x+home.width-(moved.x+moved.width)),
   Math.abs(home.y+home.height-(moved.y+moved.height)))
 }).toBeLessThan(1/4096)
 await controls.getByText('适配').click()
 await expect.poll(async()=>Math.round((await canvas.boundingBox())!.x)).toBe(Math.round(before!.x))
 await page.mouse.move(540,350)
 await page.keyboard.down('Control')
 for(let i=0;i<5;i++)await page.mouse.wheel(0,-100)
 await page.keyboard.up('Control')
 await expect(view).toHaveAttribute('data-zoom','1.25')
 await expect.poll(()=>surface.evaluate(el=>el.scrollTop)).toBeGreaterThan(0)
 await page.mouse.wheel(0,100)
 await expect.poll(async()=>Number(await view.getAttribute('data-zoom'))).toBeCloseTo(1.25**0.8,6)
 await page.mouse.wheel(0,-100)
 await expect(view).toHaveAttribute('data-zoom','1.25')
 await page.locator('.viewer').evaluate(target=>{
  for(const [type,xs] of [['touchstart',[380,580]],['touchmove',[330,630]],['touchend',[]]] as const){
   const touches=xs.map((clientX,i)=>new Touch({identifier:i+1,target,clientX,clientY:360}))
   target.dispatchEvent(new TouchEvent(type,{bubbles:true,cancelable:true,touches,targetTouches:touches,changedTouches:touches}))
  }
 })
 await expect(view).toHaveAttribute('data-zoom','1.875')
 await controls.getByText('适配').click()
 await expect(view).toHaveAttribute('data-zoom','1')
 await controls.getByText('全屏',{exact:true}).click()
 await expect.poll(()=>page.evaluate(()=>!!document.fullscreenElement)).toBe(true)
 await controls.getByRole('button',{name:'放大',exact:true}).click()
 await expect(view).toHaveAttribute('data-zoom','1.25')
 await controls.getByText('退出全屏',{exact:true}).click()
 await expect.poll(()=>page.evaluate(()=>!!document.fullscreenElement)).toBe(false)
 await expect(view).toHaveAttribute('data-zoom','1')
 await page.keyboard.press('Escape')
 await expect(toggle).toBeFocused()
 await expect(controls).toBeHidden()
 expect(await canvas.evaluate((node,original)=>node===original,original)).toBe(true)
})

test.describe('高分屏触控',()=>{
 test.use({hasTouch:true,deviceScaleFactor:2,viewport:{width:800,height:600}})
 test('浏览器触摸输入、触控板横移及拖动后点击使用同一坐标系',async({page})=>{
  await open(page,drawings.target)
  await open(page,drawings.native)
  const surface=page.locator('.scene-viewport')
  const canvas=surface.locator('canvas').first()
  const original=await canvas.elementHandle()
  const client=await page.context().newCDPSession(page)
  const touch=(type:'touchStart'|'touchMove'|'touchEnd',xs:number[])=>client.send('Input.dispatchTouchEvent',{
    type,touchPoints:xs.map((x,id)=>({x,y:300,id,radiusX:3,radiusY:3})),
  })
  await touch('touchStart',[300,500])
  await touch('touchMove',[250,550])
  await touch('touchEnd',[])
  await expect.poll(()=>canvas.evaluate((c:HTMLCanvasElement)=>[c.clientWidth,c.width,c.height])).toEqual([1200,2400,1800])
  const previous=await surface.evaluate(el=>el.scrollLeft)
  await touch('touchStart',[600])
  await touch('touchMove',[535])
  await touch('touchEnd',[])
  await expect.poll(()=>surface.evaluate(el=>el.scrollLeft)).toBeGreaterThan(previous)
  const after=await surface.evaluate(el=>el.scrollLeft)
  await page.mouse.move(420,310)
  await page.mouse.wheel(-50,0)
  await expect.poll(()=>surface.evaluate(el=>el.scrollLeft)).toBeLessThan(after)
  const tools=page.getByRole('button',{name:'视图工具',exact:true})
  const toolsBox=await tools.boundingBox()
  await page.touchscreen.tap(toolsBox!.x-20,toolsBox!.y)
  await tools.tap()
  await page.getByRole('button',{name:'恢复发布视图'}).click()
  await expect.poll(()=>canvas.evaluate((c:HTMLCanvasElement)=>c.width)).toBe(1600)
  await page.mouse.move(170,245)
  await page.mouse.down()
  await page.mouse.move(275,315,{steps:6})
  await page.mouse.up()
  await expect(page).toHaveURL(new RegExp('/view/'+drawings.native.slug))
  expect(await canvas.evaluate((node,original)=>node===original,original)).toBe(true)
  // Click a point inside the translated button but outside its old bounds.
  const box=await canvas.boundingBox()
  expect(box!.x).toBeGreaterThan(95)
  await page.mouse.click(box!.x+205,box!.y+250)
  await expect(page).toHaveURL(new RegExp('/view/'+drawings.target.slug+'\\?version='))
 })
})

test('模拟数值经草稿绑定和发布驱动管道正反方向，断开后停止', async ({ page }) => {
 const rt=loadRuntime()
 await page.addInitScript(() => {
  const probe={dashed:[] as number[], solid:0}
  Reflect.set(globalThis,'__pipeFlowProbe',probe)
  const stroke=CanvasRenderingContext2D.prototype.stroke
  CanvasRenderingContext2D.prototype.stroke=function(...args:unknown[]){
   if(this.strokeStyle==='#1463be'){
    const pattern=this.getLineDash()
    if(!pattern.length) probe.solid++
    if(pattern[0]===8 && pattern[1]===4){
     const offset=this.lineDashOffset
     if(probe.dashed.at(-1)!==offset && probe.dashed.length<500) probe.dashed.push(offset)
    }
   }
   return Reflect.apply(stroke,this,args)
  }
 })
 const seed='signed-'+Date.now().toString(36)
 const conn=await api('/connections',{name:seed,protocol:'simulator'})
 const create=async (ending:string,value:number)=>{
  const p=await api('/points',{connectionId:conn.id,name:ending,code:seed+'-'+ending,type:'float64',scanMs:100,historyMode:'off',source:{kind:'constant',value}})
  const slug='pipe-'+seed+'-'+ending
  const screen=await api('/screens',{name:ending,slug,mode:'editable'})
  await api('/screens/'+screen.id+'/draft',{
    expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:640,height:480,background:'#ffffff'},layers:[{id:'main'}],assets:[],
    objects:[shape('pipe','polyline',80,120,420,40,{geometry:{width:420,height:40,points:[{x:0,y:0},{x:350,y:0},{x:350,y:40},{x:420,y:40}]},style:{stroke:'#1463be',strokeWidth:4}})]},
  },'PUT')
  const result=await api('/screens/'+screen.id+'/bindings',{expectedVersion:screen.version+1,objectId:'pipe',property:'flow',pointId:p.id,op:'signedFlow'})
  await api('/screens/'+screen.id+'/publish',{expectedVersion:result.screenVersion,confirmWarnings:true})
  const token=await api('/screens/'+screen.id+'/tokens',{expiresInHours:1})
  return {slug,id:screen.id,version:result.versionId,token:token.token,tokenId:token.id}
 }
 const forward=await create('forward',3),reverse=await create('reverse',-3)
 await api('/connections/'+conn.id+'/start',undefined,'POST')
 const getProbe=()=>page.evaluate(()=>Reflect.get(globalThis,'__pipeFlowProbe') as {dashed:number[];solid:number})
 for(const [drawing,step] of [[forward,8],[reverse,4]] as const){
  await open(page,drawing)
  await expect.poll(async()=>{
   const {dashed}=await getProbe()
   const offsets=dashed.slice(-4)
   return offsets.length===4 && offsets.slice(1).every((n,i)=>((n-offsets[i])%12+12)%12===step)
  },{message:'published canvas advances the dash phase in the required direction'}).toBe(true)
 }
 await page.emulateMedia({reducedMotion:'reduce'})
 await expect.poll(async()=>(await getProbe()).dashed.at(-1)).toBe(0)
 const still=(await getProbe()).dashed.length
 await page.waitForTimeout(370) // More than three 120 ms animation ticks.
 expect((await getProbe()).dashed.length).toBe(still)
 await page.emulateMedia({reducedMotion:'no-preference'})
 await expect.poll(async()=>(await getProbe()).dashed.length).toBeGreaterThan(still+2)
 const count=(await getProbe()).solid
 await api('/connections/'+conn.id+'/stop',undefined,'POST')
 await expect.poll(async()=>(await getProbe()).solid).toBeGreaterThan(count)
 await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas').first()).toBeVisible()
 expect(new URL(page.url()).pathname).toBe(new URL(rt.baseURL+'/view/'+reverse.slug).pathname)
})

if(process.env.MINISCADA_RUNTIME_SWITCH_SMOKE==='1')test('50 published scene switches close each stream on a real offline event',async({page,context})=>{
 test.setTimeout(180_000)
 const rt=loadRuntime()
 await context.addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 const screens=await Promise.all(['a','b'].map((key,i)=>publish('switch-'+key,{width:1900,height:1200,fit:'none',align:'top-left',overflow:'auto'},[
  shape('back','rect',0,0,1900,1200,{style:{fill:'#ffffff'}}),
  shape('marker','rect',10,10,100,100,{style:{fill:i?'#ff0000':'#0000ff'}}),
  shape('live','text',120,50,100,50,{geometry:{width:100,height:50,text:'PV'},style:{fill:'#123456',fontSize:24},bindings:[{property:'text',op:'identity',pointIds:[pointId]}]}),
 ])))
 const errors:string[]=[]
 // An offline transition can sever Playwright's network event stream before
 // it forwards a socket-close notification. Observe the browser's native
 // close event in the current document as well as the network open.
 await page.addInitScript(()=>{
  const counts={created:0,closed:0}
  Object.defineProperty(window,'__sceneSocketCounts',{value:counts})
  const Native=window.WebSocket
  window.WebSocket=class extends Native{
   constructor(url:string|URL,protocols?:string|string[]){
    super(url,protocols)
    if(!new URL(this.url).pathname.endsWith('/stream'))return
    counts.created++
    this.addEventListener('close',()=>{counts.closed++},{once:true})
   }
  }
 })
 const counters=()=>page.evaluate(()=>(window as any).__sceneSocketCounts as {created:number;closed:number})
 const live=async()=>{const {created,closed}=await counters();return created-closed}
 let opened=0,closed=0
 page.on('pageerror',err=>errors.push(err.message))
 page.on('websocket',ws=>{
  if(!new URL(ws.url()).pathname.endsWith('/stream'))return
  opened++
 })
 const cdp=await context.newCDPSession(page)
 await cdp.send('Performance.enable')
 const observations:unknown[]=[]
 for(let round=1;round<=50;round++){
  const screen=screens[(round-1)%2]
  const before=opened
  await page.goto(rt.baseURL+'/view/'+screen.slug,{waitUntil:'domcontentloaded'})
  const view=page.locator('.runtime-scene')
  const raster=page.locator('.viewer .canvas canvas').first()
  const viewport=page.locator('.scene-viewport')
  await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
  await expect(raster).toBeVisible()
  await expect.poll(counters).toEqual({created:1,closed:0})
  expect(opened).toBe(before+1)
  await expect.poll(()=>raster.evaluate((node:HTMLCanvasElement)=>{
   const rect=node.getBoundingClientRect()
   const bytes=node.getContext('2d')!.getImageData(40*node.width/rect.width,40*node.height/rect.height,1,1).data
   return [...bytes]
  })).toEqual(round%2?[0,0,255,255]:[255,0,0,255])
  await page.mouse.move(440,310)
  await page.keyboard.down('Control')
  await page.mouse.wheel(0,-100)
  await page.keyboard.up('Control')
  await expect.poll(async()=>Number(await view.getAttribute('data-zoom'))).toBeGreaterThan(1)
  await viewport.evaluate(el=>{el.scrollLeft=160;el.scrollTop=120})
  await expect.poll(()=>viewport.evaluate(el=>el.scrollTop)).toBeGreaterThan(0)
  // The two synthetic visibility events exercise the application's listeners,
  // not browser/OS scheduling or power throttling of real background tabs.
  await page.evaluate(async()=>{
   const fire=(hidden:boolean)=>{
    Object.defineProperty(document,'hidden',{configurable:true,value:hidden})
    Object.defineProperty(document,'visibilityState',{configurable:true,value:hidden?'hidden':'visible'})
    document.dispatchEvent(new Event('visibilitychange'))
   }
   try{
    fire(true)
    await new Promise<void>(done=>requestAnimationFrame(()=>done()))
    fire(false)
    await new Promise<void>(done=>requestAnimationFrame(()=>requestAnimationFrame(()=>done())))
   }finally{
    Reflect.deleteProperty(document,'hidden')
    Reflect.deleteProperty(document,'visibilityState')
   }
  })
  await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
  await expect(page.locator('.viewer .canvas canvas')).toHaveCount(1)
  expect(await counters()).toEqual({created:1,closed:0})
  expect(opened).toBe(before+1)
  if(round%5===0){
   const sample=async()=>{
    const {metrics}=await cdp.send('Performance.getMetrics')
    return Object.fromEntries(metrics.filter(m=>['JSHeapUsedSize','JSHeapTotalSize','Documents','Nodes','JSEventListeners','Frames'].includes(m.name)).map(m=>[m.name,m.value]))
   }
   const beforeGC=await sample()
   await cdp.send('HeapProfiler.collectGarbage')
   observations.push({round,opened,closed,live:await live(),beforeGC,afterGC:await sample()})
  }
  // CDP does not consistently emit the previous document's WebSocket close
  // on navigation. Require the actual offline handler to close it first,
  // while this document and its connection diagnostics are still observable.
  await context.setOffline(true)
  try{
   await expect(page.locator('.runtime')).toHaveAttribute('data-connection','retrying')
   await expect.poll(counters).toEqual({created:1,closed:1})
   closed++
   await page.goto('about:blank')
  }finally{
   await context.setOffline(false)
  }
 }
 expect(closed).toBe(50)
 expect([opened,closed]).toEqual([50,50])
 expect(errors).toEqual([])
 console.log('runtime-switch '+JSON.stringify({opened,closed,observations}))
 await cdp.detach()
})
