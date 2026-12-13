import {test} from 'vitest'
import assert from 'node:assert/strict'
import {planObjectDepthMove} from '../src/features/screens/editor/editorDepthOrdering'

const order=(objects,layer)=>objects.filter(o=>o.layerId===layer).sort((a,b)=>(a.z??0)-(b.z??0)).map(o=>o.id)
const apply=(objects,id,delta)=>{
 const plan=planObjectDepthMove(objects,id,delta)
 const values=objects.slice()
 for(const {index,z} of plan)values[index]={...values[index],z}
 return {plan,values}
}
test('normal single-level edits update only one z value in a 5000-object drawing',()=>{
 const objects=Array.from({length:5000},(_,i)=>({id:String(i),layerId:'main',z:i}))
 const {plan,values}=apply(objects,'2500',1)
 assert.equal(plan.length,1)
 assert.deepEqual(order(values,'main').slice(2499,2503),['2499','2501','2500','2502'])
 assert.deepEqual(planObjectDepthMove(values,'0',-1),[])
 for(let i=0;i<objects.length;i++){if(i!==2500)assert.equal(values[i],objects[i])}
})
test('duplicate/missing z, saturated numbers, ties and another layer preserve stable paint order',()=>{
 const one={id:'one',layerId:'main'}
 const a={id:'a',z:0,layerId:'main'}, b={id:'b',z:0,layerId:'main'}, c={id:'c',z:0,layerId:'main'}
 const other={id:'out',z:100,layerId:'other'}
 for(const fixture of [[a,b,c], [one,b,c], [{...a,z:Number.MAX_VALUE},{...b,z:Number.MAX_VALUE},{...c,z:Number.MAX_VALUE}]]){
  const {values}=apply([...fixture,other],fixture[0].id,1)
  assert.deepEqual(order(values,'main'),['b',fixture[0].id,'c'])
  assert.equal(values[3],other)
 }
})
