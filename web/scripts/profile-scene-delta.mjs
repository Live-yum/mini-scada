// MS-002: Node-only CPU and optional sampled allocations. Does not measure Canvas or field latency.
// node --expose-gc web/scripts/profile-scene-delta.mjs
// Add --copies to count copies of the two baseline arrays in isolation (without timing).
import assert from 'node:assert/strict'
import inspector from 'node:inspector'
import {performance} from 'node:perf_hooks'
import {bundleImport} from './lib/bundleImport.mjs'

const {sceneModel:{buildSceneModel,compiledScene}}=await bundleImport({sceneModel:'../src/shared/scene/model/sceneModel.ts'})
const loops=1500
const warmup=400
const sampleInterval=8192
const pointCount=500
const modes=['unbound','single-bound']
const sizes=[1000,5000]
const hexId=i=>i.toString(16).padStart(32,'0')

function setup(size,mode){
 const points=Array.from({length:pointCount},(_,i)=>hexId(i+1))
 const changed=mode==='unbound'?hexId(6000):points[0]
 const touched=[changed]
 const base=Object.fromEntries(points.map(id=>[id,{value:false,quality:'good'}]))
 const samples=[{...base,[changed]:{value:false,quality:'good'}},{...base,[changed]:{value:true,quality:'good'}}]
 const scene={schemaVersion:1,mode:'editable',canvas:{width:1200,height:800},layers:[{id:'main'}],assets:[],
  objects:Array.from({length:size},(_,i)=>({id:'rect-'+i,type:'rect',layerId:'main',z:i,
   transform:[1,0,0,1,(i%100)*10,Math.floor(i/100)*10],geometry:{width:7,height:7},style:{fill:'#294b66'},
   bindings:[{property:'fill',op:'enumColor',pointIds:[points[i%pointCount]],params:{trueColor:'#338844',falseColor:'#665533',unknownColor:'#555555'},badPolicy:'placeholder'}],actions:[]}))}
 let tick=0
 const before=buildSceneModel(scene,samples[0])
 assert.ok(before)
 const call=()=>{
  tick++
  const model=buildSceneModel(scene,samples[tick&1],true,touched)
  if(!model) throw Error('expected valid scene delta')
  return model
 }
 const probe=call()
 assert.equal(probe.changedIds.length,mode==='unbound'?0:size/pointCount)
 const run=(count=loops)=>{let last;for(let i=0;i<count;i++)last=call();return last}
 run(warmup)
 return {run,call,scene,getModel:()=>compiledScene(scene).lastModel}
}

const call=(session,method,params={})=>new Promise((resolve,reject)=>{
 session.post(method,params,(error,result)=>error?reject(error):resolve(result))
})
const collect=()=>{if(typeof global.gc==='function')global.gc()}
const round=n=>Math.round(n*100)/100
function timing(size,mode){
 const timings=[]
 for(let i=0;i<5;i++){
  const {run}=setup(size,mode)
  collect()
  const t=performance.now()
  run()
  timings.push(round((performance.now()-t)*1000/loops))
 }
 const ordered=[...timings].sort((a,b)=>a-b)
 return {microsecondsPerDelta:timings,medianUs:ordered[2]}
}
async function profileCPU(size,mode){
 const {run}=setup(size,mode)
 collect()
 const session=new inspector.Session()
 session.connect()
 try{
  await call(session,'Profiler.enable')
  await call(session,'Profiler.setSamplingInterval',{interval:100})
  await call(session,'Profiler.start')
  run()
  const {profile}=await call(session,'Profiler.stop')
  const names=new Map(profile.nodes.map(n=>[n.id,n.callFrame.functionName||'(anonymous)']))
  const totals=new Map()
  for(const [i,id] of (profile.samples??[]).entries()){
    const name=names.get(id)??'(unknown)'
    totals.set(name,(totals.get(name)??0)+(profile.timeDeltas?.[i]??0))
  }
  return {samples:profile.samples?.length??0,topSelfMilliseconds:[...totals].sort((a,b)=>b[1]-a[1]).slice(0,10).map(([name,us])=>[name,round(us/1000)])}
 }finally{session.disconnect()}
}
async function profileAllocations(size,mode){
 const {run}=setup(size,mode)
 collect()
 const session=new inspector.Session()
 session.connect()
 try{
  await call(session,'HeapProfiler.enable')
  await call(session,'HeapProfiler.startSampling',{
   samplingInterval:sampleInterval,includeObjectsCollectedByMajorGC:true,includeObjectsCollectedByMinorGC:true})
  run()
  const {profile}=await call(session,'HeapProfiler.stopSampling')
  const nodes=new Map()
  const stack=[[profile.head,false]]
  while(stack.length){
   const [node,parentInScene]=stack.pop()
   const fn=node.callFrame.functionName||'(anonymous)'
   const inScene=parentInScene||fn==='buildSceneModel'
   nodes.set(node.id,{fn,inScene})
   for(const child of node.children)stack.push([child,inScene])
  }
  let attributed=0, attributedSamples=0
  const totals=new Map()
  for(const s of profile.samples??[]){
   const row=nodes.get(s.nodeId)
   if(!row?.inScene)continue
   attributed+=s.size
   attributedSamples++
   totals.set(row.fn,(totals.get(row.fn)??0)+s.size)
  }
  return {attributedSamples,attributedBytesPerDelta:round(attributed/loops),
   topSampledSitesBytes:[...totals].sort((a,b)=>b[1]-a[1]).slice(0,10)}
 }finally{session.disconnect()}
}
// Sampling may lose allocations after JIT inlining or GC. Count known array
// copies directly in a separately invoked diagnostic so the shim cannot affect
// the timed/CPU runs. These are array element slots, not measured JS heap bytes.
function knownArrayCopies(size,mode){
 const {call,scene,getModel}=setup(size,mode)
 const compiled=compiledScene(scene)
 let shapeCopies=0,shapeSlots=0,issueCopies=0,issueSlots=0
 let priorShapes,priorIssues
 const slice=Array.prototype.slice
 Array.prototype.slice=function(...args){
  if(this===priorShapes){shapeCopies++;shapeSlots+=this.length}
  if(this===priorIssues){issueCopies++;issueSlots+=this.length}
  return Reflect.apply(slice,this,args)
 }
 try{
  for(let i=0;i<loops;i++){
   priorShapes=getModel().shapes
   priorIssues=compiled.lastSlotIssues
   call()
  }
 }finally{Array.prototype.slice=slice}
 return {shapeCopies,shapeSlots,issueCopies,issueSlots}
}

const copiesOnly=process.argv.includes('--copies')
for(const size of sizes){
 for(const mode of modes){
  const result={node:process.version,size,mode,pointCount,loops,samplingInterval:sampleInterval,
   ...(copiesOnly?{knownArrayCopies:knownArrayCopies(size,mode)}:{
    ...timing(size,mode),cpu:await profileCPU(size,mode),allocations:await profileAllocations(size,mode)})}
  console.log(JSON.stringify(result))
 }
}
