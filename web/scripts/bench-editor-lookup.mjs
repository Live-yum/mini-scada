import { performance } from 'node:perf_hooks'
import { strict as assert } from 'node:assert'
import { fileURLToPath } from 'node:url'
import { build } from 'esbuild'

// Test-only in-memory bundle: both implementations run under the same
// withEditorSceneLookup scope, share the exact objects and order maps.
const url = new URL('../src/features/screens/editor/editorCapabilities.ts', import.meta.url)
const {outputFiles} = await build({entryPoints:[fileURLToPath(url)],bundle:true,write:false,platform:'node',format:'esm'})
const {createEditorSceneLookup,editorObjectsByIds,withEditorSceneLookup} =
  await import('data:text/javascript;base64,' + Buffer.from(outputFiles[0].contents).toString('base64'))
const scene={objects:Array.from({length:5000},(_,i)=>({id:'item-'+i,z:5000-i}))}
const lookup=createEditorSceneLookup(scene)
assert.equal(lookup.duplicateIds,false)
const previous=ids=>{
  const wanted=new Set(ids)
  if(!wanted.size)return []
  return [...wanted].flatMap(id=>{
    const item=lookup.objects.get(id)
    return item?[item]:[]
  }).sort((a,b)=>(lookup.order.get(a)??0)-(lookup.order.get(b)??0))
}
const next=ids=>editorObjectsByIds(scene,ids)
const median=values=>[...values].sort((a,b)=>a-b)[Math.floor(values.length/2)]
let guard=0
function duration(fn,ids,repetitions){
  const before=performance.now()
  for(let i=0;i<repetitions;i++){
    const subset=fn(ids)
    guard+=subset.length+subset[0].z
  }
  return Math.round((performance.now()-before)*1e6/repetitions)
}
console.log('editor-lookup-runtime',process.version,process.platform,process.arch)
withEditorSceneLookup(scene,()=>{
  for(const [size,reverse] of [[1,false],[100,false],[1000,false],[5000,false],[1000,true]]){
    const ids=scene.objects.slice(0,size).map(item=>item.id)
    if(reverse)ids.reverse()
    const expected=previous(ids)
    assert.equal(expected.length,size)
    assert.ok(next(ids).every((obj,i)=>obj===expected[i]))
    const count=Math.max(12,Math.ceil(50000/size))
    const old=[],current=[]
    for(let i=0;i<4;i++){
      duration(previous,ids,count)
      duration(next,ids,count)
    }
    for(let i=0;i<13;i++){
      if(i%2===0){
        old.push(duration(previous,ids,count))
        current.push(duration(next,ids,count))
      }else{
        current.push(duration(next,ids,count))
        old.push(duration(previous,ids,count))
      }
    }
    console.log('editor-lookup',JSON.stringify({size,reverse,count,old,current,oldMedianNs:median(old),newMedianNs:median(current)}))
  }
},lookup)
assert.ok(guard>0)
