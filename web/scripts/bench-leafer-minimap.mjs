// Measure opening and panning the actual editor minimap, not server or draft I/O.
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
 const entry=normalizePath(resolve(root,'src/measure-minimap.ts'))
 const result=await build({root,configFile:false,logLevel:'error',publicDir:false,define:{'process.env.NODE_ENV':'"production"'},
  plugins:[vue(),{name:'measurement',resolveId(id){if(normalizePath(id)===entry)return entry},
   load(id){if(id!==entry)return null
    return `
    import {createApp,h,shallowRef} from 'vue'
    import SceneMinimap from './components/editor/SceneMinimap.vue'
    import {version} from 'leafer-ui'
    window.mountMini=(scene)=>{
     const view=shallowRef({x:0,y:0,width:100,height:70})
     const app=createApp({render(){return h(SceneMinimap,{scene,view:view.value,maxWidth:300,maxHeight:150,interactive:true})}})
     app.mount('#app')
     return {version,pan(x){view.value={...view.value,x}},destroy(){app.unmount()}}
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
async function measure(arm){
 const host=document.querySelector('#app')
 const frame=()=>new Promise(resolve=>requestAnimationFrame(resolve))
 const scene={canvas:{width:1000,height:500,background:'#fff'},layers:[{id:'main'}],
  objects:Array.from({length:5000},(_,i)=>({id:'r'+i,z:i,type:'rect',layerId:'main',
   transform:[1,0,0,1,(i%100)*10,Math.floor(i/100)*10],geometry:{width:10,height:10},
   style:{fill:i===4999?'#e11632':'#1377bb'},bindings:[],actions:[]}))}
 const rows=[]
 for(let trial=0;trial<13;trial++){
  await frame()
  const start=performance.now()
  const mounted=window.mountMini(scene)
  try{
   const view=host.querySelector('.mini-view')
   if(!view)throw Error('no viewport')
   const root=host.querySelector('svg')
   const raster=arm==='after'
   const image=root.querySelector(raster?'canvas':'.mini-shape')
   const sync=performance.now()-start
   const bounds=root.getBoundingClientRect()
   if(bounds.width<=0||bounds.height<=0)throw Error('no visible minimap')
   await frame();await frame()
   const mount=performance.now()-start
   const node=root.querySelector(raster?'canvas':'.mini-shape')
   const nodes=root.querySelectorAll('*').length
   if(!node)throw Error('missing content')
   if(raster){
    const {width,height}=node
    const at=(x,y)=>node.getContext('2d').getImageData(Math.floor(x*width/1000),Math.floor(y*height/500),1,1).data.join()
    if(at(5,5)!=='19,119,187,255'||at(995,495)!=='225,22,50,255'||nodes>=12)throw Error('missing miniature pixels')
   }else if(root.querySelectorAll('.mini-shape').length!==5000||node!==image)throw Error('missing SVG')
   const panStart=performance.now()
   for(let i=1;i<=12;i++){mounted.pan(5*i);await Promise.resolve();if(+view.getAttribute('x')!==5*i)throw Error('stale overlay')}
   const pan=performance.now()-panStart
   if(node!==root.querySelector(raster?'canvas':'.mini-shape'))throw Error('detached content')
   if(trial>0)rows.push({sync,mount,nodes,pan,heap:performance.memory?.usedJSHeapSize})
  }finally{mounted.destroy()}
  if(host.querySelector('svg,canvas'))throw Error('orphaned content')
 }
 return rows
}
const browser=await chromium.launch({headless:true,args:['--enable-precise-memory-info'],executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH||undefined})
const samples={before:[],after:[]}
try{
 for(let pair=1;pair<=10;pair++){
  for(const arm of pair%2?['before','after']:['after','before']){
   const page=await browser.newPage({viewport:{width:1440,height:900},deviceScaleFactor:1})
   const errors=[]
   try{
    page.on('pageerror',e=>errors.push(e.name+': '+e.message.slice(0,140)))
    await page.route('**/*',r=>{errors.push('external request');return r.abort()})
    await page.setContent('<main id="app"></main>')
    await page.addStyleTag({content:bundles[arm].css})
    await page.addScriptTag({content:bundles[arm].js})
    const rows=await page.evaluate(measure,arm)
    if(errors.length)throw Error(errors.join(','))
    if(rows.length!==12||rows.some(r=>!Number.isSafeInteger(r.heap)||r.heap<1||!Number.isFinite(r.mount)||r.mount<r.sync||r.pan<0))throw Error('invalid sample')
    samples[arm].push(...rows)
    console.log(JSON.stringify({pair,arm,browser:browser.version(),fixture:hash(measure.toString()),lock:hash(lock),bundle:bundles[arm].sha,rows}))
   }finally{await page.close()}
  }
 }
}finally{await browser.close()}
function stats(values){
 const ordered=values.slice().sort((a,b)=>a-b)
 return [.5,.95,1].map(q=>Number(ordered[Math.ceil(q*ordered.length)-1].toFixed(3)))
}
for(const [arm,rows] of Object.entries(samples)){
 if(rows.length!==120)throw Error('incomplete sample')
 console.error('minimap-summary',JSON.stringify({arm,count:rows.length,quantiles:['median','p95','max'],
  mount:stats(rows.map(r=>r.mount)),pan:stats(rows.map(r=>r.pan)),nodes:stats(rows.map(r=>r.nodes)),
  peakHeapBytes:Math.max(...rows.map(r=>r.heap))}))
}
