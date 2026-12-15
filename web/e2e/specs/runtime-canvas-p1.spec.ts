import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test.use({deviceScaleFactor:2})

test('runtime zoom preview keeps hit testing aligned, redraws crisp text/lines, and measures 5000-node visibility deltas', async ({ page }) => {
  test.setTimeout(120_000)
  const runtime = loadRuntime()
  const pointId = 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'
  const version = 'f'.repeat(32)
  const sample = (value: boolean) => ({ pointId, value, quality: 'good', type: 'bool', receivedTime: new Date().toISOString() })
  const objects: any[] = [{
    id: 'target', type: 'rect', layerId: 'main', z: 5000,
    transform: [1,0,0,1,100,100], geometry: {width:120,height:80},
    style: {fill:'#2f6fed',stroke:'#123456',strokeWidth:2},
    bindings: [
      {property:'fill',op:'enumColor',pointIds:[pointId],params:{trueColor:'#2f6fed',falseColor:'#1f2937',unknownColor:'#94a3b8'},badPolicy:'placeholder'},
      {property:'visible',op:'bool',pointIds:[pointId],params:{},badPolicy:'placeholder'},
    ],
    actions: [{type:'history',trigger:'click',pointId}],
  }]
  objects.push({
    id:'label',type:'text',layerId:'main',z:5001,transform:[1,0,0,1,400,100],
    geometry:{width:260,height:48,text:'循环泵 PUMP'},style:{fill:'#111111',fontSize:28,fontWeight:'bold'},bindings:[],actions:[],
  })
  objects.push({
    id:'pipe',type:'polyline',layerId:'main',z:5002,transform:[1,0,0,1,400,200],
    geometry:{closed:false,points:[{x:0,y:0},{x:160,y:24}]},style:{stroke:'#123456',strokeWidth:4},bindings:[],actions:[],
  })
  objects.push({id:'backplate',type:'rect',layerId:'main',z:0,transform:[1,0,0,1,0,0],
    geometry:{width:800,height:600},style:{fill:'none'},bindings:[],actions:[]})
  for(let index=0;index<4996;index++){
    objects.push({
      id:'static-'+index,type:'rect',layerId:'main',z:index,
      transform:[1,0,0,1,10+(index%100)*7,300+Math.floor(index/100)*5],
      geometry:{width:4,height:3},style:{fill:'#cbd5e1'},bindings:[],actions:[],
    })
  }
  const scene={schemaVersion:1,mode:'editable',canvas:{width:800,height:600,background:'#ffffff',fit:'none',align:'top-left',overflow:'auto'},layers:[{id:'main'}],assets:[],objects}
  expect(objects).toHaveLength(5000)

  const runtimePattern='**/api/v1/runtime/'+runtime.slug
  let socket:any
  await page.addInitScript(()=>{
    const w=window as any
    w.__canvasFrames=[]
    w.__canvasLongTasks=[]
    let previous=0
    const tick=(time:number)=>{
      if(previous)w.__canvasFrames.push(time-previous)
      previous=time
      requestAnimationFrame(tick)
    }
    requestAnimationFrame(tick)
    try{
      new PerformanceObserver(list=>{for(const entry of list.getEntries())w.__canvasLongTasks.push(entry.duration)}).observe({entryTypes:['longtask']})
    }catch{}
  })
  await page.route(runtimePattern+'/scene',route=>route.fulfill({json:{data:scene},headers:{'X-Scene-Version':version}}))
  await page.route(runtimePattern+'/values?*',route=>route.fulfill({json:{data:{versionId:version,items:[sample(true)]}}}))
  await page.route(runtimePattern+'/history/multi?*',route=>route.fulfill({json:{data:{versionId:version,startMs:0,endMs:3600000,points:[{point:{id:pointId,code:'PUMP.RUN',name:'运行状态',type:'bool',unit:''},samples:[],truncated:false}]}}}))
  await page.routeWebSocket(runtimePattern+'/stream?*',ws=>{
    socket=ws
    ws.onMessage(()=>{})
    ws.send(JSON.stringify({op:'snapshot',streamId:'canvas-p1',version,seq:1,watermark:Date.now(),samples:[sample(true)]}))
  })

  await page.goto(runtime.viewURL,{waitUntil:'networkidle'})
  const canvasHost=page.locator('.viewer .canvas').first()
  const canvas=canvasHost.locator('canvas').first()
  await expect(canvas).toBeVisible()
  await expect.poll(async()=>canvas.evaluate((node:HTMLCanvasElement)=>node.width)).toBeGreaterThan(0)
  const initialCanvas=await canvas.elementHandle()
  const beforeZoom=await canvas.boundingBox()
  expect(beforeZoom).toBeTruthy()

  // Zoom is applied to the live surface. Click the target at its visually transformed
  // position before the stable redraw; Leafer's viewport matrix must keep hit
  // testing in the same coordinate space as the preview.
  await page.locator('.viewer').evaluate(el=>{
    for(let i=0;i<5;i++)el.dispatchEvent(new WheelEvent('wheel',{deltaY:-100,ctrlKey:true,bubbles:true,cancelable:true}))
  })
  await expect(page.locator('.runtime-scene')).toHaveAttribute('data-zoom','1.25')
  await expect.poll(()=>canvasHost.evaluate(el=>(el as HTMLElement).clientWidth),{timeout:3000}).toBe(1000)
  expect(await canvasHost.locator('canvas').evaluate((node,original)=>node===original,initialCanvas)).toBe(true,'preview must keep the original canvas node')
  const zoomedHost=await canvasHost.boundingBox()
  expect(zoomedHost).toBeTruthy()
  await page.mouse.click(zoomedHost!.x+248,zoomedHost!.y+192)
  await expect(page.getByRole('region',{name:'图元多点历史'})).toBeVisible({timeout:5000})

  // Wait beyond the old debounce window. The final render must be a native,
  // device-pixel-ratio backing store, not a permanently stretched CSS bitmap.
  await page.waitForTimeout(180)
  await expect(canvasHost).toHaveCSS('width','1000px')
  await page.evaluate(()=>new Promise<void>(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))))
  await page.evaluate(()=>document.fonts.ready.then(()=>undefined))
  const settled=await page.evaluate(()=>{
    const host=document.querySelector('.viewer .canvas') as HTMLElement
    const canvas=host?.querySelector('canvas') as HTMLCanvasElement
    if(!host||!canvas)return null
    const ratio=window.devicePixelRatio||1
    const ctx=canvas.getContext('2d')
    if(!ctx)return null
    const sx=canvas.width/host.clientWidth,sy=canvas.height/host.clientHeight
    const region=(x:number,y:number,w:number,h:number)=>{
      const data=ctx.getImageData(Math.round(x*sx),Math.round(y*sy),Math.max(1,Math.round(w*sx)),Math.max(1,Math.round(h*sy))).data
      let ink=0,solid=0
      for(let i=0;i<data.length;i+=4){
        // Canvas backgrounds can be transparent; measure contrast on white.
        const contrast=(255-data[i])*data[i+3]/255
        if(contrast>12)ink++
        if(contrast>=180)solid++
      }
      return {ink,solid,edge:ink-solid}
    }
    return {
      cssWidth:host.clientWidth,cssHeight:host.clientHeight,
      pixelWidth:canvas.width,pixelHeight:canvas.height,dpr:ratio,
      cssTransform:canvas.style.transform,
      text:region(495,125,210,52),
      // Sample a one-device-pixel slice through the diagonal stroke at x=600
      // CSS px. A native five-CSS-pixel stroke has a solid core at DPR 2 and
      // only a few transition pixels at its edges.
      line:region(600,253,1/sx,24),
    }
  })
  expect(settled).toBeTruthy()
  expect(settled!.cssTransform).toBe('')
  expect(settled!.dpr).toBe(2)
  expect(settled!.pixelWidth).toBe(settled!.cssWidth*2)
  expect(settled!.pixelHeight).toBe(settled!.cssHeight*2)
  expect(settled!.text.solid).toBeGreaterThan(350)
  expect(settled!.text.edge).toBeGreaterThan(30)
  expect(settled!.line.solid).toBeGreaterThanOrEqual(7)
  expect(settled!.line.edge).toBeLessThanOrEqual(4)
  expect(await canvas.evaluate((node,original)=>node===original,initialCanvas)).toBe(true,'缩放稳定后保留原画布')

  // Measure the visibility patch with 5,000 scene objects. One point toggles only
  // one node; the existing canvas and all static drawing remain in place.
  const pixel=()=>page.evaluate(()=>{
    const host=document.querySelector('.viewer .canvas') as HTMLElement
    const canvas=host?.querySelector('canvas') as HTMLCanvasElement
    if(!host||!canvas)return null
    const ctx=canvas.getContext('2d')
    if(!ctx)return null
    const x=Math.round(160*canvas.width/host.clientWidth),y=Math.round(140*canvas.height/host.clientHeight)
    return Array.from(ctx.getImageData(x,y,1,1).data)
  })
  const canvasAfterZoom=await canvasHost.locator('canvas').elementHandle()
  const initialPixel=await pixel()
  expect(initialPixel).toEqual([47,111,237,255])
  const latencies:number[]=[]
  await page.evaluate(()=>{(window as any).__canvasFrames.length=0;(window as any).__canvasLongTasks.length=0})
  const heapBefore=await page.evaluate(()=>((performance as any).memory?.usedJSHeapSize??null) as number|null)
  for(let index=0;index<6;index++){
    const visible=index%2===1
    // Leafer draws the white background on the host. Only the target covers this pixel.
    const expected=visible?[47,111,237,255]:[0,0,0,0]
    await page.evaluate(()=>{(window as any).__canvasUpdateStart=performance.now()})
    socket.send(JSON.stringify({op:'delta',seq:index+2,watermark:Date.now(),samples:[sample(visible)]}))
    await expect.poll(pixel,{timeout:5000,intervals:[8,8,16]}).toEqual(expected)
    const elapsed=await page.evaluate(()=>performance.now()-(window as any).__canvasUpdateStart)
    latencies.push(elapsed)
  }
  await page.waitForTimeout(500)
  const metrics=await page.evaluate(()=>{
    const w=window as any,frames=(w.__canvasFrames as number[]).filter((v:number)=>v>0).sort((a:number,b:number)=>a-b)
    const percentile=(p:number)=>frames.length?frames[Math.min(frames.length-1,Math.floor(frames.length*p))]:0
    const tasks=w.__canvasLongTasks as number[]
    return {
      frameCount:frames.length,frameP50:percentile(.5),frameP95:percentile(.95),frameMax:frames.at(-1)??0,
      longTaskCount:tasks.length,longTaskMax:Math.max(0,...tasks),longTaskTotal:tasks.reduce((a:number,b:number)=>a+b,0),
      heap:((performance as any).memory?.usedJSHeapSize??null) as number|null,
    }
  })
  const heapDelta=heapBefore!==null&&metrics.heap!==null?metrics.heap-heapBefore:null
  console.log('[canvas-p1-metrics]',JSON.stringify({latencies,metrics,heapDelta}))
  expect(await canvasHost.locator('canvas').evaluate((node,original)=>node===original,canvasAfterZoom)).toBe(true,'visibility delta 不得重建 canvas')
  expect(Math.max(...latencies)).toBeLessThan(1000)
  expect(metrics.frameCount).toBeGreaterThan(10)
  expect(metrics.frameP95).toBeLessThan(100)
  expect(metrics.longTaskMax).toBeLessThan(1000)
  if(heapDelta!==null)expect(heapDelta).toBeLessThan(128*1024*1024)
})


test('published viewport restores current values and stacking order after a distant pan',async({page})=>{
 const runtime=loadRuntime()
 const pointId='e'.repeat(32),version='f'.repeat(32)
 const sample=(value:boolean)=>({pointId,value,quality:'good',type:'bool',receivedTime:new Date().toISOString()})
 const objects=[0,49800].flatMap((offset,index)=>[0,1].map(z=>({
  id:'tile-'+index+'-'+z,type:'rect',layerId:'main',z,transform:[1,0,0,1,offset,offset],
  geometry:{width:200,height:200},style:{fill:z?'#2f6fed':'#ff0000'},
  bindings:z?[{property:'fill',op:'enumColor',pointIds:[pointId],params:{trueColor:'#2f6fed',falseColor:'#1f2937',unknownColor:'#94a3b8'},badPolicy:'placeholder'}]:[],actions:[]
 })))
 const scene={schemaVersion:1,mode:'editable',canvas:{width:50000,height:50000,fit:'none',align:'top-left',overflow:'auto'},layers:[{id:'main'}],objects,assets:[]}
 const pattern='**/api/v1/runtime/'+runtime.slug
 await page.route(pattern+'/scene',r=>r.fulfill({json:{data:scene},headers:{'X-Scene-Version':version}}))
 await page.route(pattern+'/values?*',r=>r.fulfill({json:{data:{versionId:version,items:[sample(true)]}}}))
 let send:(value:boolean,seq:number)=>void
 await page.routeWebSocket(pattern+'/stream?*',ws=>{
  ws.onMessage(()=>{})
  ws.send(JSON.stringify({op:'snapshot',streamId:'pan',version,seq:1,watermark:Date.now(),samples:[sample(true)]}))
  send=(value,seq)=>ws.send(JSON.stringify({op:'delta',seq,watermark:Date.now(),samples:[sample(value)]}))
 })
 await page.goto(runtime.viewURL,{waitUntil:'networkidle'})
 const host=page.locator('.viewer .canvas').first()
 const canvas=host.locator('canvas').first()
 await expect(canvas).toBeVisible()
 const original=await canvas.elementHandle()
 async function check(far:boolean,expected:number[]){
  const at=far?49900:100
  await page.locator('.scene-viewport').evaluate((el,n)=>el.scrollTo(n,n),far?50000:0)
  await expect.poll(()=>host.evaluate((el,n)=>{
   const c=el.querySelector('canvas')!,r=c.getBoundingClientRect(),box=el.getBoundingClientRect()
   return [...c.getContext('2d')!.getImageData((box.x+n-r.x)*c.width/r.width,(box.y+n-r.y)*c.height/r.height,1,1).data]
  },at)).toEqual(expected)
 }
 const on=[47,111,237,255],off=[31,41,55,255]
 await check(false,on)
 send!(false,2)
 await check(false,off)
 await check(true,off)
 send!(true,3)
 await check(true,on)
 await check(false,on)
 expect(await canvas.evaluate((c,initial)=>c===initial,original)).toBe(true)
})

test('stationary published viewport repaints geometry on Good → Bad → Good without replacing the raster', async ({page}) => {
  const runtime = loadRuntime()
  const version = 'b'.repeat(32)
  const pattern = '**/api/v1/runtime/' + runtime.slug
  const targets = [
    {property:'x', x:49000, y:50, value:50, at:[60,60]},
    {property:'y', x:220, y:49000, value:50, at:[230,60]},
    {property:'width', x:50, y:200, value:180, at:[150,210]},
    {property:'height', x:360, y:50, value:210, at:[370,200]},
  ]
  const ids = targets.map((_,i) => String(i+1).repeat(32))
  const rect = (id:string,x:number,y:number,width:number,height:number,z:number,fill:string) => ({
    id, type:'rect', layerId:'main', z, transform:[1,0,0,1,x,y],
    geometry:{width,height}, style:{fill}, bindings:[], actions:[],
  })
  const scene = {
    schemaVersion:1, mode:'editable', layers:[{id:'main'}], assets:[],
    canvas:{width:50000,height:50000,fit:'none',align:'top-left',overflow:'auto'},
    objects:[
      rect('background',0,0,600,400,0,'#ffffff'),
      rect('far-anchor',49980,49980,20,20,1,'#ffa500'),
      ...targets.map(({property,x,y},i) => ({
        ...rect(property,x,y,32,32,2+i,'#2f6fed'),
        bindings:[{property,op:'identity',pointIds:[ids[i]],badPolicy:'placeholder'}],
      })),
    ],
  }
  const samples = (good:boolean) => targets.map(({value},i) => ({
    pointId:ids[i], value:good?value:null, quality:good?'good':'bad',
    type:'float64', receivedTime:new Date().toISOString(),
  }))
  await page.route(pattern+'/scene',r => r.fulfill({json:{data:scene},headers:{'X-Scene-Version':version}}))
  await page.route(pattern+'/values?*',r => r.fulfill({json:{data:{versionId:version,items:samples(false)}}}))
  let send: (good:boolean,seq:number)=>void
  await page.routeWebSocket(pattern+'/stream?*',ws => {
    ws.onMessage(()=>{})
    ws.send(JSON.stringify({op:'snapshot',streamId:'geometry',version,seq:1,watermark:Date.now(),samples:samples(false)}))
    send=(good,seq)=>ws.send(JSON.stringify({op:'delta',seq,watermark:Date.now(),samples:samples(good)}))
  })
  const errors:string[]=[]
  page.on('pageerror',error=>errors.push(error.message))
  await page.goto(runtime.viewURL,{waitUntil:'networkidle'})
  const host=page.locator('.viewer .canvas').first()
  const canvas=host.locator('canvas').first()
  await expect(canvas).toBeVisible()
  const original=await canvas.elementHandle()
  const viewport=page.locator('.scene-viewport')
  const frame=()=>viewport.evaluate(el=>{
    const c=el.querySelector('canvas')!
    return {left:el.scrollLeft,top:el.scrollTop,width:c.width,height:c.height}
  })
  const pixels=()=>host.evaluate((el,points)=>{
    const c=el.querySelector('canvas')!,r=c.getBoundingClientRect(),box=el.getBoundingClientRect()
    const ctx=c.getContext('2d')!
    return points.map(([x,y])=>[...ctx.getImageData((box.x+x-r.x)*c.width/r.width,(box.y+y-r.y)*c.height/r.height,1,1).data])
  },targets.map(t=>t.at))
  const expected=(good:boolean)=>targets.map(()=>good?[47,111,237,255]:[255,255,255,255])
  await expect.poll(pixels).toEqual(expected(false))
  const initial=await frame()
  expect([initial.left,initial.top]).toEqual([0,0])
  expect(initial.width).toBeLessThan(49000)
  expect(initial.height).toBeLessThan(49000)
  for(const [i,good] of [true,false,true].entries()){
    send!(good,i+2)
    await expect.poll(pixels).toEqual(expected(good))
    expect(await frame()).toEqual(initial)
    expect(await canvas.evaluate((el,first)=>el===first,original)).toBe(true)
  }
  expect(errors).toEqual([])
})
