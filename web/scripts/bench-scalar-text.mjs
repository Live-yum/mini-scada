// Compare two checkouts with an identical synthetic scalar-text workload.
// npm ci then: node --expose-gc scripts/bench-scalar-text.mjs /path/to/old/web
// Only cached Node model updates are measured; no browser, transport or SLA.
import assert from 'node:assert/strict'
import {resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {performance} from 'node:perf_hooks'
import {build} from 'esbuild'

if (!process.argv[2]) throw Error('usage: node --expose-gc scripts/bench-scalar-text.mjs /path/to/old/web')
const here=fileURLToPath(new URL('..',import.meta.url))
async function load(root,tag) {
  const out=await build({entryPoints:[resolve(root,'src/shared/scene/model/sceneModel.ts')],bundle:true,platform:'node',format:'esm',write:false,logLevel:'silent'})
  const encoded=Buffer.from(out.outputFiles[0].text+'\n// '+tag).toString('base64')
  return (await import('data:text/javascript;base64,'+encoded)).buildSceneModel
}
const old=await load(process.argv[2],'before')
const next=await load(here,'after')
const shapeCount=1000, changedCount=200, ticks=55
const pointId=i=>(i+1).toString(16).padStart(32,'0')
const good=value=>({quality:'good',value})
const keys=Array.from({length:16},(_,j)=>[String(j), '状态 '+j])
const source=()=>({
  schemaVersion:1,layers:[{id:'main'}],canvas:{width:1000,height:600},
  objects:Array.from({length:shapeCount},(_,i)=>({
    id:'label-'+i,type:'text',layerId:'main',transform:[1,0,0,1,(i%50)*15,Math.floor(i/50)*16],
    geometry:{width:15,height:12,text:'—'},style:{fontSize:10},
    bindings:[{property:'text',op:i%2===0?'enumText':'formatNumber',pointIds:[pointId(i)],badPolicy:'placeholder',
      params:i%2===0?{map:Object.fromEntries(keys)}:{decimals:2,suffix:' °C'}}],
  })),
})
const initial=Object.fromEntries(Array.from({length:shapeCount},(_,i)=>[pointId(i),good(0)]))
const frames=[]
let samples=initial
for(let frame=0;frame<ticks;frame++){
  samples={...samples}
  const ids=[]
  for(let n=0;n<changedCount;n++){
    const id=pointId((frame*changedCount+n)%shapeCount)
    samples[id]=good((frame+1+n)%16)
    ids.push(id)
  }
  frames.push({samples,ids})
}
function run(builder,verify=false) {
  const scene=source()
  builder(scene,initial,true)
  for (const f of frames.slice(0,8)) builder(scene,f.samples,true,f.ids)
  builder(scene,initial,true) // restore the same baseline before the timed frames
  let result
  const start=performance.now()
  for (const f of frames) result=builder(scene,f.samples,true,f.ids)
  if (verify) return result.shapes.map(s=>[s.id,s.geometry.text,s.issue])
  return (performance.now()-start)/frames.length
}
// Count enumeration-validation passes separately so instrumentation does not
// pollute the timings. Both versions still use the enumeration for display.
function enumValidationCalls(builder) {
  const doc=source()
  builder(doc,initial,true)
  let validations=0
  const original=Object.entries
  Object.entries=function(input){
    if(input && input['0']==='状态 0' && input['15']==='状态 15')validations++
    return original(input)
  }
  try { for(const f of frames)builder(doc,f.samples,true,f.ids) }
  finally {Object.entries=original}
  return validations
}
assert.deepEqual(run(old,true),run(next,true))
const before=[],after=[]
const enumChecksBefore=enumValidationCalls(old),enumChecksAfter=enumValidationCalls(next)
assert.equal(enumChecksBefore,ticks*changedCount/2)
assert.equal(enumChecksAfter,0)
for(let round=0;round<7;round++){
  for(const [fn,output] of (round%2?[ [next,after],[old,before] ]:[ [old,before],[next,after] ])){
    global.gc?.()
    output.push(run(fn))
  }
}
const median=values=>[...values].sort((a,b)=>a-b)[Math.floor(values.length/2)]
const summary={node:process.version,arch:process.arch,shapeCount,changedPerTick:changedCount,ticks,runs:before.length,enumChecksBefore,enumChecksAfter,
  medianMsBefore:+median(before).toFixed(3),medianMsAfter:+median(after).toFixed(3)}
console.log(JSON.stringify(summary))
