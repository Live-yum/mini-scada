import { createHash } from 'node:crypto'
import { appendFileSync, readFileSync } from 'node:fs'
import { test, expect, type Page } from '@playwright/test'
import { loadRuntime, type E2ERuntime } from '../helpers/runtime'
import { collectBaselineGC } from '../helpers/runtimeBaselineTrace'

/**
 * MS-001: opt-in benchmark through the real local API, simulator collector,
 * published runtime WebSocket and browser pixels. No production instrumentation.
 */
const enabled = process.env.SCADA_RUN_RUNTIME_BASELINE === '1'
const output = process.env.SCADA_BASELINE_EVIDENCE
const revision = process.env.SCADA_BASELINE_REVISION
const warmup = 3
const sampleCount = Number(process.env.SCADA_BASELINE_SAMPLES ?? 10)
const detailed = process.env.SCADA_BASELINE_DETAILS === '1'
const matrix = [1000, 3000, 5000].flatMap(objects =>
  [200, 500].flatMap(points => [500, 1000].map(cadence => ({ objects, points, cadence }))))
// Explicit opt-in: preserve the original 12 default scenarios and their IDs.
const boundaryShapes = new Map([[1150,50],[10000,200]])
if (process.env.SCADA_BASELINE_CAPACITY === '1') matrix.push(
  { objects: 1150, points: 100, cadence: 500 },
  { objects: 10000, points: 1000, cadence: 500 },
)
const largeScenes=process.env.SCADA_BASELINE_LARGE_SCENES==='1'
if(largeScenes) for(const objects of [50000,100000]){
 for(const points of [1,500])matrix.push({objects,points,cadence:250})
}
const highPointScenes=process.env.SCADA_BASELINE_HIGH_POINTS==='1'
if(highPointScenes)matrix.push({objects:50000,points:10000,cadence:250},{objects:100000,points:20000,cadence:250})
const idFor = ({objects,points,cadence}:Scenario) => `${objects}x${points}x${cadence}`
type Scenario = (typeof matrix)[number]
const requested = process.env.SCADA_BASELINE_SCENARIOS?.split(',').filter(Boolean)
if (enabled) {
  if (!Number.isSafeInteger(sampleCount) || sampleCount < 10 || sampleCount > 30) {
    throw Error('SCADA_BASELINE_SAMPLES must be an integer in [10,30]')
  }
  if (!output || !revision || !/^[0-9a-f]{40}$/.test(revision) || !process.env.SCADA_VERIFICATION_BINARY) {
    throw Error('Set SCADA_BASELINE_EVIDENCE, SCADA_BASELINE_REVISION and SCADA_VERIFICATION_BINARY for the isolated run')
  }
  if (requested?.some(id => !matrix.some(scenario => idFor(scenario) === id))) throw Error('Unknown baseline scenario')
}
const selected = requested?.length ? matrix.filter(s => requested.includes(idFor(s))) : matrix
const forceLegacyWire=process.env.SCADA_BASELINE_RUNTIME_WIRE==='legacy'
const diagnosticGC = process.env.SCADA_BASELINE_TRACE_GC === '1'
if (enabled && diagnosticGC && selected.length !== 1) throw Error('Run the GC diagnostic separately for one scenario')
const palette = Array.from({length:32}, (_, i)=>[36+i*5,67+i*3,124+i*2])
const colors = palette.map(c=>'#'+c.map(v=>v.toString(16).padStart(2,'0')).join(''))
const values = colors.map((_, i)=>i+1)
const csvHeader = 'connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'
const csvCell = (s: unknown) => '"'+String(s??'').replaceAll('"','""')+'"'

function localFixture() {
  const runtime = loadRuntime()
  const url = new URL(runtime.baseURL)
  if (url.protocol !== 'http:' || !['127.0.0.1', '[::1]'].includes(url.hostname)
    || !/\be2e\b/.test(runtime.dataDir)) throw Error('Baseline only runs against the disposable loopback e2e server')
  return runtime
}

async function api<T>(rt:E2ERuntime,path:string,method='GET',body?:unknown):Promise<T>{
  const form=body instanceof FormData
  const r=await fetch(rt.baseURL + '/api/v1' + path,{method,headers:{
    Origin:rt.baseURL,Cookie:'session='+rt.session,
    ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),
    ...(body===undefined||form?{}:{'Content-Type':'application/json'}),
  },body:form?body:body===undefined?undefined:JSON.stringify(body)})
  const json=await r.json()
  if(!r.ok)throw Error(`${method} ${path}: HTTP ${r.status} ${String(json.error?.message??'')}`)
  return json.data as T
}
type Group = {id:string;points:string[];overflowPoint?:string}
const groups=new Map<string,Promise<Group>>()
async function seed(rt:E2ERuntime,s:Scenario,runSuffix:string):Promise<Group>{
  const key=`${s.points}-${s.cadence}${s.objects>=50000?'-large-'+s.objects:''}${runSuffix}`
  if(groups.has(key)) return groups.get(key)!
  const promise=(async()=>{
   const name='ms001-fixture-'+key
   const {id}=await api<{id:string}>(rt,'/connections','POST',{name,protocol:'simulator',options:{}})
   await api(rt,`/connections/${id}/stop`,'POST',{})
   const step=JSON.stringify({kind:'step',values:s.objects>=50000?values.slice(0,4):values,intervalMs:s.cadence})
   const total=s.points+(s.points===20000?1:0)
   const rows=Array.from({length:total},(_,i)=>[name,'baseline',name+'-'+String(i).padStart(3,'0'),'Baseline '+i,'','float64','','',
    s.cadence,'off',10000,0,1,0,false,true,step].map(csvCell).join(','))
   for(let start=0;start<rows.length;start+=5000){
    const chunk=rows.slice(start,start+5000)
    const form=new FormData()
    form.append('file',new Blob([[csvHeader,...chunk].join('\n')],{type:'text/csv'}),'baseline.csv')
    const preview=await api<{id:string;version:number;ready:boolean;errors:number;conflicts:number}>(rt,'/point-imports/preview','POST',form)
    expect([preview.ready,preview.errors,preview.conflicts]).toEqual([true,0,0])
    const result=await api<{created:number;skipped:number}>(rt,`/point-imports/${preview.id}/commit`,'POST',{expectedVersion:preview.version})
    expect([result.created,result.skipped]).toEqual([chunk.length,0])
   }
   const points:Array<{id:string;code:string}>=[]
   for(let page=1;points.length<total;page++){
    const data=await api<{items:typeof points;total:number}>(rt,`/points?connectionId=${id}&page=${page}&pageSize=200`)
    expect(data.total).toBe(total)
    expect(data.items.length).toBeGreaterThan(0)
    points.push(...data.items)
   }
   const sorted=points.sort((a,b)=>a.code.localeCompare(b.code)).map(p=>p.id)
   return {id,points:sorted.slice(0,s.points),overflowPoint:sorted[s.points]}
  })()
  groups.set(key,promise)
  return promise
}

function fixtureScene(s:Scenario,points:string[]){
 if(s.objects>=50000)return fixtureLargeScene(s,points)
 const complex=boundaryShapes.get(s.objects)??0
 const dynamic=complex?points.length:Math.max(points.length,Math.floor(s.objects*.2))
 // The sentinel is one of the dynamic objects and is not overdrawn by the grid.
 const bands=values.map((v,i)=>({min:v,max:v+1,color:colors[i]}))
 // A different color every step ensures dynamic nodes really repaint, rather
 // than just computing the same property for most received samples.
 const bind=(pointId:string)=>({property:'fill',op:'rangeColor',pointIds:[pointId],
  params:{ranges:bands,
   defaultColor:'#556677',unknownColor:'#252525'},badPolicy:'placeholder'})
 return {dynamic,scene:{schemaVersion:1,mode:'editable',canvas:{width:1280,height:700,background:'#ffffff',fit:'none',align:'top-left',overflow:'auto'},
  layers:[{id:'main'}],assets:[],objects:Array.from({length:s.objects},(_,i)=>{
   const marker=i===0
   const rowHeight=complex?9:15
   if(i>=s.objects-complex) return {
    id:'ms001-route-'+i,type:'polyline',layerId:'main',z:i,
    transform:[1,0,0,1,70+(i%150)*7,80+Math.floor(i/150)*rowHeight],
    geometry:{closed:false,points:[{x:0,y:1},{x:3,y:1},{x:3,y:6},{x:6,y:6}]},
    style:{stroke:'#123456',strokeWidth:1},bindings:[],actions:[],
   }
   return {id:'ms001-shape-'+i,type:'rect',layerId:'main',z:i,
    transform:[1,0,0,1,marker?16:70+(i%150)*7,marker?16:80+Math.floor(i/150)*rowHeight],
    geometry:{width:marker?32:5,height:marker?32:8},style:{fill:'#303030'},
    bindings:i<dynamic?[bind(points[i%points.length])]:[],actions:[]}
  })}}
}

// Keep every type, sample and object budget deliberately bounded. Four
// colors make each real collector tick visible without a huge repeated
// binding document. The final-in-array marker detects truncation/overdraw.
function fixtureLargeScene(s:Scenario,points:string[]){
 const complex=s.objects/100
 const pointSlots=new Map<number,number>()
 if(s.points>1000){
  // Exactly one changing rectangle per point, distributed across the drawing.
  pointSlots.set(0,0)
  for(let i=1;i<points.length;i++)pointSlots.set(complex+1+Math.floor((i-1)*(s.objects-complex-3)/(points.length-2)),i)
 }
 const bands=values.slice(0,4).map((v,i)=>({min:v,max:v+1,color:colors[i]}))
 const bind=(id:string)=>({property:'fill',op:'rangeColor',pointIds:[id],params:{ranges:bands,defaultColor:'#556677',unknownColor:'#252525'},badPolicy:'placeholder'})
 const objects=Array.from({length:s.objects},(_,i)=>{
  const first=i===0,last=i===s.objects-1, pipe=i>0&&i<=complex
  const x=first?16:last?305:70+i%400*5,y=first?16:last?194:80+Math.floor(i/400)*6
  // The reserved rectangle is well outside the colored probe and checked
  // against the final version. Make it the topmost shape even after culling.
  if(pipe)return {id:'route-'+i,type:'polyline',layerId:'main',z:i,transform:[1,0,0,1,x,1500+i%40*3+Math.floor(i/40)*3],geometry:{closed:false,points:[{x:0,y:0},{x:2,y:1},{x:1,y:2}]},style:{stroke:'#c07035',strokeWidth:1},bindings:[],actions:[]}
  return {id:last?'last-sentinel':'shape-'+i,type:'rect',layerId:'main',...(last?{z:s.objects}:{}),
   transform:[1,0,0,1,x,y],geometry:{width:first||last?36:3,height:first||last?36:4},
   style:{fill:last?'#e35077':'#303030'},
   bindings:s.points>1000?(pointSlots.has(i)?[bind(points[pointSlots.get(i)!])]:[])
    :first||!last&&i%10===0&&i>complex?[bind(points[(Math.floor(i/10))%points.length])]:[],actions:[]}
 })
 return {dynamic:objects.filter(x=>x.bindings.length>0).length,scene:{schemaVersion:1,mode:'editable',canvas:{width:2100,height:1680,background:'#ffffff',fit:'none',align:'top-left',overflow:'auto'},layers:[{id:'main'}],assets:[],objects}}
}

async function measureLargeViewport(page:Page){
 await page.evaluate(()=>{
  const values:number[]=[]
  const long:number[]=[]
  let frame=0,last=0
  const tick=(now:number)=>{if(last)values.push(now-last);last=now;frame=requestAnimationFrame(tick)}
  frame=requestAnimationFrame(tick)
  const observer=new PerformanceObserver(list=>{for(const entry of list.getEntries())long.push(entry.duration)})
  observer.observe({type:'longtask'})
  ;(window as any).__measureLargeViewportStop=()=>{cancelAnimationFrame(frame);observer.disconnect();return {values,long}}
 })
 const view=page.locator('.runtime-scene')
 const canvas=page.locator('.viewer .canvas')
 for(let i=0;i<6;i++){
  const z=await view.getAttribute('data-zoom')
  await page.mouse.move(420,360)
  await page.mouse.wheel(0,i%2?140:-140)
  await expect.poll(()=>view.getAttribute('data-zoom')).not.toEqual(z)
  const before=await canvas.boundingBox()
  if(!before)throw Error('No runtime raster')
  const dir=i%2?1:-1
  await page.mouse.down()
  await page.mouse.move(420+65*dir,360+35*dir,{steps:8})
  await page.mouse.up()
  await expect.poll(async()=>{
   const box=await canvas.boundingBox()
   return box&&Math.abs(box.x-before.x)+Math.abs(box.y-before.y)
  }).toBeGreaterThan(10)
  await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
 }
 const {values,long}=await page.evaluate(()=>(window as any).__measureLargeViewportStop()) as {values:number[];long:number[]}
 return {zooms:6,pans:6,frameCount:values.length,frameP95:quantile(values,.95),frameMax:quantile(values,1),longTasks:long.length,longMax:Math.max(0,...long)}
}

function quantile(items:number[],fraction:number){
 if(!items.length) return null
 const a=items.slice().sort((p,q)=>p-q)
 return Math.round(a[Math.max(0,Math.ceil(a.length*fraction)-1)]*100)/100
}

type Observation={sampleAgeMs:number;deliveryMs:number;paintMs:number}
type Capture={coverage:number;observations:Observation[];frameIntervals:number[];longTasks:number[];wireFrames:Array<{characters:number;parseMs:number;rows:number;mode:string;op:string}>;goodSamples:number;superseded:number;invalidClock:number;
 firstPixel:number;started:number;end:number;stop:()=>void}

test.describe('MS-001 opt-in runtime baseline',()=>{
 test.skip(!enabled,'Run explicitly in the isolated performance environment.')
 for(const scenario of selected){
  test(idFor(scenario),async({page,browserName},info)=>{
   test.skip(browserName!=='chromium','This fixture uses Chromium pixel/DevTools measurements.')
   test.setTimeout(scenario.points>1000?240_000:135_000)
   const runSuffix=info.repeatEachIndex||info.retry?`-r${info.repeatEachIndex}-${info.retry}`:''
   const rt=localFixture(),{id,points,overflowPoint}=await seed(rt,scenario,runSuffix)
   const tag=idFor(scenario), slug='ms001-'+tag+runSuffix
   const screen=await api<{id:string;version:number}>(rt,'/screens','POST',{name:'MS-001 '+tag+runSuffix,slug,mode:'editable'})
   const {scene,dynamic}=fixtureScene(scenario,points)
   const complex=scenario.objects>=50000?scenario.objects/100:boundaryShapes.get(scenario.objects)??0
   const payload={expectedVersion:screen.version,scene}
   const requestBytes=Buffer.byteLength(JSON.stringify(payload),'utf8')
   const large=scenario.objects>=50000
   expect(requestBytes).toBeLessThanOrEqual((large?32:8)*1024*1024)
   if(scenario.points>1000){
    expect(dynamic).toBe(scenario.points)
    expect(new Set(scene.objects.flatMap(object=>object.bindings.flatMap(binding=>binding.pointIds))).size).toBe(scenario.points)
   }
   if(complex&&!large){
    expect(scene.objects).toHaveLength(scenario.objects)
    expect(scene.objects.filter(o=>o.type==='polyline')).toHaveLength(complex)
    expect(scene.objects.filter(o=>o.bindings.length>0)).toHaveLength(scenario.points)
    expect(new Set(points).size).toBe(scenario.points)
    expect(scenario.objects-dynamic-complex).toBe(scenario.objects===1150?1000:8800)
   }
   const saveStart=Date.now()
   await api(rt,`/screens/${screen.id}/draft`,'PUT',payload)
   const saveMs=Date.now()-saveStart
   if(large){
    const reopened=await api<{scene:{objects:Array<{id:string}>}}>(rt,`/screens/${screen.id}/draft`)
    expect(reopened.scene.objects).toHaveLength(scenario.objects)
    expect(reopened.scene.objects.at(-1)?.id).toBe('last-sentinel')
   }
   const publishStart=Date.now()
   await api(rt,`/screens/${screen.id}/publish`,'POST',{expectedVersion:screen.version+1,confirmWarnings:true})
   const publishMs=Date.now()-publishStart
   if(large)console.log('[large-capacity-published]',tag,requestBytes,saveMs,publishMs)
   let viewFragment=''
   if(large){
    const {token}=await api<{token:string}>(rt,`/screens/${screen.id}/tokens`,'POST',{expiresInHours:1})
    viewFragment='#token='+encodeURIComponent(token)
   }else await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
   await page.addInitScript(({slug,pointId,palette,warmup,sampleCount,expectedIds,forceLegacyWire})=>{
    const w=window as Window & { __ms001?:Capture }
    const pendingIds=new Set(expectedIds)
    const data:Capture={coverage:0,observations:[],frameIntervals:[],longTasks:[],wireFrames:[],goodSamples:0,superseded:0,invalidClock:0,firstPixel:0,started:0,end:0,stop:()=>{}}
    w.__ms001=data
    const epoch=()=>performance.timeOrigin+performance.now()
    const Base=window.WebSocket
    type Signal={value:number;sampleAt:number;deliveryAt:number;color:number[]}
    let pending:Signal|undefined,last:number|undefined,frames=0,observer:PerformanceObserver|undefined,handle=0
    let canvas:HTMLCanvasElement|null,ctx:CanvasRenderingContext2D|null
    const streamPath='/api/v1/runtime/'+slug+'/stream'
    const nativeParse=JSON.parse.bind(JSON)
    let wireRaw:string|undefined,wireArrival=0
    type SampleFields={pointId:string;quality:string;value:unknown;receivedTime?:string}
    function measureFrame(frame:{op?:string;sampleEncoding?:string;samples?:Array<SampleFields|{i:string;q:string;v:unknown;t?:string}>},arrival:number,characters:number,parseMs:number){
     if(!frame||(frame.op!=='snapshot'&&frame.op!=='delta')||!Array.isArray(frame.samples))return
     data.wireFrames.push({characters,parseMs,rows:frame.samples.length,mode:frame.sampleEncoding??'objects',op:frame.op})
     let gotValue:unknown,gotQuality:unknown,gotTime:unknown
     for(const sample of frame.samples){
      if(!sample||typeof sample!=='object')continue
      const compact='i' in sample
      const id=compact?sample.i:sample.pointId
      const quality=compact?sample.q:sample.quality
      const value=compact?sample.v:sample.value
      if(pendingIds.size&&typeof id==='string'&&quality==='good'&&typeof value==='number'&&Number.isInteger(value)&&palette[value-1])pendingIds.delete(id)
      if(id===pointId){gotValue=value;gotQuality=quality;gotTime=compact?sample.t:sample.receivedTime}
      if(!pendingIds.size&&gotQuality!==undefined)break
     }
     data.coverage=expectedIds.length-pendingIds.size
     if(gotQuality!=='good'||typeof gotValue!=='number'||!Number.isInteger(gotValue)||!palette[gotValue-1])return
     data.goodSamples++
     if(gotValue===last||gotValue===pending?.value)return
     const stamp=Date.parse(typeof gotTime==='string'?gotTime:'')
     if(!Number.isFinite(stamp)||stamp>arrival+5){data.invalidClock++;return}
     if(pending)data.superseded++
     pending={value:gotValue,sampleAt:stamp,deliveryAt:arrival,color:palette[gotValue-1]}
    }
    // Observe the application's genuine parse instead of parsing the raw
    // frame again. Record arrival before scanning coverage or finding pixels.
    JSON.parse=((input:string,reviver?:Parameters<typeof JSON.parse>[1])=>{
     if(wireRaw===undefined||input!==wireRaw)return nativeParse(input,reviver)
     const arrival=wireArrival
     wireRaw=undefined
     const started=performance.now()
     const parsed=nativeParse(input,reviver)
     const parseMs=performance.now()-started
     if(!data.end)measureFrame(parsed,arrival,input.length,parseMs)
     return parsed
    }) as typeof JSON.parse
    class ObservedSocket extends Base {
     constructor(url:string|URL,protocols?:string|string[]){
      const parsed=new URL(url)
      if(forceLegacyWire&&parsed.pathname===streamPath)parsed.searchParams.delete('samples')
      super(parsed,protocols)
      if(parsed.pathname!==streamPath)return
      this.addEventListener('message',event=>{
       if(!data.end&&typeof event.data==='string'){wireArrival=epoch();wireRaw=event.data}
      })
     }
    }
    window.WebSocket=ObservedSocket
    const stop=()=>{if(!data.end)data.end=epoch();cancelAnimationFrame(handle);observer?.disconnect()}
    data.stop=stop
    try{
     observer=new PerformanceObserver(list=>{
      for(const entry of list.getEntries())if(data.started&&entry.startTime+performance.timeOrigin>=data.started)data.longTasks.push(entry.duration)
     })
     observer.observe({entryTypes:['longtask']})
    }catch{}
    let previousFrame=0
    const draw=(timestamp:number)=>{
     if(data.end)return
     if(data.started&&previousFrame)data.frameIntervals.push(timestamp-previousFrame)
     previousFrame=timestamp
     if(pending){
      if(!canvas?.isConnected){
       canvas=document.querySelector('.viewer .canvas canvas')
       ctx=canvas?.getContext('2d')
      }
      if(canvas&&ctx&&canvas.clientWidth>0&&canvas.clientHeight>0){
       const x=Math.floor(28*canvas.width/canvas.clientWidth),y=Math.floor(28*canvas.height/canvas.clientHeight)
       const pixel=ctx.getImageData(x,y,1,1).data
       if(pending.color.every((value,i)=>pixel[i]===value)&&pixel[3]===255){
        const at=epoch()
        if(!frames)data.firstPixel=at
        frames++
        last=pending.value
        if(frames===warmup){data.started=at;data.frameIntervals.length=0;data.longTasks.length=0}
        if(frames>warmup)data.observations.push({sampleAgeMs:at-pending.sampleAt,deliveryMs:pending.deliveryAt-pending.sampleAt,paintMs:at-pending.deliveryAt})
        pending=undefined
        if(data.observations.length>=sampleCount){stop();return}
       }
      }
     }
     handle=requestAnimationFrame(draw)
    }
    handle=requestAnimationFrame(draw)
   },{slug,pointId:points[0],palette,warmup,sampleCount,expectedIds:complex||large?points:[],forceLegacyWire})
   // Service-generated point IDs differ across runs. Hash the same fixture
   // with stable ID aliases, not any session, URL or customer data.
   const fixtureSHA256=detailed?createHash('sha256').update(JSON.stringify({
    scenario,palette,values,scene:fixtureScene(scenario,points.map((_,i)=>'point-'+i)).scene,
   })).digest('hex'):undefined
   const lockSHA256=detailed?createHash('sha256').update(readFileSync('package-lock.json')).digest('hex'):undefined
   let pageErrors=0,failedRequests=0,coldValueRequests=0,connecting=true
   const requestIssues:Array<{path:string;method:string;result:string;coldValues:boolean}>=[]
   const coldRequests=new WeakSet<object>(),valuesPath='/api/v1/runtime/'+slug+'/values'
   if(scenario.points>1000)page.on('request',request=>{
    if(connecting&&request.method()==='GET'&&new URL(request.url()).pathname===valuesPath){
     coldValueRequests++;coldRequests.add(request)
    }
   })
   if(detailed){
    page.on('pageerror',()=>{pageErrors++})
    page.on('requestfailed',request=>{
     failedRequests++
     requestIssues.push({path:new URL(request.url()).pathname,method:request.method(),result:request.failure()?.errorText??'unknown',coldValues:coldRequests.has(request)})
    })
    page.on('response',response=>{
     if(response.status()<400)return
     failedRequests++
     const request=response.request()
     requestIssues.push({path:new URL(request.url()).pathname,method:request.method(),result:'HTTP '+response.status(),coldValues:coldRequests.has(request)})
    })
   }
   const cdp=await page.context().newCDPSession(page)
   await cdp.send('Performance.enable')
   let finishGC:Awaited<ReturnType<typeof collectBaselineGC>>=async()=>null
   try{
    const opened=Date.now()
    await page.goto(rt.baseURL+'/view/'+slug+viewFragment)
    await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas').first()).toBeVisible({timeout:45_000})
    const visibleMs=Date.now()-opened
    if(large)console.log('[large-capacity-visible]',tag,visibleMs)
    await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live',{timeout:45_000})
    const startupMs=Date.now()-opened
    connecting=false
    const metrics=async()=>Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map(x=>[x.name,x.value]))
    const before=await metrics()
    finishGC=await collectBaselineGC(cdp,diagnosticGC)
    const heapSamples:number[]=[]
    const startRequest=Date.now()
    await api(rt,`/connections/${id}/start`,'POST',{})
    if(detailed){
     // Sample from the test driver. No timer or telemetry in the app.
     // A sampled high-water mark, not the process peak or retained heap.
     await expect.poll(async()=>{
      const [snapshot,count]=await Promise.all([metrics(),page.evaluate(()=>
       (window as Window&{__ms001?:Capture}).__ms001?.observations.length??0)])
      heapSamples.push(snapshot.JSHeapUsedSize)
      return count
     },{timeout:45_000,intervals:[250]}).toBe(sampleCount)
    }else{
     await page.waitForFunction(count=>{
      const data=(window as Window&{__ms001?:Capture}).__ms001
      return (data?.observations.length??0)>=count
     },sampleCount,{timeout:45_000})
    }
    const after=await metrics()
    const observation=await page.evaluate(()=>{
     const data=(window as Window&{__ms001:Capture}).__ms001
     const {stop:_,...metrics}=data
     return metrics
    })
    const {observations,frameIntervals,longTasks}=observation
    const gcTrace=await finishGC()
    expect(observations.length).toBe(sampleCount)
    expect(observations.every(x=>Number.isFinite(x.sampleAgeMs)&&x.sampleAgeMs>=-5&&x.paintMs>=0)).toBe(true)
    const durationMs=(after.Timestamp-before.Timestamp)*1000
    const taskMs=(after.TaskDuration-before.TaskDuration)*1000
    const renderMeasure=(n:number)=>Number.isFinite(n)?Math.round(n):null
    if(detailed&&scenario.points>1000){
     // Retain the actual measurement if a later auth/viewport assertion fails.
     appendFileSync(output!+'.observed',JSON.stringify({revision,scenario,tag,startupMs,coverage:observation.coverage,
      pageErrors,failedRequests,requestIssues,observations,wireFrames:observation.wireFrames,superseded:observation.superseded})+'\n')
    }
    if(detailed){
     expect([pageErrors,failedRequests,observation.invalidClock],JSON.stringify(requestIssues)).toEqual([0,0,0])
     expect(heapSamples.length).toBeGreaterThan(0)
     expect(heapSamples.every(x=>Number.isFinite(x)&&x>0)).toBe(true)
     expect(observation.firstPixel).toBeGreaterThanOrEqual(startRequest-5)
    }
    let viewportStress:Awaited<ReturnType<typeof measureLargeViewport>>|undefined
    if(large){
     expect(observation.coverage).toBe(scenario.points)
     if(scenario.points>1000){
      expect(observation.wireFrames.length).toBeGreaterThan(0)
      expect(observation.wireFrames.every(frame=>frame.mode===(forceLegacyWire?'objects':'compact-v1'))).toBe(true)
     }
     // The end-to-end samples above are complete. Do not compete with
     // collector updates during static hit/last-object checks.
     await api(rt,`/connections/${id}/stop`,'POST',{})
     const tail=page.locator('.viewer .canvas canvas').first()
     await expect.poll(()=>tail.evaluate(node=>{
      const canvas=node as HTMLCanvasElement,r=canvas.getBoundingClientRect(),host=canvas.closest('.canvas')?.getBoundingClientRect()
      if(!host||!r.width||!r.height)return null
      // CSS panning can shift the raster within the logical drawing:
      // place the probe in host coordinates, then invert the raster offset.
      const x=Math.floor((host.left+306-r.left)*canvas.width/r.width)
      const y=Math.floor((host.top+196-r.top)*canvas.height/r.height)
      if(x<0||y<0||x>=canvas.width||y>=canvas.height)return null
      const d=canvas.getContext('2d')?.getImageData(x,y,1,1).data
      return d&&Array.from(d)
     }),{timeout:15_000}).toEqual([227,80,119,255])
     const probe=await page.locator('.viewer .canvas').boundingBox()
     if(!probe)throw Error('missing runtime point probe')
     await page.mouse.click(probe.x+28,probe.y+28)
     const details=page.getByRole('dialog',{name:'测点详情'})
     await expect(details).toBeVisible()
     await details.getByRole('button',{name:'关闭'}).click()
     viewportStress=await measureLargeViewport(page)
     // Verify the authorized wire document without making the renderer
     // parse another 20 MiB copy while it is still measuring GPU work.
     const url=rt.baseURL+`/api/v1/runtime/${slug}/scene`
     const cookie=(await page.context().cookies(url)).map(x=>x.name+'='+x.value).join('; ')
     const response=await fetch(url,{headers:{Cookie:cookie}})
     expect(response.status).toBe(200)
     const wire=await response.json() as {data:{objects:Array<{id:string}>}}
     expect(wire.data.objects).toHaveLength(scenario.objects)
     expect(wire.data.objects.at(-1)?.id).toBe('last-sentinel')
     if(scenario.points>1000){
      const version=response.headers.get('X-Scene-Version')
      expect(version).toMatch(/^[0-9a-f]{32}$/)
      const reply=await fetch(rt.baseURL+`/api/v1/runtime/${slug}/values?version=${version}`,{headers:{Cookie:cookie}})
      expect(reply.status).toBe(200)
      const values=await reply.json() as {data:{items:Array<{pointId:string}>}}
      expect(values.data.items).toHaveLength(scenario.points)
      expect(new Set(values.data.items.map(item=>item.pointId))).toEqual(new Set(points))
      if(overflowPoint){
       const draft=await api<{screenVersion:number}>(rt,`/screens/${screen.id}/draft`)
       const index=scene.objects.findIndex(o=>o.type==='rect'&&o.id!=='last-sentinel'&&o.bindings.length===0)
       expect(index).toBeGreaterThan(0)
       const objects=scene.objects.slice()
       objects[index]={...objects[index],bindings:[{...scene.objects[0].bindings[0],pointIds:[overflowPoint]}]}
       await api(rt,`/screens/${screen.id}/draft`,'PUT',{expectedVersion:draft.screenVersion,scene:{...scene,objects}})
       const next=await api<{screenVersion:number}>(rt,`/screens/${screen.id}/draft`)
       await expect(api(rt,`/screens/${screen.id}/publish`,'POST',{expectedVersion:next.screenVersion,confirmWarnings:true}))
        .rejects.toThrow(/绑定点位数 20001 超过运行态上限 20000/)
       const retained=await fetch(url,{headers:{Cookie:cookie}})
       expect(retained.status).toBe(200)
       expect(retained.headers.get('X-Scene-Version')).toBe(version)
       await retained.body?.cancel()
      }
     }
    }
    // Post-measurement interaction checks: don't blend wheel input with
    // timing observations. Check the actual raster again at both scales.
    if(complex&&!large){
     expect(observation.coverage).toBe(scenario.points)
     // Runtime removes transparent margins. At x=16 the sentinel
     // starts the content. The last column is a 5px rectangle, except
     // when 200 polylines span every column (6px + half a 1px stroke).
     const contentWidth=70+149*7+(complex>=150?6.5:5)-16
     const host=page.locator('.viewer .canvas').first()
     const surface=host.locator('canvas').first()
     for(const [delta,scale] of [[-100,1.25],[100,1]] as const){
      await page.locator('.viewer').evaluate((target,delta)=>{
       for(let i=0;i<5;i++)target.dispatchEvent(new WheelEvent('wheel',{ctrlKey:true,deltaY:delta,bubbles:true,cancelable:true}))
      },delta)
      await expect(page.locator('.runtime-scene')).toHaveAttribute('data-zoom',String(scale))
      await expect.poll(()=>host.evaluate(node=>node.clientWidth)).toBe(Math.ceil(contentWidth*scale))
      await expect.poll(()=>surface.evaluate((node,{scale,palette})=>{
       const canvas=node as HTMLCanvasElement
       const ctx=canvas.getContext('2d')
       if(!ctx||!canvas.clientWidth||!canvas.clientHeight)return false
       const x=Math.floor(28*scale*canvas.width/canvas.clientWidth)
       const y=Math.floor(28*scale*canvas.height/canvas.clientHeight)
       const pixel=ctx.getImageData(x,y,1,1).data
       return pixel[3]===255&&palette.some(row=>row.every((value,i)=>pixel[i]===value))
      },{scale,palette})).toBe(true)
      await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live')
     }
     expect([pageErrors,failedRequests,observation.invalidClock],JSON.stringify(requestIssues)).toEqual([0,0,0])
    }
    const details=detailed?{fixtureSHA256,lockSHA256,visibleMs,coldValueRequests,wireFrames:observation.wireFrames,firstPixelAfterStartMs:observation.firstPixel-startRequest,
     heapSamples:heapSamples.length,heapSampleMaxBytes:Math.max(before.JSHeapUsedSize,...heapSamples,after.JSHeapUsedSize),
     pageErrors,failedRequests,requestIssues,observations}:undefined
    const result={revision,round:Number(process.env.SCADA_BASELINE_ROUND??info.repeatEachIndex+1),scenario,dynamic,complex,requestBytes,saveMs,publishMs,boundaryCoverage:complex||large?observation.coverage:null,viewportStress,tag,startupMs,sampleCount,details,browser:page.context().browser()?.version(),viewport:page.viewportSize(),
     rateHzAcrossWindow:frameIntervals.length>2? Math.round(100000*frameIntervals.length/frameIntervals.reduce((a,b)=>a+b,0))/100:null,
     receivedGoodSamples:observation.goodSamples,pendingSuperseded:observation.superseded,invalidClockSamples:observation.invalidClock,
     sampleAgeMs:{p50:quantile(observations.map(x=>x.sampleAgeMs),.5),p95:quantile(observations.map(x=>x.sampleAgeMs),.95)},
     collectToReceiveMs:{p50:quantile(observations.map(x=>x.deliveryMs),.5),p95:quantile(observations.map(x=>x.deliveryMs),.95)},
     receiveToPixelMs:{p50:quantile(observations.map(x=>x.paintMs),.5),p95:quantile(observations.map(x=>x.paintMs),.95)},
     frameIntervalMs:{p50:quantile(frameIntervals,.5),p95:quantile(frameIntervals,.95),max:quantile(frameIntervals,1)},longTaskCount:longTasks.length,longTaskMaxMs:Math.max(0,...longTasks),
     elapsedMs:Math.round(observation.end-observation.started),rendererTaskMs:renderMeasure(taskMs),rendererMetricWindowMs:renderMeasure(durationMs),
     heapBeforeBytes:before.JSHeapUsedSize,heapAfterBytes:after.JSHeapUsedSize,domNodesAfter:after.Nodes,gcTrace}
    appendFileSync(output!,JSON.stringify(result)+'\n')
    console.log('[ms001-runtime]',JSON.stringify(result))
   }finally{
    await finishGC()
    await api(rt,`/connections/${id}/stop`,'POST',{})
   }
  })
 }
})
