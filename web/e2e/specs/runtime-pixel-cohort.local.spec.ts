import {expect,test,type Browser,type Page} from '@playwright/test'
import {randomBytes} from 'node:crypto'
import {writeFileSync} from 'node:fs'
import {loadRuntime,type E2ERuntime} from '../helpers/runtime'
import {colorBands,simulatorSettings,type Palette} from '../../src/local-diagnostics/pixelCohort'
const rawPath=process.env.SCADA_PIXEL_WIRE_NETLOG
if(!rawPath||!/^\/dev\/shm\/scada-raster-[A-Za-z0-9]+\/netlog\.json$/.test(rawPath))throw Error('require private local NetLog')
test.use({launchOptions:{executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH,args:[
 '--log-net-log='+rawPath,'--net-log-capture-mode=Default','--disable-background-networking',
 '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1','--no-proxy-server',
]}})
type WireClient={__scadaPixelWire?:{bracket:()=>void;report:()=>unknown}}
const bracket=(p:Page)=>p.evaluate(()=>(window as Window&WireClient).__scadaPixelWire?.bracket())
const wireReport=(p:Page)=>p.evaluate(()=>(window as Window&WireClient).__scadaPixelWire?.report())
const palette:Palette=[[36,67,124,255],[41,70,126,255],[46,73,128,255],[51,76,130,255]]
const unknownColor='#252525'
const markerParams=colorBands(palette,'#556677',unknownColor)
const regularBands=markerParams
let stage='init'
type Mode='off'|'single'|'pixels'
type Transport='compact'|'indexed'
type Arm={mode:Mode;transport:Transport}
type Capture={observedEncoding:string;observeEndsMs:number;windowMs:number;seen:number;readyCommits:number;mode:Mode;startsMs:number;endsMs:number;nominalStart:number;nominalEnd:number;
 cycles:Record<string,number>;samples:Array<{bucket:number;preWindow:boolean;agesMs:number[];callbackToPixelMs:number[];seqs:number[];atMs:number}>;
 readMs:number[];drawGapMs:number[];frameGapMs:number[];longTasks:number[];acceptedTicks:number[];submittedTicks:number[];
 holds:Array<{durationMs:number;rightCensored:boolean;leftCensored:boolean}>}
type ClientWindow=Window&{__scadaLocalPixelCohort?:{open(ms:number,m:Mode):boolean;close():boolean;report():Capture}}
type Point={id:string;code:string}
type Box={x:number;y:number;width:number;height:number}
function localRuntime(){
 const rt=loadRuntime(),base=new URL(rt.baseURL)
 if(base.protocol!=='http:'||base.hostname!=='127.0.0.1'||!base.port||!/[/]\.tmp[/]e2e[/]data-/.test(rt.dataDir)||
    !process.env.SCADA_VERIFICATION_BINARY)throw Error('not a disposable local test server')
 return rt
}
async function api<T>(rt:E2ERuntime,path:string,method='GET',body?:unknown):Promise<T>{
 const form=body instanceof FormData
 const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
  ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined||form?{}:{'Content-Type':'application/json'})},
  body:form?body:body===undefined?undefined:JSON.stringify(body),signal:AbortSignal.timeout(35000)})
 if(!res.ok)throw Error('synthetic API failed at '+stage+' (status '+res.status+')')
 if(res.status===204)return null as T
 return (await res.json()).data
}
function rect(id:string,x:number,y:number,width:number,height:number,fields:Record<string,unknown>={}){
 return {id,type:'rect',layerId:'main',transform:[1,0,0,1,x,y],geometry:{width,height},style:{fill:'#ffffff'},bindings:[],actions:[],...fields}
}
const header='connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'
const csv=(s:unknown)=>'"'+String(s??'').replaceAll('"','""')+'"'
async function setup(rt:E2ERuntime,n:number,count:number) {
 const small=n===33,slug='pixel-cohort-'+randomBytes(5).toString('hex')
 stage='create-simulator'
 const {id}=await api<{id:string}>(rt,'/connections','POST',{name:slug,protocol:'simulator',options:{}})
 await api(rt,'/connections/'+id+'/stop','POST',{})
 const epochMs=Math.floor(Date.now()/250)*250-1000
 const rankIDs:string[]=[]
 const total=count+(small?2:1)
 const pointCode=(rank:number)=>slug+'-p'+String(rank).padStart(5,'0')
 const source=(rank:number)=>rank<5?simulatorSettings(rank,epochMs):
    {kind:'step',values:[1,2,3,4],intervalMs:250,epochMs}
 if(small){
  for(let rank=0;rank<total;rank++){
   const {id:point}=await api<{id:string}>(rt,'/points','POST',{connectionId:id,code:pointCode(rank),name:'合成测点 '+rank,
    type:'float64',scanMs:250,historyMode:'off',source:source(rank)})
   rankIDs.push(point)
  }
 }else{
  for(let rank=0;rank<total;){
   const end=Math.min(rank+5000,total),rows=[]
   for(;rank<end;rank++)rows.push([slug,'baseline',pointCode(rank),'Synthetic '+rank,'','float64','','',
    250,'off',10000,0,1,0,false,true,JSON.stringify(source(rank))].map(csv).join(','))
   const data=new FormData()
   data.append('file',new Blob([[header,...rows].join('\n')],{type:'text/csv'}),'baseline.csv')
   const preview=await api<{id:string;version:number;ready:boolean;errors:number;conflicts:number}>(rt,'/point-imports/preview','POST',data)
   expect([preview.ready,preview.errors,preview.conflicts]).toEqual([true,0,0])
   const commit=await api<{created:number;skipped:number}>(rt,'/point-imports/'+preview.id+'/commit','POST',{expectedVersion:preview.version})
   expect([commit.created,commit.skipped]).toEqual([rows.length,0])
  }
  const points:Point[]=[]
  for(let at=1;points.length<total;at++){
   const data=await api<{items:Point[];total:number}>(rt,'/points?connectionId='+id+'&page='+at+'&pageSize=200')
   expect(data.total).toBe(total)
   expect(data.items.length).toBeGreaterThan(0)
   points.push(...data.items)
  }
  points.sort((a,b)=>a.code.localeCompare(b.code))
  expect(points.every((p,i)=>p.code===pointCode(i))).toBe(true)
  rankIDs.push(...points.map(p=>p.id))
 }
 expect(new Set(rankIDs).size).toBe(total)
 const points=rankIDs.slice(0,count),outside=rankIDs.slice(count)
 const pipeCount=small?0:n/100,width=small?640:2100,height=small?480:1680
 const pointSlots=new Map<number,number>()
 if(!small){
  pointSlots.set(0,0)
  for(let j=1;j<count;j++)pointSlots.set(pipeCount+1+Math.floor((j-1)*(n-pipeCount-3)/(count-2)),j)
 }
 const slotByPoint=new Map([...pointSlots].map(([slot,j])=>[j,slot]))
 const markers=points.slice(0,5).map((pointId,j)=>({id:'cohort-p'+j,pointId,x:45+j*24,y:47,slot:small?j+1:slotByPoint.get(j)!,sampleOffset:j*24*4}))
 const binding=(j:number)=>j<0?[]:[{property:'fill',op:'rangeColor',pointIds:[points[j]],params:j<5?markerParams:regularBands,badPolicy:'placeholder'}]
 const objects=small?[rect('backplate',0,0,width,height),...points.map((pointId,j)=>{
  const mark=markers[j]
  return rect('cohort-p'+j,mark?mark.x-9:36+(j%8)*62,mark?mark.y-9:110+(Math.floor(j/8))*50,18,18,{
   z:j+1,style:{fill:unknownColor},bindings:binding(j),actions:j===0?[{type:'popup',trigger:'click',pointId}]:[],
  })
 })]:Array.from({length:n},(_,i)=>{
  const last=i===n-1,pipe=i>0&&i<=pipeCount,j=pointSlots.get(i)??-1,mark=j>=0?markers[j]:undefined
  const x=last?305:70+i%400*5,y=last?194:80+Math.floor(i/400)*6
  if(pipe)return {id:'route-'+i,type:'polyline',layerId:'main',z:i,transform:[1,0,0,1,x,1500+i%40*3+Math.floor(i/40)*3],
   geometry:{closed:false,points:[{x:0,y:0},{x:2,y:1},{x:1,y:2}]},style:{stroke:'#c07035',strokeWidth:1},bindings:[],actions:[]}
  return rect(mark?.id??(last?'last-sentinel':'shape-'+i),mark?mark.x-9:x,mark?mark.y-9:y,mark?18:last?36:3,mark?18:last?36:4,{
   ...(last?{z:n}:{}),style:{fill:last?'#e35077':'#303030'},bindings:binding(j),actions:j===0?[{type:'popup',trigger:'click',pointId:points[0]}]:[],
  })
 })
 expect(objects.length).toBe(n)
 expect(objects.filter(o=>o.bindings.length>0).length).toBe(count)
 const scene={schemaVersion:1,mode:'editable',canvas:{width,height,fit:'none',align:'top-left',overflow:'auto',background:'#ffffff'},
  layers:[{id:'main'}],assets:[],objects}
 stage='true-publish'
 const screen=await api<{id:string;version:number}>(rt,'/screens','POST',{name:'像素时序验收 '+slug,slug,mode:'editable'})
 const body={expectedVersion:screen.version,scene},requestBytes=Buffer.byteLength(JSON.stringify(body))
 expect(requestBytes).toBeLessThanOrEqual(32*1024*1024)
 const draft=await api<{versionId:string}>(rt,'/screens/'+screen.id+'/draft','PUT',body)
 if(!small){
  const saved=await api<{scene:{objects:Array<{id:string}>}}>(rt,'/screens/'+screen.id+'/draft')
  expect(saved.scene.objects.length).toBe(n)
  expect(saved.scene.objects.at(-1)?.id).toBe('last-sentinel')
 }
 await api(rt,'/screens/'+screen.id+'/publish','POST',{expectedVersion:screen.version+1,confirmWarnings:true})
 return {slug,screen:screen.id,id,version:draft.versionId,points,outside,markers,epochMs,width,height,requestBytes}
}
type Fixture=Awaited<ReturnType<typeof setup>>
async function authorize(rt:E2ERuntime,page:Page,f:Fixture,verifyScope:boolean,encoding:string){
 const token=(await api<{token:string}>(rt,'/screens/'+f.screen+'/tokens','POST',{expiresInHours:1})).token
 const base=new URL(rt.baseURL)
 stage='real-token-exchange'
 await page.addInitScript(configuration=>{
  (window as Window&{__scadaLocalPixelCohortInit?:unknown}).__scadaLocalPixelCohortInit=configuration
 },{epochMs:f.epochMs,palette,points:f.points,markers:f.markers,width:f.width,height:f.height,encoding})
 const exchange=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/v1/runtime/'+f.slug+'/exchange'&&r.request().method()==='POST',{timeout:30000})
 await page.goto(base.origin+'/view/'+f.slug+'#token='+encodeURIComponent(token))
 expect((await exchange).status()).toBe(200)
 await expect.poll(()=>new URL(page.url()).hash==='').toBe(true)
  // The release's existing capacity test allows 45 s for startup only.
 await expect(page.locator('.runtime')).toHaveAttribute('data-version',f.version,{timeout:45000})
 const actualCanvas=page.getByRole('img',{name:'组态画面'}).locator('canvas')
 await expect(actualCanvas).toBeVisible({timeout:45000})
 const rasterSize=await actualCanvas.evaluate(el=>[(el as HTMLCanvasElement).width,(el as HTMLCanvasElement).height])
 if(f.width===640)expect(rasterSize).toEqual([f.width,f.height])
 else expect(rasterSize.every(x=>x>200&&x<=2100)).toBe(true)
 if(verifyScope){
  stage='check-scope-before-window'
  const result=await page.evaluate(async({slug,version,points,outside})=>{
   const r=await fetch('/api/v1/runtime/'+encodeURIComponent(slug)+'/values?version='+encodeURIComponent(version),
    {cache:'no-store',signal:AbortSignal.timeout(15000)})
   if(r.status!==200)return [r.status,0,0,false]
   const b=await r.json()
   const observed=new Set<string>((b?.data?.items??[]).map((p:{pointId:string})=>p.pointId))
   return [r.status,observed.size,points.filter(id=>observed.has(id)).length,outside.every(id=>!observed.has(id))]
  },{slug:f.slug,version:f.version,points:f.points,outside:f.outside})
  expect(result).toEqual([200,f.points.length,f.points.length,true])
 }
 stage='native-live-coverage'
 await expect(page.locator('.runtime')).toHaveAttribute('data-connection','live',{timeout:30000})
 await expect.poll(async()=>{const r=await report(page);return [r.seen,r.readyCommits>=4]},{timeout:35000}).toEqual([f.points.length,true])
 return actualCanvas
}
const report=(page:Page)=>page.evaluate(()=>(window as ClientWindow).__scadaLocalPixelCohort!.report())
const arm=(page:Page,ms:number,m:Mode)=>page.evaluate(({ms,m})=>(window as ClientWindow).__scadaLocalPixelCohort?.open(ms,m)??false,{ms,m})
async function observe(page:Page,ms:number,m:Mode,pointCount:number){
 stage='fixed-window-'+m
 expect(await arm(page,ms,m)).toBe(true)
 await page.waitForTimeout(ms+(ms===60000?10000:0)+250)
 const c=await report(page)
 expect(c.seen).toBe(pointCount)
 expect(c.windowMs).toBe(ms)
 expect(c.cycles.streamChanged??0).toBe(0)
 expect(c.cycles.invalidated??0).toBe(0)
 expect(c.cycles.geometry??0).toBe(0)
 expect(c.cycles.wrongNode??0).toBe(0)
 expect(c.cycles.readbackFailure??0).toBe(0)
 expect(c.frameGapMs.length).toBeGreaterThan(10)
 expect(c.samples.every(r=>r.agesMs.length===5&&r.callbackToPixelMs.length===5&&r.agesMs.every(a=>Number.isFinite(a)&&a>=0))).toBe(true)
 expect(new Set(c.samples.map(r=>r.bucket)).size).toBe(c.samples.length)
 expect(await page.evaluate(()=>(window as ClientWindow).__scadaLocalPixelCohort?.close())).toBe(true)
 return c
}
async function stopQuality(page:Page,rt:E2ERuntime,f:Fixture,canvas:ReturnType<Page['locator']>){
 stage='small-real-click-and-stop-quality'
 const box:Box|null=await canvas.boundingBox()
 if(!box)throw Error('true backing not visible')
 await page.mouse.click(box.x+f.markers[0].x,box.y+f.markers[0].y)
 const popup=page.getByRole('region',{name:'图元测点弹窗'})
 await expect(popup).toBeVisible()
 await expect(popup.locator('dd').nth(1)).toHaveText(f.slug+'-p00000')
 await expect(popup.locator('.quality-badge')).toHaveAttribute('data-tone','normal')
 await api(rt,'/connections/'+f.id+'/stop','POST',{})
 await expect.poll(()=>canvas.evaluate((el,pos)=>{
  const actual=(el as HTMLCanvasElement).getContext('2d')?.getImageData(pos.x,pos.y,1,1).data
  return !!actual&&actual[0]===37&&actual[1]===37&&actual[2]===37&&actual[3]===255
 },f.markers[0]),{timeout:8000}).toBe(true)
}
async function run(browser:Browser,rt:E2ERuntime,n:number,points:number,arms:Arm[],output:string){
 const small=n===33,win=small?8000:60000
 const fixture=await setup(rt,n,points)
 console.log('[pixel-capacity-stage]',n,'published')
 const observations:Capture[]=[]
 try {
  stage='start-isolated-collector'
  await api(rt,'/connections/'+fixture.id+'/start','POST',{})
  for(const [i,{mode,transport}] of arms.entries()){
   const context=await browser.newContext({viewport:small?{width:900,height:660}:{width:1440,height:900},deviceScaleFactor:1})
   try{
    const page=await context.newPage()
    const encoding=transport==='indexed'?'indexed-v1':small?'legacy':'compact-v1'
    console.log('[pixel-capacity-stage]',n,i,'authorize',transport)
    const canvas=await authorize(rt,page,fixture,i===0,encoding)
    console.log('[pixel-capacity-stage]',n,i,'native-scope-covered',transport)
    await page.waitForTimeout(small?2000:5000)
    console.log('[pixel-capacity-stage]',n,i,'fixed-window',transport)
    await bracket(page)
    const capture=await observe(page,win,mode,points)
    await bracket(page)
    expect(capture.observedEncoding).toBe(encoding)
    observations.push(capture)
    if(small&&i===arms.length-1)await stopQuality(page,rt,fixture,canvas)
    if(!small)await api(rt,'/connections/'+fixture.id+'/stop','POST',{})
    // Preserve the normal timed workload and let in-flight payload finish after the window.
    stage='drain-before-socket-close'
    await page.waitForTimeout(small?2000:16000)
    await bracket(page)
    const wire=await wireReport(page)
    if(!wire)throw Error('missing private trace')
    writeFileSync(output+'-wire.json',JSON.stringify(wire)+'\n',{flag:'wx',mode:0o600})
    const prefix=output+'-'+String(i)
    writeFileSync(prefix+'.json',JSON.stringify({n,points,transport,requestBytes:fixture.requestBytes,capture})+'\n',{flag:'wx',mode:0o600})
    console.log('[pixel-capacity-window]',n,points,i,transport,mode,capture.samples.length,capture.readMs.length,capture.frameGapMs.length)
   }finally{await context.close()}
  }
  expect(observations.map(a=>a.mode)).toEqual(arms.map(a=>a.mode))
 }catch(e){console.log('[pixel-cohort-stage]',stage);throw e}
 finally{await api(rt,'/connections/'+fixture.id+'/stop','POST',{})}
}
const output=process.env.SCADA_LOCAL_COHORT_OUTPUT
const size=Number(process.env.SCADA_LOCAL_COHORT_SIZE??33)
const requested=(process.env.SCADA_LOCAL_COHORT_MODES??'compact-pixels,indexed-pixels').split(',').map(x=>x.split('-'))
test('real runtime synthetic unique pixel capacity',async({browser,browserName})=>{
 test.skip(browserName!=='chromium'||process.env.SCADA_LOCAL_PIXEL_COHORT!=='1','isolated synthetic loopback only')
 test.setTimeout(size===33?130000:460000)
 if(!output||![33,50000,100000].includes(size)||requested.length!==1||
    requested.some(([format,mode])=>!['compact','indexed'].includes(format)||!['off','single','pixels'].includes(mode)))throw Error('invalid private scenario')
 await run(browser,localRuntime(),size,size===33?32:size/5,requested.map(([format,mode])=>({mode:mode as Mode,transport:format as Transport})),output)
})
