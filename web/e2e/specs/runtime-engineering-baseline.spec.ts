import { createHash } from 'node:crypto'
import { appendFileSync, readFileSync } from 'node:fs'
import { test, expect } from '@playwright/test'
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
type Group = {id:string;points:string[]}
const groups=new Map<string,Promise<Group>>()
async function seed(rt:E2ERuntime,s:Scenario):Promise<Group>{
  const key=`${s.points}-${s.cadence}`
  if(groups.has(key)) return groups.get(key)!
  const promise=(async()=>{
   const name='ms001-fixture-'+key
   const {id}=await api<{id:string}>(rt,'/connections','POST',{name,protocol:'simulator',options:{}})
   await api(rt,`/connections/${id}/stop`,'POST',{})
   const step=JSON.stringify({kind:'step',values,intervalMs:s.cadence})
   const rows=Array.from({length:s.points},(_,i)=>[name,'baseline',name+'-'+String(i).padStart(3,'0'),'Baseline '+i,'','float64','','',
    s.cadence,'off',10000,0,1,0,false,true,step].map(csvCell).join(','))
   const form=new FormData()
   form.append('file',new Blob([[csvHeader,...rows].join('\n')],{type:'text/csv'}),'baseline.csv')
   const preview=await api<{id:string;version:number;ready:boolean;errors:number;conflicts:number}>(rt,'/point-imports/preview','POST',form)
   expect([preview.ready,preview.errors,preview.conflicts]).toEqual([true,0,0])
   const result=await api<{created:number;skipped:number}>(rt,`/point-imports/${preview.id}/commit`,'POST',{expectedVersion:preview.version})
   expect([result.created,result.skipped]).toEqual([s.points,0])
   const points:Array<{id:string;code:string}>=[]
   for(let page=1;points.length<s.points;page++){
    const data=await api<{items:typeof points;total:number}>(rt,`/points?connectionId=${id}&page=${page}&pageSize=200`)
    expect(data.total).toBe(s.points)
    expect(data.items.length).toBeGreaterThan(0)
    points.push(...data.items)
   }
   return {id,points:points.sort((a,b)=>a.code.localeCompare(b.code)).map(p=>p.id)}
  })()
  groups.set(key,promise)
  return promise
}

function fixtureScene(s:Scenario,points:string[]){
 const dynamic=Math.max(points.length,Math.floor(s.objects*.2))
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
   return {id:'ms001-shape-'+i,type:'rect',layerId:'main',z:i,
    transform:[1,0,0,1,marker?16:70+(i%150)*7,marker?16:80+Math.floor(i/150)*15],
    geometry:{width:marker?32:5,height:marker?32:8},style:{fill:'#303030'},
    bindings:i<dynamic?[bind(points[i%points.length])]:[],actions:[]}
  })}}
}

function quantile(items:number[],fraction:number){
 if(!items.length) return null
 const a=items.slice().sort((p,q)=>p-q)
 return Math.round(a[Math.max(0,Math.ceil(a.length*fraction)-1)]*100)/100
}

type Observation={sampleAgeMs:number;deliveryMs:number;paintMs:number}
type Capture={observations:Observation[];frameIntervals:number[];longTasks:number[];goodSamples:number;superseded:number;invalidClock:number;
 firstPixel:number;started:number;end:number;stop:()=>void}

test.describe('MS-001 opt-in runtime baseline',()=>{
 test.skip(!enabled,'Run explicitly in the isolated performance environment.')
 for(const scenario of selected){
  test(idFor(scenario),async({page,browserName},info)=>{
   test.skip(browserName!=='chromium','This fixture uses Chromium pixel/DevTools measurements.')
   test.setTimeout(135_000)
   const rt=localFixture(),{id,points}=await seed(rt,scenario)
   const tag=idFor(scenario), slug='ms001-'+tag
   const screen=await api<{id:string;version:number}>(rt,'/screens','POST',{name:'MS-001 '+tag,slug,mode:'editable'})
   const {scene,dynamic}=fixtureScene(scenario,points)
   await api(rt,`/screens/${screen.id}/draft`,'PUT',{expectedVersion:screen.version,scene})
   await api(rt,`/screens/${screen.id}/publish`,'POST',{expectedVersion:screen.version+1,confirmWarnings:true})
   await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
   await page.addInitScript(({slug,pointId,palette,warmup,sampleCount})=>{
    const w=window as Window & { __ms001?:Capture }
    const data:Capture={observations:[],frameIntervals:[],longTasks:[],goodSamples:0,superseded:0,invalidClock:0,firstPixel:0,started:0,end:0,stop:()=>{}}
    w.__ms001=data
    const epoch=()=>performance.timeOrigin+performance.now()
    const Base=window.WebSocket
    type Signal={value:number;sampleAt:number;deliveryAt:number;color:number[]}
    let pending:Signal|undefined,last:number|undefined,frames=0,observer:PerformanceObserver|undefined,handle=0
    let canvas:HTMLCanvasElement|null,ctx:CanvasRenderingContext2D|null
    class ObservedSocket extends Base {
     constructor(url:string|URL,protocols?:string|string[]){
      super(url,protocols)
      if(new URL(this.url).pathname!==`/api/v1/runtime/${slug}/stream`) return
      this.addEventListener('message',e=>{
       if(data.end||typeof e.data!=='string')return
       let frame:{op:string;samples?:Array<{pointId:string;quality:string;value:unknown;receivedTime?:string}>}
       try{frame=JSON.parse(e.data)}catch{return}
       if(!frame || (frame.op!=='snapshot'&&frame.op!=='delta'))return
       const got=frame.samples?.find(sample=>sample.pointId===pointId)
       if(!got||got.quality!=='good'||typeof got.value!=='number'||!Number.isInteger(got.value)||!palette[got.value-1])return
       data.goodSamples++
       if(got.value===last||got.value===pending?.value)return
       const stamp=Date.parse(got.receivedTime??'')
       const delivery=epoch()
       if(!Number.isFinite(stamp)||stamp>delivery+5){data.invalidClock++;return}
       if(pending)data.superseded++
       pending={value:got.value,sampleAt:stamp,deliveryAt:delivery,color:palette[got.value-1]}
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
   },{slug,pointId:points[0],palette,warmup,sampleCount})
   // Service-generated point IDs differ across runs. Hash the same fixture
   // with stable ID aliases, not any session, URL or customer data.
   const fixtureSHA256=detailed?createHash('sha256').update(JSON.stringify({
    scenario,palette,values,scene:fixtureScene(scenario,points.map((_,i)=>'point-'+i)).scene,
   })).digest('hex'):undefined
   const lockSHA256=detailed?createHash('sha256').update(readFileSync('package-lock.json')).digest('hex'):undefined
   let pageErrors=0,failedRequests=0
   if(detailed){
    page.on('pageerror',()=>{pageErrors++})
    page.on('requestfailed',()=>{failedRequests++})
    page.on('response',response=>{if(response.status()>=400)failedRequests++})
   }
   const cdp=await page.context().newCDPSession(page)
   await cdp.send('Performance.enable')
   let finishGC:Awaited<ReturnType<typeof collectBaselineGC>>=async()=>null
   try{
    const opened=Date.now()
    await page.goto(rt.baseURL+'/view/'+slug)
    await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas').first()).toBeVisible({timeout:45_000})
    const visibleMs=Date.now()-opened
    await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live',{timeout:45_000})
    const startupMs=Date.now()-opened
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
    if(detailed){
     expect([pageErrors,failedRequests,observation.invalidClock]).toEqual([0,0,0])
     expect(heapSamples.length).toBeGreaterThan(0)
     expect(heapSamples.every(x=>Number.isFinite(x)&&x>0)).toBe(true)
     expect(observation.firstPixel).toBeGreaterThanOrEqual(startRequest-5)
    }
    const details=detailed?{fixtureSHA256,lockSHA256,visibleMs,firstPixelAfterStartMs:observation.firstPixel-startRequest,
     heapSamples:heapSamples.length,heapSampleMaxBytes:Math.max(before.JSHeapUsedSize,...heapSamples,after.JSHeapUsedSize),
     pageErrors,failedRequests,observations}:undefined
    const result={revision,scenario,dynamic,tag,startupMs,sampleCount,details,browser:page.context().browser()?.version(),viewport:page.viewportSize(),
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
