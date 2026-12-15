// Synthetic projection benchmark; does not start a server or render pixels.
import { performance } from 'node:perf_hooks'
import {buildSceneModel, changedSamplePointIDs, COMPARE_RUNTIME_SAMPLES} from '../src/shared/scene/model/sceneModel'

const points=3000,nodes=5000,rounds=160
const id=(n:number)=>n.toString(16).padStart(32,'0')
const ids=Array.from({length:points},(_,i)=>id(i+1))
const objects=Array.from({length:nodes},(_,i)=>({
 id:'shape-'+i,type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},
 bindings:[{property:'visible',op:'bool',pointIds:[ids[i%points]]}],
}))
const frames:Record<string,{quality:string;value:boolean}>[]=[Object.fromEntries(ids.map(i=>[i,{quality:'good',value:true}]))]
for(let j=0;j<rounds;j++)frames.push({...frames.at(-1),[ids[j]]:{quality:'good',value:false}})
function run(old:boolean){
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects}
 let model=buildSceneModel(scene,frames[0])
 const timings:number[]=[]
 for(let i=1;i<frames.length;i++){
  const t=performance.now()
  model=buildSceneModel(scene,frames[i],true,old?changedSamplePointIDs(frames[i-1],frames[i]):COMPARE_RUNTIME_SAMPLES)
  const ms=performance.now()-t
  if(!model||model.shapes[i-1].visible||model.shapes.length!==nodes)throw Error('benchmark did not render hidden point')
  if(i>40)timings.push(ms)
 }
 return timings
}
run(true);run(false)
const a:number[]=[],b:number[]=[]
for(let i=0;i<4;i++){
 if(i%2===0){a.push(...run(true));b.push(...run(false))}
 else {b.push(...run(false));a.push(...run(true))}
}
function stats(values:number[]){
 values.sort((a,b)=>a-b);return {median:values[Math.floor(values.length*.5)],p95:values[Math.floor(values.length*.95)],n:values.length}
}
console.log(JSON.stringify({old:stats(a),current:stats(b)}))
