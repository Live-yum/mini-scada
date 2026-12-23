import {randomUUID} from 'node:crypto'
import {latencyUpperMs,windowLatency,type BucketCounts} from '../helpers/runtimeWindowLatency'
import {appendFileSync,writeFileSync} from 'node:fs'
import {test,expect,type Page} from '@playwright/test'
import {loadRuntime,type E2ERuntime} from '../helpers/runtime'

const enabled=process.env.SCADA_BROWSER_REHEARSAL==='1'
const soak=process.env.SCADA_BROWSER_SOAK
const runId=soak?randomUUID():undefined
const soakSeconds:Record<string,number>={check:90,'1h':3600,'8h':28800,'24h':86400}
const seconds=soak?soakSeconds[soak]:Number(process.env.SCADA_BROWSER_REHEARSAL_SECONDS??12)
const cadence=soak==='check'?30:60
const evidence=process.env.SCADA_BROWSER_REHEARSAL_OUTPUT
const clients=10, perClient=300, width=420, height=330
const palette=Array.from({length:16},(_,i)=>[38+i*8,64+i*7,126+i*5])
const unknown=[32,36,40]
const color=(rgb:number[])=>'#'+rgb.map(x=>x.toString(16).padStart(2,'0')).join('')
const values=palette.map((_,i)=>i+1)
const slot=(i:number)=>({x:10+(i%20)*20,y:10+Math.floor(i/20)*20})
const csv=(pieces:unknown[])=>pieces.map(p=>'"'+String(p??'').replaceAll('"','""')+'"').join(',')
const header='connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'

async function api<T>(rt:E2ERuntime,path:string,method='GET',body?:unknown):Promise<T>{
 const form=body instanceof FormData
 const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
  ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined||form?{}:{'Content-Type':'application/json'})},
  body:body===undefined?undefined:form?body:JSON.stringify(body)})
 const envelope=await res.json()
 if(!res.ok)throw Error(method+' '+path.split('?')[0]+': HTTP '+res.status+' '+String(envelope.error?.message??''))
 return envelope.data as T
}

interface Capture {
 good:number; bad:number; repeated:number; unexpected:number; invalidClock:number
 overwritten:number; pending:number; painted:number; pointsPainted:number; overflow:number; buckets:number[]
}
function probeCanvas(page:Page){
 return page.locator('.viewer .canvas canvas').first().evaluate((el:HTMLCanvasElement,{x,y})=>({
  raster:[el.width,el.height],dpr:window.devicePixelRatio,hidden:document.hidden,
  marker:[...el.getContext('2d')!.getImageData(x,y,1,1).data],
 }),slot(0))
}
async function tapCanvas(page:Page,slug:string,points:string[]){
 await page.addInitScript(({slug,points,colors,centers,w,h,windows})=>{
  const Base=window.WebSocket
  const index=new Map(points.map((id,i)=>[id,i]))
  // Convert server wall timestamps to the browser's monotonic timeline at
  // frame arrival. Later wall corrections must not move in-flight samples.
  let wallOffset=Date.now()-performance.now(),clockShiftMs=0
  const bucket=new Uint32Array(10_001), seen=new Uint8Array(points.length)
  const windowSeen=new Uint8Array(points.length)
  // Only the optional endurance probe stores a previous histogram. No extra work per pixel.
  const previous=windows?new Uint32Array(bucket.length):null
  let sockets=0
  const lastValue=new Int32Array(points.length)
  const pending=new Map<number,{value:number;received:number}>()
  let collecting=false,handle=0
  let canvas:HTMLCanvasElement|null,ctx:CanvasRenderingContext2D|null
  const counts={good:0,bad:0,repeated:0,unexpected:0,invalidClock:0,overwritten:0,painted:0,overflow:0}
  class Tap extends Base {
   constructor(url:string|URL,protocols?:string|string[]){
    super(url,protocols)
    if(new URL(this.url).pathname!==('/api/v1/runtime/'+slug+'/stream'))return
    let opened=false
    this.addEventListener('open',()=>{opened=true;sockets++})
    this.addEventListener('close',()=>{if(opened)sockets--})
    this.addEventListener('message',event=>{
     if(!collecting||typeof event.data!=='string')return
     let frame:{op?:string;samples?:Array<{pointId:string;quality:string;value:unknown;receivedTime?:string}>}
     try{frame=JSON.parse(event.data)}catch{return}
     if((frame.op!=='snapshot'&&frame.op!=='delta')||!Array.isArray(frame.samples))return
     const wall=Date.now(),offset=wall-performance.now()
     clockShiftMs=Math.max(clockShiftMs,Math.round(Math.abs(offset-wallOffset)))
     wallOffset=offset
     for(const s of frame.samples){
      const i=index.get(s.pointId)
      if(i===undefined){counts.unexpected++;continue}
      if(s.quality!=='good'){counts.bad++;if(pending.delete(i))counts.overwritten++;lastValue[i]=0;continue}
      counts.good++
      const value=s.value,received=Date.parse(s.receivedTime??'')
      if(typeof value!=='number'||!Number.isInteger(value)||!colors[value-1]||!Number.isFinite(received)||received>wall+5){counts.invalidClock++;continue}
      if(lastValue[i]===value){counts.repeated++;continue}
      lastValue[i]=value
      if(pending.has(i))counts.overwritten++
      pending.set(i,{value,received:received-offset})
     }
    })
   }
  }
  window.WebSocket=Tap
  function observe(){
   if(!collecting)return
   if(pending.size){
    if(!canvas?.isConnected){canvas=document.querySelector('.viewer .canvas canvas');ctx=canvas?.getContext('2d')??null}
    if(canvas&&ctx&&canvas.width===w&&canvas.height===h){
     // One readback per animation frame, not a per-point canvas readback.
     const pixels=ctx.getImageData(0,0,w,h).data, paintedAt=performance.now()
     for(const [i,s] of pending){
      const cell=centers[i],p=(cell.y*w+cell.x)*4,rgb=colors[s.value-1]
      if(pixels[p+3]!==255||rgb.some((v,c)=>pixels[p+c]!==v))continue
      const age=Math.max(0,Math.ceil(paintedAt-s.received))
      if(age>=bucket.length)counts.overflow++
      else bucket[age]++
      seen[i]=1;windowSeen[i]=1;counts.painted++;pending.delete(i)
     }
    }
   }
   handle=requestAnimationFrame(observe)
  }
  ;(window as any).__scadaSoak={
   begin(){if(!collecting){collecting=true;handle=requestAnimationFrame(observe)}},
   checkpoint(){
    const shift=clockShiftMs
    clockShiftMs=0
    const coverage=windowSeen.reduce((n,x)=>n+x,0)
    windowSeen.fill(0)
    const delta:BucketCounts=[]
    if(previous){
     for(let age=0;age<bucket.length;age++){
      const n=bucket[age]-previous[age]
      if(n!==0)delta.push([age,n])
     }
     previous.set(bucket)
    }
    return {...counts,delta,clockShiftMs:shift,coverage,sockets,pending:pending.size,canvases:document.querySelectorAll('canvas').length,
     connected:document.querySelector('.runtime')?.getAttribute('data-connection')==='live'}
   },
   stop():Capture{
    collecting=false;cancelAnimationFrame(handle)
    return {...counts,pointsPainted:seen.reduce((n,x)=>n+x,0),pending:pending.size,buckets:Array.from(bucket)}
   },
  }
 },{slug,points,colors:palette,centers:points.map((_,i)=>slot(i)),w:width,h:height,windows:!!soak})
}

// Separate setup-only identity. A long run must not depend on extending the
// product's normal admin session lifetime or changing production database rows.
async function refreshFixtureAdmin(rt:E2ERuntime){
 const base=new URL(rt.baseURL)
 if(base.protocol!=='http:'||base.hostname!=='127.0.0.1'||!/\be2e\b/.test(rt.dataDir))throw Error('fixture only')
 const response=await fetch(base.origin+'/api/v1/auth/login',{method:'POST',redirect:'error',
  headers:{Origin:base.origin,'Content-Type':'application/json'},
  body:JSON.stringify({username:'admin',password:'synthetic-playwright-e2e'})})
 if(!response.ok)throw Error('synthetic admin renewal failed: '+response.status)
 const session=response.headers.getSetCookie().map(entry=>/session=([^;]+)/.exec(entry)?.[1]).find(Boolean)
 const csrf=(await response.json()).data?.csrfToken
 if(!session||!csrf)throw Error('missing fixture session')
 rt.session=session
 rt.csrf=csrf
}

interface WindowProbe {
 clockShiftMs:number
 delta:BucketCounts
 coverage:number;sockets:number;pending:number;canvases:number;connected:boolean;painted:number
 unexpected:number;invalidClock:number;overflow:number;bad:number;overwritten:number
}

async function measureSoak(tabs:Page[],start:number,output:string,pageErrors:()=>number){
 const sessions=await Promise.all(tabs.map(p=>p.context().newCDPSession(p)))
 const checkpoints:Array<{number:number;elapsedMs:number;coverage:number;live:number;canvases:number;
  heapBytes:number;domNodes:number;listeners:number;painted:number;pending:number;bad:number;superseded:number;
  unexpected:number;overflow:number;invalidClock:number;pageErrors:number}>=[]
 const progress=output+'.progress.jsonl'
 try{
  for(let number=1;number<=seconds/cadence;number++){
   const goal=start+1000*number*cadence
   await new Promise<void>(done=>setTimeout(done,Math.max(0,goal-performance.now())))
   const rows=await Promise.all(tabs.map(async(tab,i)=>{
    const [probe,heap,dom]=await Promise.all([
     tab.evaluate(()=>(window as any).__scadaSoak.checkpoint()) as Promise<WindowProbe>,
     sessions[i].send('Runtime.getHeapUsage'),sessions[i].send('Memory.getDOMCounters')])
    return {...probe,heapBytes:heap.usedSize,domNodes:dom.nodes,listeners:dom.jsEventListeners}
   }))
   const sum=(value:(r:typeof rows[number])=>number)=>rows.reduce((n,r)=>n+value(r),0)
   const latency=windowLatency(rows.map(row=>row.delta))
   const item={runId,number,latency,clockShiftMs:Math.max(...rows.map(r=>r.clockShiftMs)),elapsedMs:Math.round(performance.now()-start),coverage:sum(r=>r.coverage),
    live:rows.filter(r=>r.connected&&r.sockets===1).length,canvases:sum(r=>r.canvases),
    heapBytes:sum(r=>r.heapBytes),heapBytesByPage:rows.map(r=>r.heapBytes),domNodes:sum(r=>r.domNodes),listeners:sum(r=>r.listeners),
    painted:sum(r=>r.painted),pending:sum(r=>r.pending),bad:sum(r=>r.bad),superseded:sum(r=>r.overwritten),
    unexpected:sum(r=>r.unexpected),overflow:sum(r=>r.overflow),invalidClock:sum(r=>r.invalidClock),pageErrors:pageErrors()}
   const line=JSON.stringify(item)+'\n'
   if(number===1)writeFileSync(progress,line,{flag:'wx'})
   else appendFileSync(progress,line)
   const paintedSinceLast=item.painted-(checkpoints.at(-1)?.painted??0)
   checkpoints.push(item)
   if(number%5===0||number===1||number===seconds/cadence)console.log('[soak-window]',JSON.stringify(item))
   if(!latency.samples||latency.samples!==paintedSinceLast||item.coverage!==clients*perClient||item.live!==clients||item.unexpected||item.overflow||item.invalidClock||item.pageErrors||
      rows.some(r=>r.canvases===0||r.heapBytes<=0))throw Error('incomplete soak interval: '+line)
  }
 }finally{await Promise.allSettled(sessions.map(session=>session.detach()))}
 const median=(items:number[])=>items.slice().sort((a,b)=>a-b)[Math.floor(items.length/2)]
 if(checkpoints.length<12)return {windows:checkpoints.length,trend:null}
 // Exclude the first and last intervals; inspect five-window medians without
 // forcing a GC or pretending that an upward trend alone proves a leak.
 const first=checkpoints.slice(1,6),last=checkpoints.slice(-6,-1)
 const metrics=['heapBytes','domNodes','listeners','canvases'] as const
 const trend=Object.fromEntries(metrics.map(key=>{
  const before=median(first.map(v=>v[key])),after=median(last.map(v=>v[key]))
  return [key,{before,after,changePercent:before?Number((100*(after-before)/before).toFixed(2)):null}]
 }))
 return {windows:checkpoints.length,trend}
}

test('MS-015 short real Chromium 3,000-point and collection recovery rehearsal',async({browser,browserName})=>{
 test.skip(!enabled||browserName!=='chromium','Explicit isolated Chromium rehearsal only.')
 if(!evidence||!process.env.SCADA_VERIFICATION_BINARY||!Number.isInteger(seconds)||seconds<12||(!soak&&seconds>120)||(soak&&!Object.hasOwn(soakSeconds,soak)))
  throw Error('Set SCADA_BROWSER_REHEARSAL_OUTPUT, SCADA_VERIFICATION_BINARY and 12–120 seconds or SCADA_BROWSER_SOAK=check|1h|8h|24h')
 test.setTimeout(270_000+1000*seconds)
 const rt=loadRuntime(),url=new URL(rt.baseURL)
 if(url.protocol!=='http:'||url.hostname!=='127.0.0.1'||!/\be2e\b/.test(rt.dataDir))
  throw Error('Rehearsal requires the disposable loopback e2e server')
 const label='ms015-browser-'+Date.now().toString(36)
 const {id}=await api<{id:string}>(rt,'/connections','POST',{name:label,protocol:'simulator',options:{}})
 const conn='/connections/'+id
 await api(rt,conn+'/stop','POST',{})
 const waveform=JSON.stringify({kind:'step',values,intervalMs:1000})
 const rows=Array.from({length:clients*perClient},(_,i)=>csv([label,'fixture',label+'-'+String(i).padStart(4,'0'),
  'Synthetic '+i,'','float64','','',1000,'off',10000,0,1,0,false,true,waveform]))
 const form=new FormData()
 form.append('file',new Blob([[header,...rows].join('\n')],{type:'text/csv'}),'browser-rehearsal.csv')
 const preview=await api<{id:string;version:number;ready:boolean;errors:number;conflicts:number}>(rt,'/point-imports/preview','POST',form)
 expect([preview.ready,preview.errors,preview.conflicts]).toEqual([true,0,0])
 const imported=await api<{created:number}>(rt,'/point-imports/'+preview.id+'/commit','POST',{expectedVersion:preview.version})
 expect(imported.created).toBe(clients*perClient)
 const points:Array<{id:string;code:string}>=[]
 for(let n=1;points.length<clients*perClient;n++){
  const reply=await api<{items:typeof points;total:number}>(rt,`/points?connectionId=${id}&page=${n}&pageSize=200`)
  expect(reply.total).toBe(clients*perClient)
  expect(reply.items.length).toBeGreaterThan(0)
  points.push(...reply.items)
 }
 points.sort((a,b)=>a.code.localeCompare(b.code))
 expect(new Set(points.map(x=>x.id)).size).toBe(clients*perClient)
 const tabs:Page[]=[]
 let pageErrors=0
 let failed=false
 const contexts:Awaited<ReturnType<typeof browser.newContext>>[]=[]
 try{
  for(let i=0;i<clients;i++){
   const assigned=points.slice(i*perClient,(i+1)*perClient).map(p=>p.id)
   const slug=label+'-'+i
   const screen=await api<{id:string;version:number}>(rt,'/screens','POST',{name:slug,slug,mode:'editable'})
   const bands=values.map((v,i)=>({min:v,max:v+1,color:color(palette[i])}))
   const objects=assigned.map((pointId,j)=>{
    const at=slot(j)
    return {id:'tile-'+j,type:'rect',layerId:'main',transform:[1,0,0,1,at.x-6,at.y-6],geometry:{width:12,height:12},
     style:{fill:color(unknown)},bindings:[{property:'fill',op:'rangeColor',pointIds:[pointId],
      params:{ranges:bands,defaultColor:"#556677",unknownColor:color(unknown)},badPolicy:'placeholder'}],actions:[]}
   })
   // The viewer frames visible content. Anchor the grid at (0,0) so slot()
   // and the pixel probe share the same coordinates, including the margins.
   const artboard={id:'artboard',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],
    geometry:{width,height},style:{fill:'#ffffff'}}
   const scene={schemaVersion:1,mode:'editable',canvas:{width,height,background:'#ffffff',fit:'none',align:'top-left',overflow:'auto'},
    layers:[{id:'main'}],assets:[],objects:[artboard,...objects]}
   await api(rt,`/screens/${screen.id}/draft`,'PUT',{expectedVersion:screen.version,scene})
   await api(rt,`/screens/${screen.id}/publish`,'POST',{expectedVersion:screen.version+1,confirmWarnings:true})
   const {token}=await api<{token:string}>(rt,`/screens/${screen.id}/tokens`,'POST',{expiresInHours:soak?Math.ceil(seconds/3600)+1:1})
   const context=await browser.newContext({viewport:{width:780,height:600},deviceScaleFactor:1})
   contexts.push(context)
   const page=await context.newPage()
   if(soak)page.on('pageerror',()=>{pageErrors++})
   await tapCanvas(page,slug,assigned)
   await page.goto(rt.baseURL+'/view/'+slug+'#token='+token)
   await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live',{timeout:30_000})
   await expect(page.locator('.viewer .canvas canvas').first()).toBeVisible()
   await expect.poll(()=>probeCanvas(page),{message:`client ${i}: check raster and first tile before sampling`})
    .toMatchObject({raster:[width,height],dpr:1,marker:[...unknown,255]})
   tabs.push(page)
  }
  const readMarker=async(p:Page)=>(await probeCanvas(p)).marker.slice(0,3)
  await Promise.all(tabs.map(p=>p.evaluate(()=>(window as any).__scadaSoak.begin())))
  await api(rt,conn+'/start','POST',{})
  const started=performance.now()
  const checkpoints=soak?await measureSoak(tabs,started,evidence,()=>pageErrors):undefined
  if(!soak)await new Promise<void>(resolve=>setTimeout(resolve,seconds*1000))
  const result=await Promise.all(tabs.map(p=>p.evaluate(()=>(window as any).__scadaSoak.stop()) as Promise<Capture>))
  const measuredMs=Math.round(performance.now()-started)
  const coverage=await Promise.all(tabs.map(async(p,i)=>{
   const observation=await probeCanvas(p)
   const {buckets:_,...counts}=result[i]
   return {...observation,...counts}
  }))
  expect(coverage.every(r=>r.raster[0]===width&&r.raster[1]===height&&r.dpr===1&&
   r.pointsPainted===perClient&&r.unexpected===0&&r.invalidClock===0&&r.overflow===0),
   'per-client coverage: '+JSON.stringify(coverage)).toBe(true)
  if(soak)await refreshFixtureAdmin(rt)
  await api(rt,conn+'/stop','POST',{})
  const stoppedAt=performance.now()
  await Promise.all(tabs.map(p=>expect.poll(()=>readMarker(p),{timeout:15_000}).toEqual(unknown)))
  const stopToPlaceholdersMs=Math.round(performance.now()-stoppedAt)
  await api(rt,conn+'/start','POST',{})
  const restartedAt=performance.now()
  await Promise.all(tabs.map(p=>expect.poll(async()=>{
   const rgb=await readMarker(p)
   return palette.some(c=>c.every((v,i)=>v===rgb[i]))
  },{timeout:15_000}).toBe(true)))
  const restartToPixelsMs=Math.round(performance.now()-restartedAt)
  // Browser-side connectivity fault, distinct from collector stop/restart.
  const browserOfflineAt=performance.now()
  await Promise.all(contexts.map(context=>context.setOffline(true)))
  await Promise.all(tabs.map(async p=>{
   await expect(p.locator('.runtime')).toHaveAttribute('data-connection','retrying',{timeout:15_000})
   await expect.poll(()=>readMarker(p),{timeout:15_000}).toEqual(unknown)
  }))
  const browserOfflineToPlaceholdersMs=Math.round(performance.now()-browserOfflineAt)
  const browserOnlineAt=performance.now()
  await Promise.all(contexts.map(context=>context.setOffline(false)))
  await Promise.all(tabs.map(async p=>{
   await expect(p.locator('.runtime')).toHaveAttribute('data-connection','live',{timeout:20_000})
   await expect.poll(async()=>{
    const rgb=await readMarker(p)
    return palette.some(c=>c.every((v,i)=>v===rgb[i]))
   },{timeout:20_000}).toBe(true)
  }))
  const browserOnlineToPixelsMs=Math.round(performance.now()-browserOnlineAt)
  const counts=Array(10_001).fill(0)
  for(const r of result)r.buckets.forEach((n,i)=>{counts[i]+=n})
  const sum=(k:Exclude<keyof Capture,'buckets'>)=>result.reduce((n,r)=>n+r[k],0)
  if(soak)expect(pageErrors).toBe(0)
  const summary={runId,scope:soak?'isolated-chromium-'+soak:'isolated-short-rehearsal-not-formal-perf',checkpoints:checkpoints?.windows,stableWindowTrend:checkpoints?.trend,windowSeconds:soak?cadence:undefined,configuredSeconds:seconds,measuredMs,clients,
   perClient,totalPoints:clients*perClient,cadenceMs:1000,browser:browser.version(),painted:sum('painted'),
   pointCoverage:sum('pointsPainted'),good:sum('good'),bad:sum('bad'),repeated:sum('repeated'),unexpected:sum('unexpected'),
   invalidClock:sum('invalidClock'),superseded:sum('overwritten'),pendingAtEnd:sum('pending'),overflow:sum('overflow'),
   collectorToPixelP95UpperMs:latencyUpperMs(counts,sum('painted')),collectorToPixelP99UpperMs:latencyUpperMs(counts,sum('painted'),99),
   collectorToPixelMaxUpperMs:latencyUpperMs(counts,sum('painted'),100),stopToPlaceholdersMs,restartToPixelsMs,
   browserOfflineToPlaceholdersMs,browserOnlineToPixelsMs,
   perClientMetrics:result.map(({buckets,...r},i)=>({...r,raster:coverage[i].raster,dpr:coverage[i].dpr,p95UpperMs:latencyUpperMs(buckets,r.painted)}))}
  writeFileSync(evidence,JSON.stringify(summary,null,2)+'\n',{flag:'wx'})
  console.log('[ms015-browser-rehearsal]',JSON.stringify(summary))
 }catch(error){
  failed=true
  throw error
 }finally{
  await Promise.allSettled(contexts.map(c=>c.close()))
  try{await api(rt,conn+'/stop','POST',{})}
  catch(error){
   if(!failed)throw error
   console.warn('Fixture cleanup failed after the original rehearsal error.')
  }
 }
})
