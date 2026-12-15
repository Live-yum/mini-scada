// Isolated measurement of frame-aligned deltas through the real Vue SFC,
// production model, runtime frame batcher and Leafer ESM renderer. No server,
// data-source delay, network or real monitor scan-out is included.
import {build,normalizePath} from 'vite'
import vue from '@vitejs/plugin-vue'
import {chromium} from '@playwright/test'
import {resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
const hash=value=>createHash('sha256').update(value).digest('hex')
const web=fileURLToPath(new URL('..',import.meta.url))
const before=process.env.SCADA_LEAFER_BASELINE_WEB
if(!before)throw Error('Set SCADA_LEAFER_BASELINE_WEB to a trusted independent checkout of web')
const old=resolve(before)
const lock=readFileSync(resolve(web,'package-lock.json'))
if(old===resolve(web)||!lock.equals(readFileSync(resolve(old,'package-lock.json'))))throw Error('Need two roots and one lock')
async function bundle(root){
 const entry=normalizePath(resolve(root,'src/measure-runtime.ts'))
 const result=await build({root,configFile:false,logLevel:'error',publicDir:false,define:{'process.env.NODE_ENV':'"production"'},
  plugins:[vue(),{name:'measurement',resolveId(id){if(normalizePath(id)===entry)return entry},
   load(id){if(id!==entry)return null
    return `
    import {createApp,h,shallowRef} from 'vue'
    import SceneCanvas from './shared/scene/renderer/SceneCanvas.vue'
    import {buildSceneModel,COMPARE_RUNTIME_SAMPLES} from './shared/scene/model/sceneModel'
    import {lockPublishedObjectList} from './shared/scene/model/compileScene'
    import {createRuntimeSampleFrames,scheduleRuntimeSampleFrame} from './features/runtime/runtimeSampleFrames'
    import {version} from 'leafer-ui'
    window.mountScene=(doc,samples)=>{
     lockPublishedObjectList(doc)
     const model=shallowRef(buildSceneModel(doc,samples,true))
     const scope={kind:'runtime',key:'synthetic',version:'v1'}
     const view={fit:'none',align:'top-left',overflow:'auto'}
     const app=createApp({render(){return h(SceneCanvas,{model:model.value,label:'contract',assetScope:scope,viewport:view,interactive:true})}})
     const batch=createRuntimeSampleFrames(next=>{
      samples={...samples,...next}
      model.value=buildSceneModel(doc,samples,true,COMPARE_RUNTIME_SAMPLES)
     },scheduleRuntimeSampleFrame)
     app.mount('#app')
     return {version,push:batch.push,destroy(){batch.discard();app.unmount()}}
    }
    `
   }}],
  build:{lib:{entry,formats:['iife'],name:'PixelContract'},target:'es2022',write:false,cssCodeSplit:false,
   rollupOptions:{output:{inlineDynamicImports:true}}}})
 const out=result.output??result[0].output
 const js=out.filter(f=>f.type==='chunk')
 if(js.length!==1)throw Error('Expected one test bundle')
 const css=out.filter(f=>f.type==='asset'&&f.fileName.endsWith('.css')).map(f=>f.source).join('\n')
 if(!css)throw Error('No SFC CSS')
 return {js:js[0].code,css,sha:hash(js[0].code)}
}
const bundles={before:await bundle(old),after:await bundle(web)}
if(bundles.before.sha===bundles.after.sha)throw Error('identical arms')
async function measure({changed,count,interval}){
 const points=500,objects=5000
 const ids=Array.from({length:points},(_,i)=>(i+1).toString(16).padStart(32,'0'))
 const colors=[[24,180,117],[222,85,51],[121,134,147]]
 const params={trueColor:'#18b475',falseColor:'#de5533',unknownColor:'#798693'}
 const doc={schemaVersion:1,mode:'editable',canvas:{width:1000,height:500,background:'#ffffff'},layers:[{id:'main'}],assets:[],
  objects:Array.from({length:objects},(_,i)=>({id:'r'+i,z:i,type:'rect',layerId:'main',
   transform:[1,0,0,1,(i%100)*10,Math.floor(i/100)*10],geometry:{width:10,height:10},style:{fill:'#555555'},
   bindings:[{property:'fill',op:'enumColor',pointIds:[ids[i%points]],params,badPolicy:'placeholder'}],actions:[]}))}
 const sample=k=>k===2?{quality:'bad',value:null}:{quality:'good',value:k===0}
 const phases=new Uint8Array(points)
 const frame=()=>new Promise(resolve=>requestAnimationFrame(resolve))
 const ratio=devicePixelRatio
 const host=document.querySelector('#app')
 const scene=window.mountScene(doc,Object.fromEntries(ids.map(id=>[id,sample(0)])))
 let original
 const verify=(marker=-1)=>{
  const canvas=host.querySelector('canvas')
  if(!canvas)return false
  if(original&&canvas!==original)throw Error('canvas replaced')
  if(canvas.width!==1000*ratio||canvas.height!==500*ratio)throw Error('unexpected raster '+canvas.width+' x '+canvas.height)
  const ctx=canvas.getContext('2d')
  if(marker>=0){
   // Do not allocate a 2 MB readback for every unsuccessful wait. Only the
   // changed marker is polled. Both arms read the full raster exactly once
   // per batch. A correct marker with a torn frame is a hard failure.
   const x=((marker%100)*10+4)*ratio,y=(Math.floor(marker/100)*10+4)*ratio
   const pixel=ctx.getImageData(x,y,1,1).data,color=colors[phases[marker]]
   if(pixel[0]!==color[0]||pixel[1]!==color[1]||pixel[2]!==color[2]||pixel[3]!==255)return false
  }
  const data=ctx.getImageData(0,0,canvas.width,canvas.height).data
  for(let i=0;i<objects;i++){
   const pos=((Math.floor(i/100)*10+4)*ratio*canvas.width+(i%100*10+4)*ratio)*4
   const rgb=colors[phases[i%points]]
   if(data[pos]!==rgb[0]||data[pos+1]!==rgb[1]||data[pos+2]!==rgb[2]||data[pos+3]!==255){
    if(marker>=0)throw Error('partial batch: wrong pixel at '+i)
    return false
   }
  }
  original=canvas
  return true
 }
 const warm=6,rows=[]
 let retained,previousStart=0
 try{
  for(let i=0;!verify();i++){if(i>90)throw Error('initial pixels not ready');await frame()}
  for(let i=0;i<warm+count;i++){
   // With unthrottled replay, a faster arm receives more changes per
   // second. Also compare the same 100 ms input interval in both arms.
   if(interval&&previousStart)while(performance.now()-previousStart<interval-3)await frame()
   const delta={}
   const offset=Math.floor(i/3)*17
   for(let j=0;j<changed;j++){
    const point=(offset+j)%points
    phases[point]=(phases[point]+1)%3
    delta[ids[point]]=sample(phases[point])
   }
   const begin=performance.now()
   const spacingMs=begin-previousStart
   previousStart=begin
   scene.push(delta)
   let frames=0
   do{if(++frames>12)throw Error('pixel mismatch on frame '+i);await frame()}while(!verify(offset%points))
   if(i>=warm)rows.push({frames,ms:performance.now()-begin,phase:i%3,spacingMs,heap:performance.memory?.usedJSHeapSize})
  }
  // Never force a collection in the timed window.
  retained=await window.sampleRetained()
 }finally{scene.destroy()}
 await frame();await frame()
 if(host.querySelector('canvas'))throw Error('orphan canvas')
 return {release:scene.version,dpr:ratio,points,objects,warm,rows,retained,interval}
}
const browser=await chromium.launch({headless:true,args:['--enable-precise-memory-info'],executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH||undefined})
try{
 const smoke=process.env.SCADA_PIXEL_CHECK==='1'
 const interval=process.env.SCADA_LEAFER_10HZ==='1'?100:0
 for(const ratio of smoke?[1,2]:[1]){
  for(let pair=1;pair<=(smoke?1:8);pair++)for(const changed of [1,50,500]){
   for(const arm of pair%2?['before','after']:['after','before']){
    const page=await browser.newPage({viewport:{width:1440,height:900},deviceScaleFactor:ratio})
    const errors=[]
    try{
     const cdp=await page.context().newCDPSession(page)
     await page.exposeFunction('sampleRetained',async()=>{
      await cdp.send('HeapProfiler.collectGarbage')
      const usage=await cdp.send('Runtime.getHeapUsage')
      return usage.usedSize
     })
     page.on('pageerror',e=>errors.push(e.name+': '+e.message.slice(0,140)))
     await page.route('**/*',r=>{errors.push('external request');return r.abort()})
     await page.setContent('<style>body{margin:0}#app{width:1000px;height:500px}</style><main id="app"></main>')
     await page.addStyleTag({content:bundles[arm].css})
     await page.addScriptTag({content:bundles[arm].js})
     if(errors.length)throw Error(errors.join(','))
     const result=await page.evaluate(measure,{changed,count:smoke?3:60,interval})
     if(errors.length)throw Error(errors.join(','))
     console.log(JSON.stringify({pair,arm,changed,smoke,browser:browser.version(),fixture:hash(measure.toString()),lock:hash(lock),bundle:bundles[arm].sha,...result}))
    }finally{await page.close()}
   }
  }
 }
}finally{await browser.close()}
