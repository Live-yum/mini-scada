import {expect,test} from '@playwright/test'
import {build} from 'esbuild'
import {readFileSync} from 'node:fs'
import {fileURLToPath} from 'node:url'

// Bundle the actual ESM engine used in production, not the global UMD build
// or a canvas stub. No external requests, private engine state or timers.
const root=fileURLToPath(new URL('../..',import.meta.url))
const release=JSON.parse(readFileSync(new URL('../../package.json',import.meta.url),'utf8')).dependencies['leafer-ui']
let bundle:string
test.beforeAll(async()=>{
 const built=await build({stdin:{resolveDir:root,contents:`
  import {Leafer,Rect,Group,PropertyEvent,PointerEvent,ResizeEvent,version} from 'leafer-ui'
  const mount=(trackChanges,dpr)=>{
   const host=document.getElementById('drawing')
   const app=new Leafer({view:host,width:160,height:90,pixelRatio:dpr,fill:'#ffffff',trackChanges,pointer:{snap:false}})
   const group=new Group()
   // A real underlay makes removal verifiable on the raster: engine fill
   // alone may be applied as a CSS background rather than bitmap pixels.
   group.add(new Rect({width:150,height:80,fill:'#ffffff',hittable:false}))
   const under=new Rect({x:10,y:10,width:60,height:50,fill:'#174a91'})
   const top=new Rect({x:20,y:20,width:34,height:24,fill:'#14864d'})
   group.add(under);group.add(top);app.add(group)
   const events={changed:0,clicked:0,resized:0}
   app.on(PropertyEvent.CHANGE,event=>{if(event.target===top&&event.attrName==='fill')events.changed++})
   app.on(ResizeEvent.RESIZE,()=>events.resized++)
   top.on(PointerEvent.TAP,()=>events.clicked++)
   const sample=(x,y)=>{
    const canvas=host.querySelector('canvas')
    return canvas?Array.from(canvas.getContext('2d').getImageData(x*dpr,y*dpr,1,1).data):[]
   }
   return {app,under,top,group,events,sample,version}
  }
  window.mountTest=mount
 `},bundle:true,write:false,format:'iife',platform:'browser',target:'es2022',minify:true})
 bundle=built.outputFiles[0].text
})

for(const dpr of [1,2])test('Leafer 实引擎：局部改色、命中、移除、缩放和销毁 DPR '+dpr,async({page})=>{
 const errors:string[]=[]
 page.on('pageerror',e=>errors.push(e.name))
 await page.setContent('<style>body{margin:0}</style><div id="drawing"></div>')
 await page.addScriptTag({content:bundle})
 const sample=(x:number)=>page.evaluate(x=>(window as any).scene.sample(x,30),x)
 const canvas=page.locator('#drawing canvas')
 for(const tracking of [true,false]){
  const version=await page.evaluate(opts=>{
   const w=window as any
   w.scene=w.mountTest(opts.tracking,opts.dpr)
   return w.scene.version
  },{tracking,dpr})
  expect(version).toBe(release)
  await expect(canvas).toHaveCount(1)
  await expect(canvas).toHaveAttribute('width',String(160*dpr))
  await expect.poll(()=>sample(30)).toEqual([20,134,77,255])
  await page.evaluate(()=>{(window as any).scene.top.fill='#c53b27'})
  await expect.poll(()=>sample(30)).toEqual([197,59,39,255])
  expect(await page.evaluate(()=>(window as any).scene.events.changed)).toBe(tracking?1:0)
  await page.evaluate(()=>{(window as any).scene.top.x=90})
  await expect.poll(()=>sample(30)).toEqual([23,74,145,255])
  await expect.poll(()=>sample(100)).toEqual([197,59,39,255])
  await page.mouse.click(100,30)
  await expect.poll(()=>page.evaluate(()=>(window as any).scene.events.clicked)).toBe(1)
  await page.evaluate(()=>{
   const {app,group,top}= (window as any).scene
   group.remove(top);top.destroy()
   app.resize({width:180,height:95})
  })
  await expect(canvas).toHaveAttribute('width',String(180*dpr))
  await expect.poll(()=>sample(100)).toEqual([255,255,255,255])
  await expect.poll(()=>sample(30)).toEqual([23,74,145,255])
  const resizeCount=await page.evaluate(()=>{
   const {app,events}=(window as any).scene
   const n=events.resized
   app.destroy(true)
   return n
  })
  expect(resizeCount).toBeGreaterThan(0)
  await expect(canvas).toHaveCount(0)
  await page.setViewportSize({width:tracking?900:960,height:600})
  await page.evaluate(()=>new Promise<void>(done=>requestAnimationFrame(()=>requestAnimationFrame(()=>done()))))
  expect(await page.evaluate(()=>(window as any).scene.events.resized)).toBe(resizeCount)
 }
 expect(errors).toEqual([])
})
