import { performance } from 'node:perf_hooks'
import { deepEqual } from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { build } from 'esbuild'

// Run after npm ci: node scripts/bench-editor-property-snapshot.mjs.
// This measures projection/JSON work only, not render, async I/O or user latency.
const { outputFiles } = await build({
  entryPoints: [fileURLToPath(new URL('../src/features/screens/editor/editorHistory.ts', import.meta.url))],
  bundle: true, write: false, platform: 'node', format: 'esm',
})
const { projectPropertySnapshot } = await import('data:text/javascript;base64,'+Buffer.from(outputFiles[0].contents).toString('base64'))

const count = 5000
const scene = {
  layers: [{ id: 'main' }], canvas: {width: 1600, height: 1200}, schemaVersion: 1, mode: 'editable', assets: [],
  objects: Array.from({length: count}, (_, index) => ({
    id: 'v' + index, type: index % 2 ? 'rect' : 'text', layerId: 'main', z: index,
    transform: [1, 0, 0, 1, index % 200, index % 170],
    geometry: {width: 100, height: 35, ...(index % 2 ? {} : {text: '阀门状态 ' + index})},
    style: {fill: '#123456', stroke: '#37546b', fontSize: 15},
    bindings: [], actions: [],
  })),
}
const old = previous => JSON.parse(JSON.stringify(previous))
const revised = (previous, changes) => projectPropertySnapshot(previous, changes)
const median = values => [...values].sort((a,b)=>a-b)[Math.floor(values.length/2)]
function sample(fn, parent) {
  const mutable = structuredClone(scene)
  let previous = structuredClone(scene)
  const total = []
  for (let n=0;n<45;n++) {
    const ix=(n*379)%count, before=previous.objects[ix]
    const after={...before,style:{...before.style,fontSize:16+n}}
    mutable.objects[ix]=after
    const t=performance.now()
    const changes=[{id:before.id,before:JSON.stringify(before),after:JSON.stringify(after)}]
    const next=fn===old?fn(mutable):fn(previous,changes)
    if (parent) JSON.stringify(next,null,2) // screensDraft.sceneText
    if (n>=5) total.push(performance.now()-t)
    previous=next
  }
  return {time:median(total), previous}
}
for(const parent of [false,true]){
 const results=[]
 for(let run=0;run<7;run++){
  const order=run%2?[revised,old]:[old,revised]
  const m=new Map(order.map(fn=>[fn,sample(fn,parent)]))
  const a=m.get(old),b=m.get(revised)
  deepEqual(a.previous,b.previous)
  results.push([a.time,b.time])
 }
 console.log(JSON.stringify({objects:count,samplesPerSeries:40,series:7,includesParentPrettyJSON:parent,msBefore:median(results.map(r=>r[0])),msAfter:median(results.map(r=>r[1]))}))
}
