// Experimental, synthetic, offline only. This is neither a publication route
// nor a substitute for the 10,000-object and 1,000-binding runtime limits.
import {createHash} from 'node:crypto'
import {readFileSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {chromium} from '@playwright/test'
import {build} from 'esbuild'

const root=fileURLToPath(new URL('..',import.meta.url))
const sha=data=>createHash('sha256').update(data).digest('hex')
const lock=sha(readFileSync(new URL('../package-lock.json',import.meta.url)))
const {outputFiles:[{text:bundle}]}=await build({
 stdin:{resolveDir:root,contents:`
  import * as engine from 'leafer-ui'
  import {lockPublishedObjectList} from './src/shared/scene/model/compileScene'
  import {buildSceneModel,COMPARE_RUNTIME_SAMPLES} from './src/shared/scene/model/sceneModel'
  import {adjacentRuntimePatch} from './src/shared/scene/model/runtimePatch'
  import {applyRuntimeObjectPatch,applySceneModel,createSceneState} from './src/shared/scene/renderer/sceneCanvas'
  window.__experiment={engine,lockPublishedObjectList,buildSceneModel,COMPARE_RUNTIME_SAMPLES,
    adjacentRuntimePatch,applyRuntimeObjectPatch,applySceneModel,createSceneState}
 `},
 bundle:true,write:false,platform:'browser',target:'es2022',minify:true,format:'iife',
 define:{'process.env.NODE_ENV':'"production"'},
})

async function experiment({count,cached}){
 const {engine,buildSceneModel,lockPublishedObjectList,COMPARE_RUNTIME_SAMPLES,adjacentRuntimePatch,
  applyRuntimeObjectPatch,applySceneModel,createSceneState}=window.__experiment
 const width=1200,height=900,per=10000,perTile=1000,points=count/10
 const colors=[[24,180,117],[222,85,51],[121,134,147],[49,58,83],[63,92,207]]
 const params={trueColor:'#18b475',falseColor:'#de5533',unknownColor:'#798693'}
 const good=p=>p===2?{quality:'bad',value:null}:{quality:'good',value:p===0}
 const ids=Array.from({length:points},(_,i)=>(i+1).toString(16).padStart(32,'0'))
 const values=new Uint8Array(points)
 const spec={schemaVersion:1,mode:'editable',canvas:{width,height,background:'#fff'},layers:[{id:'main'}],assets:[]}
 const objects=Array.from({length:count},(_,i)=>{
  const block=Math.floor(i/per),slot=i%per
  const x=block%4*300+slot%100*3,y=Math.floor(block/4)*300+Math.floor(slot/100)*3
  const complex=i%100===99,dynamic=i%10===0
  return {id:'p'+i,layerId:'main',z:i,transform:[1,0,0,1,x,y],type:complex?'polyline':'rect',
   geometry:complex?{closed:true,points:[{x:0,y:0},{x:3,y:0},{x:3,y:3},{x:0,y:3}]}:{width:3,height:3},
   style:{fill:complex?'#3f5ccf':'#313a53',strokeWidth:0},
   bindings:dynamic?[{property:'fill',op:'enumColor',pointIds:[ids[i/10]],params,badPolicy:'placeholder'}]:[],actions:[]}
 })
 const fixtureSHA256=Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',
   new TextEncoder().encode(JSON.stringify({...spec,objects})))),x=>x.toString(16).padStart(2,'0')).join('')
 // Prove the real cap is still present and never count a truncated model.
 const truncation=()=>{
  const raw=buildSceneModel({...spec,objects},{},true)
  if(!raw?.truncated||raw.shapes.length!==per)throw Error('unexpected normal runtime boundary')
  return raw.shapes.length
 }
 const normalRetained=truncation()
 const view=document.querySelector('main')
 const root=new engine.Leafer({view,width,height,pixelRatio:1,hittable:false,fill:'#fff'})
 const tiles=[],offsets=new Uint32Array(count)
 const longTasks=[]
 const record=entries=>{for(const entry of entries)longTasks.push(entry.duration)}
 const observer=new PerformanceObserver(list=>record(list.getEntries()))
 observer.observe({type:'longtask'})
 for(let i=0;i<count;i++){
  const [, , , , x,y]=objects[i].transform
  offsets[i]=((y+1)*width+x+1)*4
 }
 let peak=0
 const sampleHeap=()=>{peak=Math.max(peak,performance.memory?.usedJSHeapSize??0)}
 const verify=async()=>{
  let mismatch=-1
  for(let n=1;n<=12;n++){
   await new Promise(requestAnimationFrame)
   const c=view.querySelector('canvas')
   if(!c||c.width!==width||c.height!==height)throw Error('unexpected raster')
   const data=c.getContext('2d').getImageData(0,0,width,height).data
   sampleHeap()
   mismatch=-1
   for(let i=0;i<count;i++){
    const at=offsets[i],rgb=colors[i%10===0?values[i/10]:i%100===99?4:3]
    if(data[at]!==rgb[0]||data[at+1]!==rgb[1]||data[at+2]!==rgb[2]||data[at+3]!==255){mismatch=i;break}
   }
   if(mismatch===-1)return n
  }
  throw Error('pixel mismatch at '+mismatch)
 }
 // Fixture-only: the 8,900 passive rects in each tile have no overlap,
 // rotation, interaction, varying style, bindings, or children. Do not
 // generalize this rule to author content or reorder arbitrary primitives.
 const passive=i=>i%10!==0&&i%100!==99
 const repaint=(tile)=>{
  const surface=tile.surface
  const ctx=surface.context
  ctx.clearRect(0,0,300,300)
  ctx.fillStyle='#313a53'
  for(let i=0;i<per;i++){
   if(!passive(i))continue
   const item=tile.scene.objects[i]
   if(item.type!=='rect'||item.bindings.length||item.actions.length||
     item.style.fill!=='#313a53'||item.geometry.width!==3||item.geometry.height!==3)throw Error('bad passive rectangle')
   ctx.fillRect(item.transform[4]-tile.x,item.transform[5]-tile.y,3,3)
  }
  surface.paint()
 }
 const render=(tile,incremental)=>{
  const model=buildSceneModel(tile.scene,tile.samples,true,incremental?COMPARE_RUNTIME_SAMPLES:undefined)
  if(!model||model.truncated||model.shapes.length!==per)throw Error('unexpected tile count')
  const patch=incremental?adjacentRuntimePatch(model,tile.previous):null
  const visible=()=>cached?model.shapes.filter((_,i)=>!passive(i)):model.shapes
  if(patch)applyRuntimeObjectPatch(tile.target,engine,patch,visible,1,undefined,{},tile.state)
  else{
   if(cached)repaint(tile)
   applySceneModel(tile.target,engine,cached?{...model,shapes:visible()}:model,1,undefined,{},tile.state)
  }
  if(tile.state.nodes.size!==(cached?1100:per))throw Error('missing nodes')
  tile.previous=model
  return patch?.objectIds.length??0
 }
 const ms=n=>Math.round(n*10)/10
 try{
  const t0=performance.now()
  for(let j=0;j<count/per;j++){
   const scene={...spec,objects:objects.slice(j*per,(j+1)*per)}
   lockPublishedObjectList(scene)
   const target=new engine.Group({hittable:false,hitChildren:false})
   root.add(target)
   const tile={scene,samples:Object.fromEntries(ids.slice(j*perTile,(j+1)*perTile).map(id=>[id,good(0)])),target,state:createSceneState()}
   if(cached){
    tile.x=j%4*300;tile.y=Math.floor(j/4)*300
    tile.surface=new engine.Canvas({x:tile.x,y:tile.y,width:300,height:300,pixelRatio:1,hittable:false})
    target.add(tile.surface)
   }
   tiles.push(tile)
   render(tile,false)
  }
  const coldSubmitMs=ms(performance.now()-t0)
  await verify()
  const coldVerifiedMs=ms(performance.now()-t0)
  const runs=[]
  for(const changed of [1,50,points]){
   const rows=[],controls=[]
   for(let frame=0;frame<27;frame++){
    const touched=new Map(),start=performance.now()
    for(let j=0;j<changed;j++){
     // 37 is coprime with both point counts. Start on the final tile and rotate after each complete cycle.
     const p=(points-1+Math.floor(frame/3)*113+(points-j)*37)%points
     const tile=tiles[Math.floor(p/perTile)]
     if(!touched.has(tile)){tile.samples={...tile.samples};touched.set(tile,0)}
     touched.set(tile,touched.get(tile)+1)
     values[p]=(values[p]+1)%3
     tile.samples[ids[p]]=good(values[p])
    }
    let patched=0
    for(const [tile,size] of touched){
     const n=render(tile,true)
     if(n!==size)throw Error('incorrect changed-object count')
     patched+=n
    }
    const submitted=performance.now()
    const reads=await verify()
    const verified=performance.now()
    if(frame>=3)rows.push({submitMs:ms(submitted-start),pixelMs:ms(verified-start),reads,patched,tiles:touched.size})
    // Force a full model and adapter pass on the final false, Bad and
    // recovered states. Check every object's center, including unchanged IDs.
    if(frame>=24){
     const control=performance.now()
     for(const tile of tiles)render(tile,false)
     await verify()
     controls.push(ms(performance.now()-control))
    }
   }
   if(rows.length!==24||controls.length!==3||values.some(n=>n!==0))throw Error('incomplete replay')
   runs.push({changed,rows,controls})
  }
  if(!peak||values.some(n=>n!==0))throw Error('missing memory or recovery evidence')
  record(observer.takeRecords())
  return {normalRetained,count,points,complex:count/100,tiles:tiles.length,fixtureSHA256,
    adapterNodes:tiles.reduce((n,t)=>n+t.state.nodes.size,0),surfaces:cached?tiles.length:0,
    longTaskCount:longTasks.length,longTaskMaxMs:ms(Math.max(0,...longTasks)),
    raster:[width,height],coldSubmitMs,coldVerifiedMs,heapSampleMaxBytes:peak,runs}
 }finally{observer.disconnect();root.destroy()}
}

const fixtures=new Map([
 [50000,'bd1202f2965c09983b3119385f9067347c768884416895f30540a37d5407c244'],
 [100000,'6b692f9ecd35d6aa9965da8eb05b15aa4358221ddb27468789890ea3b3c74e10'],
])
for(let round=1;round<=6;round++)for(const count of round%2?[50000,100000]:[100000,50000])for(const cached of round%2?[false,true]:[true,false]){
 const browser=await chromium.launch({headless:true,args:['--enable-precise-memory-info'],
   executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH||undefined})
 const errors=[]
 try{
  const page=await browser.newPage({viewport:{width:1440,height:900},deviceScaleFactor:1})
  page.on('pageerror',e=>errors.push(e.name))
  page.on('crash',()=>errors.push('crash'))
  await page.route('**/*',route=>{
   if(route.request().url()==='https://drawing.invalid/'&&route.request().isNavigationRequest()){
    return route.fulfill({contentType:'text/html',body:'<!doctype html><body style="margin:0"><main></main></body>'})
   }
   errors.push('unexpected request')
   return route.abort()
  })
  await page.goto('https://drawing.invalid/')
  await page.addScriptTag({content:bundle})
  const result=await page.evaluate(experiment,{count,cached})
  if(errors.length)throw Error(errors.join(', '))
  if(result.fixtureSHA256!==fixtures.get(count))throw Error('unexpected geometry or sample binding')
  console.log(JSON.stringify({scope:'isolated-partitions',round,cached,browser:browser.version(),lock,bundle:sha(bundle),...result}))
 }catch(error){
  console.error('exploration failed',count,errors.join(', '),error.message)
  throw error
 }finally{await browser.close()}
}
