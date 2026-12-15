// Opt-in isolated rendering probe, with real production model, adapter and Leafer.
// node web/scripts/bench-runtime-pixel-patches.mjs > fresh.jsonl
// Reports model/adapter submission separately from rAF + pixel verification.
// It does not simulate a server, network, Vue scheduling or physical scan-out.
import {createHash} from 'node:crypto'
import {readFileSync} from 'node:fs'
import {resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {chromium} from '@playwright/test'
import {build} from 'esbuild'

const web=fileURLToPath(new URL('..',import.meta.url))
const hash=data=>createHash('sha256').update(data).digest('hex')
const lock=readFileSync(new URL('../package-lock.json',import.meta.url))
async function bundleFrom(root,old=false){
const bundled=await build({
 stdin:{resolveDir:root,contents:`
 import * as engine from 'leafer-ui'
 ${old?"const lockPublishedObjectList=()=>{}":"import {lockPublishedObjectList} from './src/shared/scene/model/compileScene'"}
 import {buildSceneModel,COMPARE_RUNTIME_SAMPLES} from './src/shared/scene/model/sceneModel'
 import {adjacentRuntimePatch} from './src/shared/scene/model/runtimePatch'
 import {applyRuntimeObjectPatch,applySceneModel,createSceneState} from './src/shared/scene/renderer/sceneCanvas'
 window.__probe={engine,lockPublishedObjectList,buildSceneModel,COMPARE_RUNTIME_SAMPLES,adjacentRuntimePatch,applyRuntimeObjectPatch,applySceneModel,createSceneState}
 `},
 bundle:true,write:false,platform:'browser',minify:true,format:'iife',target:'es2022',
 define:{'process.env.NODE_ENV':'"production"'},
})
return bundled.outputFiles[0].text
}
const runtimeBundle=await bundleFrom(web)
// For strict A/B runs, supply an independent, trusted checkout of the old web tree.
const baselineRoot=process.env.SCADA_PIXEL_BASELINE_WEB
if(baselineRoot&&!readFileSync(resolve(baselineRoot,'package-lock.json')).equals(lock))throw Error('lockfile mismatch')
const baseline=baselineRoot?await bundleFrom(resolve(baselineRoot),true):null

async function measure({strategy,changed,frames}){
 const {engine,lockPublishedObjectList,buildSceneModel,COMPARE_RUNTIME_SAMPLES,adjacentRuntimePatch,
  applyRuntimeObjectPatch,applySceneModel,createSceneState}=window.__probe
 const count=5000,points=500,width=1000,height=500
 const ids=Array.from({length:points},(_,i)=>(i+1).toString(16).padStart(32,'0'))
 const params={trueColor:'#18b475',falseColor:'#de5533',unknownColor:'#798693'}
 const colors=[[24,180,117],[222,85,51],[121,134,147]]
 const scene={schemaVersion:1,mode:'editable',canvas:{width,height,background:'#ffffff'},layers:[{id:'main'}],assets:[],
  objects:Array.from({length:count},(_,i)=>({
   id:'shape-'+i,type:'rect',z:i,layerId:'main',transform:[1,0,0,1,(i%100)*10,Math.floor(i/100)*10],
   geometry:{width:8,height:8},style:{fill:'#111111'},
   bindings:[{property:'fill',op:'enumColor',pointIds:[ids[i%points]],params,badPolicy:'placeholder'}],actions:[],
  }))}
 const view=document.getElementById('canvas')
 const target=new engine.Leafer({view,width,height,pixelRatio:window.devicePixelRatio,fill:'#ffffff',hittable:false})
 const state=createSceneState()
 const nextFrame=()=>new Promise(resolve=>requestAnimationFrame(resolve))
 const phases=new Uint8Array(points)
 const sample=k=>k===2?{quality:'bad',value:null}:{quality:'good',value:k===0}
 let samples=Object.fromEntries(ids.map(id=>[id,sample(0)]))
 let previous,coldSubmitMs,coldVerifiedMs
 const rows=[],warmup=12
 try{
  for(let frame=-warmup;frame<frames;frame++){
   const next={...samples}
   // Visit the same IDs for false, Bad/null and recovery before rotating.
   const offset=Math.floor((frame+warmup-1)/3)*17
   if(previous){
    for(let j=0;j<changed;j++){
     const p=(offset+j)%points
     phases[p]=(phases[p]+1)%3
     next[ids[p]]=sample(phases[p])
    }
   }
   samples=next
   const begin=performance.now()
   if(!previous)lockPublishedObjectList(scene)
   const model=buildSceneModel(scene,samples,true,strategy==='full'?undefined:strategy==='delta'?[]:COMPARE_RUNTIME_SAMPLES)
   const built=performance.now()
   const patch=strategy==='full'?null:adjacentRuntimePatch(model,previous)
   if(patch)applyRuntimeObjectPatch(target,engine,patch,()=>model.shapes,1,undefined,{},state)
   else applySceneModel(target,engine,model,1,undefined,{},state)
   const submitted=performance.now()
   if(model.shapes.length!==count||state.nodes.size!==count)throw Error('unexpected node count')
   const expectDelta=strategy==='delta'||strategy==='previous'||(strategy==='runtime'&&changed<points)
   if(previous&&(expectDelta?patch?.objectIds.length!==changed*(count/points):!!patch)){
    throw Error('incorrect patch coverage: '+patch?.objectIds.length)
   }
   previous=model
   let mismatch=-1,reads=0,canvas
   do{
    await nextFrame()
    canvas=view.querySelector('canvas')
    if(!canvas)throw Error('no canvas')
    const ratio=window.devicePixelRatio
    if(canvas.width!==width*ratio||canvas.height!==height*ratio)throw Error('raster mismatch')
    const data=canvas.getContext('2d').getImageData(0,0,canvas.width,canvas.height).data
    mismatch=-1
    for(let i=0;i<count;i++){
     const pos=((Math.floor(i/100)*10+4)*ratio*canvas.width+(i%100*10+4)*ratio)*4
     const rgb=colors[phases[i%points]]
     if(data[pos]!==rgb[0]||data[pos+1]!==rgb[1]||data[pos+2]!==rgb[2]||data[pos+3]!==255){
      mismatch=i;break
     }
    }
    reads++
   }while(mismatch>=0&&reads<12)
   if(mismatch>=0)throw Error('color mismatch frame='+frame+' shape='+mismatch+' phase='+phases[mismatch%points])
   if(frame===-warmup){coldSubmitMs=submitted-begin;coldVerifiedMs=performance.now()-begin}
   if(frame>=0)rows.push({modelMs:built-begin,applyMs:submitted-built,submitMs:submitted-begin,
    verifiedMs:performance.now()-begin,reads,heap:performance.memory?.usedJSHeapSize??null,touched:patch?.objectIds.length??count})
  }
  return {rows,coldSubmitMs,coldVerifiedMs,warmup,objects:count,points,ratio:window.devicePixelRatio}
 }finally{
  target.destroy()
 }
}

const browser=await chromium.launch({headless:true,args:['--enable-precise-memory-info'],executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH || undefined})
try{
 const smoke=process.env.SCADA_PIXEL_CHECK==='1'
 const count=smoke?1:baseline?40:10
 for(const dpr of smoke?[1,2]:[1]){
  for(let pair=1;pair<=count;pair++){
   for(const changed of [1,50,500]){
    const order=baseline?['previous','runtime']:['full','delta','runtime']
    for(const strategy of pair%2?order:order.reverse()){
     const bundle=strategy==='previous'?baseline:runtimeBundle
     const page=await browser.newPage({viewport:{width:1440,height:900},deviceScaleFactor:dpr})
     const errors=[]
     try{
      page.on('pageerror',error=>errors.push(error.name))
      await page.route('**/*',route=>{errors.push('external request');return route.abort()})
      await page.setContent('<main id="canvas"></main>')
      await page.addScriptTag({content:bundle})
      const result=await page.evaluate(measure,{strategy,changed,frames:smoke?3:20})
      if(errors.length)throw Error(errors.join(', '))
      console.log(JSON.stringify({pair,strategy,changed,smoke,lock:hash(lock),bundle:hash(bundle),
       browser:browser.version(),...result}))
     }finally{await page.close()}
    }
   }
  }
 }
}finally{await browser.close()}
